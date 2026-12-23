import { ticketsApi } from './client';

export type TicketStatus = 'pending' | 'in_progress' | 'completed';

export const TICKET_STATUSES: TicketStatus[] = ['pending', 'in_progress', 'completed'];

export interface Ticket {
  id: string;
  job_id: string;
  driver_id: string;
  status: TicketStatus;
  notes: string;
  photo_keys: string[];
  route_distance_meters?: number | null;
  route_duration_seconds?: number | null;
  route_source?: string;
  route_profile?: string;
  route_computed_at?: string | null;
  created_at: string;
  updated_at: string;
  completed_at?: string | null;
  review_status?: 'none' | 'confirmed' | 'disputed' | 'resolved' | string;
  disputed_at?: string | null;
  dispute_reason?: string | null;
  resolved_note?: string | null;
  resolved_outcome?: DisputeOutcome | null;
  resolved_at?: string | null;
}

export interface TicketDetail {
  ticket: Ticket;
  photo_urls: string[];
}

export interface TicketsPage {
  tickets: Ticket[];
  next_cursor?: string;
}

export type DisputeOutcome = 'upheld' | 'adjusted' | 'declined';

export const OUTCOMES: { value: DisputeOutcome; label: string; help: string }[] = [
  { value: 'upheld', label: 'Upheld', help: 'The customer is right.' },
  { value: 'adjusted', label: 'Adjusted', help: 'Something is changed, such as the invoice amount.' },
  { value: 'declined', label: 'Declined', help: 'Nothing changes.' },
];

export const ticketsResource = {
  // Filtered again here, in case the server does not filter by review status.
  disputed: async (cursor?: string, limit = 100): Promise<TicketsPage> => {
    const q = new URLSearchParams({ review_status: 'disputed', limit: String(limit) });
    if (cursor) q.set('cursor', cursor);
    const page = await ticketsApi.get<TicketsPage>(`/tickets?${q.toString()}`);
    return { ...page, tickets: (page.tickets ?? []).filter((t) => t.review_status === 'disputed') };
  },
  resolve: (id: string, note: string, outcome: DisputeOutcome) =>
    ticketsApi.post<Ticket>(`/tickets/${id}/resolve`, { note, outcome }),
  list: (params: { status?: TicketStatus; job_id?: string; driver_id?: string; customer_id?: string; cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.status) q.set('status', params.status);
    if (params.job_id) q.set('job_id', params.job_id);
    if (params.driver_id) q.set('driver_id', params.driver_id);
    if (params.customer_id) q.set('customer_id', params.customer_id);
    if (params.cursor) q.set('cursor', params.cursor);
    if (params.limit) q.set('limit', String(params.limit));
    const qs = q.toString();
    return ticketsApi.get<TicketsPage>(`/tickets${qs ? `?${qs}` : ''}`);
  },
  // The (at most one) ticket of a job; null when there is none yet.
  findForJob: async (jobId: string): Promise<TicketDetail | null> => {
    const { tickets } = await ticketsResource.list({ job_id: jobId });
    const match = tickets.find((t) => t.job_id === jobId);
    if (!match) return null;
    return ticketsResource.get(match.id);
  },
  // GET /tickets/{id} returns either a bare Ticket (when MinIO disabled)
  // or {ticket, photo_urls}. Normalize here.
  get: async (id: string): Promise<TicketDetail> => {
    const raw = await ticketsApi.get<TicketDetail | Ticket>(`/tickets/${id}`);
    if ('ticket' in raw) return raw;
    return { ticket: raw, photo_urls: [] };
  },
  uploadPhoto: (id: string, file: File) => {
    const fd = new FormData();
    fd.append('photo', file);
    return ticketsApi.postForm<{ ticket: Ticket; key: string }>(
      `/tickets/${id}/photo`,
      fd,
    );
  },
  complete: (id: string, notes: string) =>
    ticketsApi.post<Ticket>(`/tickets/${id}/complete`, { notes }),
};
