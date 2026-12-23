import { dispatchApi } from './client';

export type JobStatus =
  | 'pending'
  | 'assigned'
  | 'offered'
  | 'accepted'
  | 'rejected'
  | 'en_route'           // leg 1: driving to pickup
  | 'on_site'            // arrived at pickup
  | 'en_route_dropoff'   // leg 2: driving to dropoff
  | 'completed'
  | 'cancelled';

export const JOB_STATUSES: JobStatus[] = [
  'pending',
  'assigned',
  'offered',
  'accepted',
  'rejected',
  'en_route',
  'on_site',
  'en_route_dropoff',
  'completed',
  'cancelled',
];

export interface Job {
  id: string;
  customer_id: string;
  driver_id?: string | null;
  // Sent by the read endpoints only.
  customer_name?: string;
  driver_name?: string;
  status: JobStatus;
  pickup: string;
  pickup_lat?: number | null;
  pickup_lng?: number | null;
  dropoff: string;
  dropoff_lat?: number | null;
  dropoff_lng?: number | null;
  scheduled_at: string;
  // Set on the loads of an order.
  order_id?: string | null;
  load_number?: number | null;
  material?: string | null;
  created_at: string;
  updated_at: string;
}

export const jobsApi = {
  list: (params: { status?: JobStatus; customer_id?: string } = {}) => {
    const q = new URLSearchParams();
    if (params.status) q.set('status', params.status);
    if (params.customer_id) q.set('customer_id', params.customer_id);
    const qs = q.toString();
    return dispatchApi.get<{ jobs: Job[] }>(`/jobs${qs ? `?${qs}` : ''}`);
  },
  get: (id: string) => dispatchApi.get<Job>(`/jobs/${id}`),
  timeline: (id: string) =>
    dispatchApi.get<{ events: TimelineEvent[] }>(`/jobs/${id}/timeline`),
};

// Customers get no driver ids or notes; reason only comes with a cancellation.
export interface TimelineEvent {
  from?: string;
  to: string;
  at: string;
  reason?: string;
}

export type BookingStatus = 'pending' | 'approved' | 'declined' | 'withdrawn';

export interface NewBookingRequest {
  // Ignored by the server for a signed-in customer; used only with auth off.
  customer_id?: string;
  pickup: string;
  pickup_lat?: number;
  pickup_lng?: number;
  dropoff: string;
  dropoff_lat?: number;
  dropoff_lng?: number;
  material?: string;
  notes?: string;
  requested_for: string;
}

export interface BookingRequest extends NewBookingRequest {
  id: string;
  customer_id: string;
  status: BookingStatus;
  decline_reason?: string;
  job_id?: string;
  created_at: string;
  updated_at: string;
}

export const bookingsApi = {
  list: (cursor?: string) => {
    const q = new URLSearchParams({ limit: '50' });
    if (cursor) q.set('cursor', cursor);
    return dispatchApi.get<{ booking_requests: BookingRequest[]; next_cursor?: string }>(
      `/booking-requests?${q.toString()}`,
    );
  },
  create: (input: NewBookingRequest) => dispatchApi.post<BookingRequest>('/booking-requests', input),
  withdraw: (id: string) => dispatchApi.post<BookingRequest>(`/booking-requests/${id}/withdraw`),
};
