import { payoutsApi } from './client';

export interface Payout {
  id: string;
  driver_id: string;
  job_id: string | null;
  amount: number;
  status: string;
  created_at: string;
  updated_at: string;
  paid_at?: string | null;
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
  list: (params: { driverId?: string; cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.driverId) q.set('driver_id', params.driverId);
    if (params.cursor) q.set('cursor', params.cursor);
    if (params.limit) q.set('limit', String(params.limit));
    const qs = q.toString();
    return payoutsApi.get<PayoutListResponse>(`/payouts${qs ? `?${qs}` : ''}`);
  },
  get: (id: string) => payoutsApi.get<Payout>(`/payouts/${id}`),
  create: (data: CreatePayoutInput) => payoutsApi.post<Payout>('/payouts', data),
  setAmount: (id: string, amount: number) =>
    payoutsApi.put<Payout>(`/payouts/${id}`, { amount }),
  markPaid: (id: string) => payoutsApi.post<Payout>(`/payouts/${id}/pay`),
};
