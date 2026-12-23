import { listOf } from '../util/list';
import { Payable, Payment } from '../util/payment';
import { payoutsApi } from './client';

export interface Payout extends Payable {
  // Waiting charge worked out from the time on site. Never applied by the server.
  detention_minutes?: number | null;
  detention_suggested_cents?: number | null;
  id: string;
  driver_id: string;
  job_id: string | null;
  amount: number;
  status: string;
  created_at: string;
  updated_at: string;
  paid_at?: string | null;
  // Approved expenses, and amount plus expenses: what is transferred.
  // "expenses": a payout of its own for expenses, with no amount for the job.
  kind?: 'job' | 'expenses';
  expenses_cents?: number | null;
  total_cents?: number | null;
  // With simulated payments: not payable until the job is completed.
  awaiting_completion?: boolean;
}

export interface PayoutListResponse {
  items: Payout[];
  next_cursor?: string;
}

export interface CreatePayoutInput {
  driver_id: string;
  job_id?: string;
  amount: number;
}

// Paths include the `/payouts` resource segment — the gateway strips the
// `/api/payouts` prefix before forwarding to payout-svc's `GET /payouts`.
export const payoutResource = {
  list: (params: { driverId?: string; status?: string; cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.driverId) q.set('driver_id', params.driverId);
    if (params.status) q.set('status', params.status);
    if (params.cursor) q.set('cursor', params.cursor);
    if (params.limit) q.set('limit', String(params.limit));
    const qs = q.toString();
    return payoutsApi.get<PayoutListResponse>(`/payouts${qs ? `?${qs}` : ''}`);
  },
  get: (id: string) => payoutsApi.get<Payout>(`/payouts/${id}`),
  create: (data: CreatePayoutInput) => payoutsApi.post<Payout>('/payouts', data),
  setAmount: (id: string, amount: number) =>
    payoutsApi.put<Payout>(`/payouts/${id}`, { amount }),
  markPaid: (id: string, expectedCents: number) =>
    payoutsApi.post<Payout>(`/payouts/${id}/pay`, { expected_amount_cents: expectedCents }),
  // The same route as markPaid; with simulated payments it answers 202.
  pay: (id: string, expectedCents: number, key: string) =>
    payoutsApi.post<Payout>(
      `/payouts/${id}/pay`,
      { expected_amount_cents: expectedCents },
      { 'Idempotency-Key': key },
    ),
  reopen: (id: string) => payoutsApi.post<Payout>(`/payouts/${id}/reopen`),
  attempts: async (id: string) =>
    listOf<Payment>(await payoutsApi.get<unknown>(`/payouts/${id}/payments`), 'items', 'payments'),
};
