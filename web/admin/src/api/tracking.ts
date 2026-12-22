import { trackingApi } from './client';

export interface TrackingLocation {
  ID: string;
  JobID: string;
  DriverID: string;
  Latitude: number;
  Longitude: number;
  Accuracy: number;
  Heading: number;
  Speed: number;
  PingedAt: string;
  CreatedAt: string;
}

export const trackingResource = {
  // tracking-svc serves these under /tracking/*; the gateway strips the full
  // /api/tracking prefix, so the path here must re-include the /tracking
  // segment (mirrors how dispatch→/jobs and tickets→/tickets are wired).
  live: () => trackingApi.get<TrackingLocation[]>('/tracking/live'),
  history: (jobId: string) => trackingApi.get<TrackingLocation[]>(`/tracking/history/${jobId}`),
};
