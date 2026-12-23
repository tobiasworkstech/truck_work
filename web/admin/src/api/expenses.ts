import { cursorOf, listOf } from '../util/list';
import { payoutsApi } from './client';

export interface Expense {
  id: string;
  job_id: string;
  driver_id: string;
  kind: string;
  amount_cents: number;
  note?: string | null;
  has_receipt?: boolean;
  status: 'submitted' | 'approved' | 'rejected';
  payout_id?: string | null;
  created_at: string;
  decided_at?: string | null;
  decision_note?: string | null;
}

export const expensesApi = {
  list: async (params: { status?: string; jobId?: string; cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.status) q.set('status', params.status);
    if (params.jobId) q.set('job_id', params.jobId);
    if (params.cursor) q.set('cursor', params.cursor);
    if (params.limit) q.set('limit', String(params.limit));
    const qs = q.toString();
    const raw = await payoutsApi.get<unknown>(`/expenses${qs ? `?${qs}` : ''}`);
    return { expenses: listOf<Expense>(raw, 'expenses', 'items'), next_cursor: cursorOf(raw) };
  },
  approve: (id: string) => payoutsApi.post<Expense>(`/expenses/${id}/approve`, {}),
  reject: (id: string, note: string) => payoutsApi.post<Expense>(`/expenses/${id}/reject`, { note }),
  // Needs the session or bearer token, so it is loaded through AuthedImage.
  receiptPath: (id: string) => `/api/payouts/expenses/${id}/receipt`,
};
