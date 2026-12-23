import { listOf } from '../util/list';
import { ticketsApi } from './client';

export interface Ticket {
  id: string;
  job_id: string;
  status: string;
  completed_at?: string | null;
  // Absent on a server without ticket review.
  review_status?: 'none' | 'confirmed' | 'disputed' | 'resolved' | string;
  disputed_at?: string | null;
  dispute_reason?: string | null;
  resolved_note?: string | null;
  resolved_outcome?: string | null;
  resolved_at?: string | null;
}

export const MAX_DISPUTE_LENGTH = 500;

async function get(id: string): Promise<Ticket> {
  const raw = await ticketsApi.get<Ticket | { ticket: Ticket }>(`/tickets/${id}`);
  return 'ticket' in raw ? raw.ticket : raw;
}

export const ticketReviewApi = {
  get,
  // The server scopes the list to the customer's own tickets.
  forJob: async (jobId: string): Promise<Ticket | null> => {
    const q = new URLSearchParams({ job_id: jobId });
    const raw = await ticketsApi.get<unknown>(`/tickets?${q.toString()}`);
    return listOf<Ticket>(raw, 'tickets', 'items').find((t) => t.job_id === jobId) ?? null;
  },
  confirm: (id: string) => ticketsApi.post<Ticket>(`/tickets/${id}/confirm`),
  dispute: (id: string, reason: string) => ticketsApi.post<Ticket>(`/tickets/${id}/dispute`, { reason }),
};
