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
}

export interface TicketDetail {
  ticket: Ticket;
  photo_urls: string[];
}

export interface TicketsPage {
  tickets: Ticket[];
  next_cursor?: string;
}

export const ticketsResource = {
  list: (params: { status?: TicketStatus; driver_id?: string; customer_id?: string; cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.status) q.set('status', params.status);
    if (params.driver_id) q.set('driver_id', params.driver_id);
    if (params.customer_id) q.set('customer_id', params.customer_id);
    if (params.cursor) q.set('cursor', params.cursor);
    if (params.limit) q.set('limit', String(params.limit));
    const qs = q.toString();
    return ticketsApi.get<TicketsPage>(`/tickets${qs ? `?${qs}` : ''}`);
  },
  // Locate the (at most one) ticket attached to a job. Iterates the staff
  // tickets list — for admin/dispatcher this returns everything, so we filter
  // client-side. Returns null when no ticket exists yet.
  findForJob: async (jobId: string): Promise<TicketDetail | null> => {
    const { tickets } = await ticketsResource.list();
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
