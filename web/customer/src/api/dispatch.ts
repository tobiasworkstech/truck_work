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
};
