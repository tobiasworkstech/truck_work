import type { Eta } from '../util/eta';
import { trackingApi } from './client';

// tracking-svc serves under /tracking/* behind the /api/tracking prefix.
export const trackingResource = {
  eta: (jobId: string) => trackingApi.get<Eta>(`/tracking/eta/${jobId}`),
};
