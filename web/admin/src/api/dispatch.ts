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
  status: JobStatus;
  pickup: string;
  pickup_lat?: number | null;
  pickup_lng?: number | null;
  dropoff: string;
  dropoff_lat?: number | null;
  dropoff_lng?: number | null;
  scheduled_at: string;
  created_at: string;
  updated_at: string;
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
    dispatchApi.post<Job>(`/jobs/${id}/assign`, { driver_id }),
  accept: (id: string) => dispatchApi.post<Job>(`/jobs/${id}/accept`, {}),
  reject: (id: string) => dispatchApi.post<Job>(`/jobs/${id}/reject`, {}),
  setStatus: (id: string, status: JobStatus) =>
    dispatchApi.post<Job>(`/jobs/${id}/status`, { status }),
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
  create: (input: { name: string }) => dispatchApi.post<Driver>('/drivers', input),
  // Provisions a Keycloak login + the linked driver record.
  onboard: (input: OnboardInput) =>
    dispatchApi.post<OnboardDriverResult>('/drivers/onboard', input),
};
