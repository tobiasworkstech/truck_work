import { listOf } from '../util/list';
import { dispatchApi } from './client';

export interface Customer {
  id: string;
  name: string;
  created_at: string;
  updated_at: string;
}

export interface Driver {
  id: string;
  name: string;
  status: string;
  // Sent by dispatch-svc since availability was added.
  on_duty?: boolean;
  duty_changed_at?: string | null;
  active_jobs?: number;
  created_at: string;
  updated_at: string;
}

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
  // Set only while the job is offered and offers expire.
  offered_at?: string | null;
  offer_expires_at?: string | null;
  // Set on the loads of an order.
  order_id?: string | null;
  load_number?: number | null;
  material?: string | null;
  // Unresolved incidents; staff only.
  open_incidents?: number;
  // Messages from the driver not yet read; staff and driver only.
  unread_messages?: number;
  created_at: string;
  updated_at: string;
}

export interface SuggestedDriver {
  driver_id: string;
  name: string;
  on_duty?: boolean;
  active_jobs?: number;
  distance_meters?: number | null;
  position_at?: string | null;
}

export interface Detention {
  job_id: string;
  on_site_minutes: number;
  free_minutes: number;
  billable_minutes: number;
  customer_cents: number;
  driver_cents: number;
  running: boolean;
}

export interface CreateJobInput {
  customer_id: string;
  pickup: string;
  pickup_lat?: number | null;
  pickup_lng?: number | null;
  dropoff: string;
  dropoff_lat?: number | null;
  dropoff_lng?: number | null;
  scheduled_at: string;
}

export interface JobsPage {
  jobs: Job[];
  next_cursor?: string;
}

export type AssignWarning = 'off_duty' | 'busy';

export type AssignResult = Job & { warnings?: AssignWarning[] };

export interface TimelineEvent {
  from?: string | null;
  to: string;
  at: string;
  actor_role: 'staff' | 'driver' | 'system';
  driver_id?: string | null;
  reason?: string | null;
  note?: string | null;
}

export interface CancelDetails {
  reason?: string;
  note?: string;
}

export type BookingStatus = 'pending' | 'approved' | 'declined' | 'withdrawn';

export interface BookingRequest {
  id: string;
  customer_id: string;
  pickup: string;
  pickup_lat?: number | null;
  pickup_lng?: number | null;
  dropoff: string;
  dropoff_lat?: number | null;
  dropoff_lng?: number | null;
  material?: string;
  notes?: string;
  requested_for: string;
  status: BookingStatus;
  decline_reason?: string | null;
  job_id?: string | null;
  created_at: string;
  updated_at: string;
  decided_at?: string | null;
}

export interface BookingRequestsPage {
  booking_requests: BookingRequest[];
  next_cursor?: string;
}

export interface ApproveChanges {
  scheduled_at?: string;
  pickup_lat?: number;
  pickup_lng?: number;
  dropoff_lat?: number;
  dropoff_lng?: number;
}

export const bookingsApi = {
  list: (params: { status?: BookingStatus; cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.status) q.set('status', params.status);
    if (params.cursor) q.set('cursor', params.cursor);
    if (params.limit) q.set('limit', String(params.limit));
    const qs = q.toString();
    return dispatchApi.get<BookingRequestsPage>(`/booking-requests${qs ? `?${qs}` : ''}`);
  },
  approve: (id: string, changes: ApproveChanges = {}) =>
    dispatchApi.post<{ booking_request: BookingRequest; job: Job }>(
      `/booking-requests/${id}/approve`,
      changes,
    ),
  decline: (id: string, reason: string) =>
    dispatchApi.post<BookingRequest>(`/booking-requests/${id}/decline`, { reason }),
};

