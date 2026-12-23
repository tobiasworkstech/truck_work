import { ApiError } from '../api/client';

export type PaymentState = 'processing' | 'settled' | 'failed' | 'returned';

export interface Payment {
  state: PaymentState;
  simulated: boolean;
  created_at: string;
  updated_at: string;
  failure_code?: string | null;
}

// What invoices and payouts gained. Both are absent on a server without payments.
export interface Payable {
  status: string;
  payable?: boolean;
  payment?: Payment | null;
}

export const PROCESSING_REFRESH_MS = 5000;
export const SIMULATED_NOTE = 'Simulated payment, no real money';

export type PaymentView = 'none' | 'payable' | 'processing' | 'paid' | 'failed' | 'returned';

// Decided from `payable` and `payment` only, never from our own rules.
export function paymentView(r: Payable): PaymentView {
  const p = r.payment;
  if (!p) return r.payable ? 'payable' : 'none';
  if (p.state === 'processing') return 'processing';
  if (p.state === 'settled' || r.status === 'paid') return 'paid';
  return p.state;
}

export function isProcessing(r: Payable): boolean {
  return paymentView(r) === 'processing' || r.status === 'processing';
}

export function showSimulatedNote(r: Payable): boolean {
  return Boolean(r.payable || r.payment?.simulated);
}

export function statusLabel(status: string): string {
  return status.replace(/_/g, ' ');
}

// Lets one call through at a time, so a double click sends one request even
// before the button has been redrawn as disabled.
export function singleFlight() {
  let busy = false;
  return async <T>(fn: () => Promise<T>): Promise<T | undefined> => {
    if (busy) return undefined;
    busy = true;
    try {
      return await fn();
    } finally {
      busy = false;
    }
  };
}

// One Idempotency-Key per confirm step. randomUUID needs a secure context,
// getRandomValues does not.
export function newIdempotencyKey(): string {
  const b = crypto.getRandomValues(new Uint8Array(16));
  b[6] = (b[6] & 0x0f) | 0x40;
  b[8] = (b[8] & 0x3f) | 0x80;
  const h = Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

// The amount the payer saw, sent so the server never charges a different one.
export function cents(amount: number): number {
  return Math.round(amount * 100);
}

function isAmountChanged(err: unknown): boolean {
  return err instanceof ApiError && err.status === 409 && err.message.includes('amount_changed');
}

// True when the record now shows a payment that was not there before.
function paymentStarted(before: Payable, after: Payable): boolean {
  if (after.status === 'processing' || after.status === 'paid') return true;
  const p = after.payment;
  if (!p) return false;
  return p.state === 'processing' || p.state === 'settled' || p.updated_at !== before.payment?.updated_at;
}

// Sends a payment. Any error is followed by a re-read of the record, because a
// lost answer does not mean the payment failed. Never sends twice, never rejects.
// `amountChanged` asks the caller to have the new amount confirmed.
export async function submitPayment<T extends Payable>(
  before: T,
  pay: () => Promise<T>,
  reread: () => Promise<T>,
): Promise<{ record: T | null; message: string | null; amountChanged?: boolean }> {
  try {
    return { record: await pay(), message: null };
  } catch (err) {
    const record = await reread().catch(() => null);
    if (record && paymentStarted(before, record)) return { record, message: null };
    if (isAmountChanged(err)) {
      return record
        ? { record, message: null, amountChanged: true }
        : { record, message: 'The amount changed, and we could not load the new one. Reload the page before you pay.' };
    }
    const code = err instanceof ApiError ? err.status : 0;
    return { record, message: payErrorText(code, record !== null) };
  }
}

export function payErrorText(httpStatus: number, reread: boolean): string {
  if (httpStatus === 503) return 'Payments are unavailable right now. Try again later.';
  if (httpStatus === 409) return 'This cannot be paid right now. It may already be paid or on hold.';
  if (httpStatus >= 400 && httpStatus < 500) return 'The payment request was not accepted. Reload the page and try again.';
  return reread
    ? 'We did not get an answer to the payment request. No payment shows yet. Check the status before you pay again.'
    : 'We could not reach the server, so we do not know whether the payment was sent. Check the status before you pay again.';
}

const FAILURE_TEXT: Record<string, string> = {
  insufficient_funds: 'Your account does not have enough money for this payment.',
  account_frozen: 'Your account is frozen.',
  account_closed: 'Your account is closed.',
  returned: 'The bank sent the payment back.',
  provider_unavailable: 'The payment service could not be reached.',
};

export function failureText(code: string | null | undefined): string {
  return (code && FAILURE_TEXT[code]) || 'The payment did not go through.';
}

export function money(amount: number): string {
  return amount.toLocaleString(undefined, { style: 'currency', currency: 'USD' });
}
