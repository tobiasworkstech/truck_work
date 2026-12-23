import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import { cents, amountLocked, canReopen, failureText, isProcessing, newIdempotencyKey, Payment, PaymentState, Payable, paymentView, showSimulatedNote, singleFlight, submitPayment } from './payment';

const at = '2026-12-22T10:00:00Z';
const pay = (state: PaymentState, extra: Partial<Payment> = {}): Payment => ({
  state,
  simulated: true,
  created_at: at,
  updated_at: at,
  ...extra,
});
const open: Payable = { status: 'pending', payable: true };

describe('paymentView', () => {
  it('is none without the fields, whatever the status', () => {
    for (const status of ['draft', 'pending', 'paid', 'overdue']) {
      expect(paymentView({ status })).toBe('none');
      expect(paymentView({ status, payable: false, payment: null })).toBe('none');
      expect(showSimulatedNote({ status })).toBe(false);
    }
  });

  it('follows payable and payment', () => {
    expect(paymentView(open)).toBe('payable');
    expect(paymentView({ status: 'processing', payment: pay('processing') })).toBe('processing');
    expect(paymentView({ status: 'paid', payment: pay('settled') })).toBe('paid');
    expect(paymentView({ status: 'pending', payment: pay('failed') })).toBe('failed');
    expect(paymentView({ status: 'payment_returned', payment: pay('returned') })).toBe('returned');
    expect(showSimulatedNote(open)).toBe(true);
    expect(showSimulatedNote({ status: 'paid', payment: pay('settled') })).toBe(true);
    expect(isProcessing({ status: 'processing' })).toBe(true);
    expect(isProcessing(open)).toBe(false);
  });
});

describe('singleFlight', () => {
  it('sends once for a double click, then allows another try', async () => {
    const once = singleFlight();
    let release = () => {};
    const send = vi.fn(() => new Promise<void>((r) => (release = r)));
    const first = once(send);
    expect(await once(send)).toBeUndefined();
    expect(send).toHaveBeenCalledTimes(1);
    release();
    await first;
    once(send);
    expect(send).toHaveBeenCalledTimes(2);
  });
});

describe('submitPayment', () => {
  const offline = () => Promise.reject(new TypeError('Failed to fetch'));
  const reject = (status: number) => () => Promise.reject(new ApiError(status, 'x'));

  it('returns the accepted record without reading again', async () => {
    const reread = vi.fn();
    const record = { status: 'processing', payment: pay('processing') };
    expect(await submitPayment(open, async () => record, reread)).toEqual({ record, message: null });
    expect(reread).not.toHaveBeenCalled();
  });

  it('re-reads after a lost answer and shows what happened, not an error', async () => {
    for (const state of ['processing', 'settled', 'failed'] as const) {
      const record = { status: 'pending', payment: pay(state) };
      expect(await submitPayment(open, offline, async () => record)).toEqual({ record, message: null });
    }
  });

  it('never claims failure when the outcome is unknown', async () => {
    const same = await submitPayment(open, offline, async () => open);
    expect(same.message).toContain('did not get an answer');
    const lost = await submitPayment(open, offline, offline);
    expect(lost.record).toBeNull();
    expect(lost.message).toContain('do not know whether');
    for (const m of [same.message, lost.message]) expect(m).not.toMatch(/fail/i);
  });

  it('does not take an earlier failed attempt for this one', async () => {
    const before = { ...open, payment: pay('failed') };
    expect((await submitPayment(before, offline, async () => before)).message).not.toBeNull();
  });

  const changed = () => Promise.reject(new ApiError(409, '{"error":"amount_changed"}\n'));

  it('asks for the new amount after amount_changed, without sending again', async () => {
    const pay = vi.fn(changed);
    const record = { ...open, amount: 500 };
    expect(await submitPayment(open, pay, async () => record)).toEqual({ record, message: null, amountChanged: true });
    expect(pay).toHaveBeenCalledTimes(1);
  });

  it('does not ask again when the new amount cannot be read or a payment is already running', async () => {
    const lost = await submitPayment(open, changed, offline);
    expect(lost.amountChanged).toBeUndefined();
    expect(lost.message).toContain('could not load');
    const running = { status: 'processing', payment: pay('processing') };
    expect(await submitPayment(open, changed, async () => running)).toEqual({ record: running, message: null });
  });

  it('explains a refusal', async () => {
    expect((await submitPayment(open, reject(503), async () => open)).message).toContain('unavailable');
    expect((await submitPayment(open, reject(409), async () => open)).message).toContain('cannot be paid');
    expect((await submitPayment(open, reject(404), async () => open)).message).toContain('not accepted');
  });
});

it('makes a fresh UUID key each time', () => {
  const a = newIdempotencyKey();
  expect(a).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  expect(newIdempotencyKey()).not.toBe(a);
});

it('locks the amount and offers Reopen only for a returned payment', () => {
  for (const s of ['processing', 'paid', 'payment_returned']) expect(amountLocked(s)).toBe(true);
  for (const s of ['draft', 'pending', 'overdue']) expect(amountLocked(s)).toBe(false);
  expect(canReopen({ status: 'payment_returned', payment: pay('returned') })).toBe(true);
  expect(canReopen({ status: 'pending', payment: pay('returned') })).toBe(false);
  expect(failureText('insufficient_funds')).toBe('Insufficient funds');
});

it('sends the shown amount in whole cents', () => {
  expect(cents(1450.5)).toBe(145050);
  expect(cents(0.1 + 0.2)).toBe(30);
  expect(cents(19.99)).toBe(1999);
});