export const jobsApi = {
  list: (params: { status?: JobStatus; driver_id?: string; cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.status) q.set('status', params.status);
    if (params.driver_id) q.set('driver_id', params.driver_id);
    if (params.cursor) q.set('cursor', params.cursor);
    if (params.limit) q.set('limit', String(params.limit));
    const qs = q.toString();
    return dispatchApi.get<JobsPage>(`/jobs${qs ? `?${qs}` : ''}`);
  },
  get: (id: string) => dispatchApi.get<Job>(`/jobs/${id}`),
  create: (input: CreateJobInput) => dispatchApi.post<Job>('/jobs', input),
  assign: (id: string, driver_id: string) =>
    dispatchApi.post<AssignResult>(`/jobs/${id}/assign`, { driver_id }),
  accept: (id: string) => dispatchApi.post<Job>(`/jobs/${id}/accept`, {}),
  reject: (id: string) => dispatchApi.post<Job>(`/jobs/${id}/reject`, {}),
  setStatus: (id: string, status: JobStatus, details: CancelDetails = {}) =>
    dispatchApi.post<Job>(`/jobs/${id}/status`, { status, ...details }),
  timeline: (id: string) =>
    dispatchApi.get<{ events: TimelineEvent[] }>(`/jobs/${id}/timeline`),
  reassign: (id: string, driver_id: string, reason: string) =>
    dispatchApi.post<AssignResult>(`/jobs/${id}/reassign`, { driver_id, reason }),
  suggestedDrivers: async (id: string) =>
    listOf<SuggestedDriver>(await dispatchApi.get<unknown>(`/jobs/${id}/suggested-drivers`), 'items'),
  detention: (id: string) => dispatchApi.get<Detention>(`/jobs/${id}/detention`),
};

export interface OnboardInput {
  name: string;
  email: string;
  phone?: string;
}

// Invite is the one-time credential bundle returned by the onboard
// endpoints. It is null when the environment has no identity provider
// wired (dev / auth off) — the record is created but no login exists.
export interface Invite {
  username: string;
  email: string;
  temp_password: string;
  login_url?: string;
}

export interface OnboardCustomerResult {
  customer: Customer;
  invite: Invite | null;
}

export interface OnboardDriverResult {
  driver: Driver;
  invite: Invite | null;
}

// Paginated envelopes. The backend returns a bare array for GET /customers
// (used by name lookups + dropdowns) but switches to {customers, next_cursor}
// when ?limit is present — so listPage always sends limit.
export interface CustomersPage {
  customers: Customer[];
  next_cursor?: string;
}
export interface DriversPage {
  drivers: Driver[];
  next_cursor?: string;
}

export const customersApi = {
  list: () => dispatchApi.get<Customer[]>('/customers'),
  listPage: (params: { cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.cursor) q.set('cursor', params.cursor);
    q.set('limit', String(params.limit ?? 50));
    return dispatchApi.get<CustomersPage>(`/customers?${q.toString()}`);
  },
  get: (id: string) => dispatchApi.get<Customer>(`/customers/${id}`),
  create: (input: { name: string }) => dispatchApi.post<Customer>('/customers', input),
  // Provisions a Keycloak login + the linked customer record.
  onboard: (input: OnboardInput) =>
    dispatchApi.post<OnboardCustomerResult>('/customers/onboard', input),
};

export const driversApi = {
  list: () => dispatchApi.get<Driver[]>('/drivers'),
  listPage: (params: { cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.cursor) q.set('cursor', params.cursor);
    q.set('limit', String(params.limit ?? 50));
    return dispatchApi.get<DriversPage>(`/drivers?${q.toString()}`);
  },
  get: (id: string) => dispatchApi.get<Driver>(`/drivers/${id}`),
  setDuty: (id: string, on_duty: boolean) =>
    dispatchApi.put<Driver>(`/drivers/${id}/duty`, { on_duty }),
  create: (input: { name: string }) => dispatchApi.post<Driver>('/drivers', input),
  // Provisions a Keycloak login + the linked driver record.
  onboard: (input: OnboardInput) =>
    dispatchApi.post<OnboardDriverResult>('/drivers/onboard', input),
};
