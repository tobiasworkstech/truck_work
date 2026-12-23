import { cursorOf, listOf } from '../util/list';
import { dispatchApi } from './client';

export type IncidentKind = 'delay' | 'breakdown' | 'site_closed' | 'load_refused' | 'other';

export interface Incident {
  id: string;
  job_id: string;
  driver_id?: string | null;
  kind: IncidentKind;
  note?: string | null;
  has_photo?: boolean;
  status: 'open' | 'resolved';
  created_at: string;
  resolved_at?: string | null;
  resolved_note?: string | null;
}

async function page(path: string) {
  const raw = await dispatchApi.get<unknown>(path);
  return { incidents: listOf<Incident>(raw, 'incidents', 'items'), next_cursor: cursorOf(raw) };
}

export const incidentsApi = {
  open: (params: { cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams({ status: 'open' });
    if (params.cursor) q.set('cursor', params.cursor);
    if (params.limit) q.set('limit', String(params.limit));
    return page(`/incidents?${q.toString()}`);
  },
  forJob: async (jobId: string) => (await page(`/jobs/${jobId}/incidents`)).incidents,
  resolve: (id: string, note?: string) =>
    dispatchApi.post<Incident>(`/incidents/${id}/resolve`, note ? { note } : {}),
  // Needs the session or bearer token, so it is loaded through AuthedImage.
  photoPath: (id: string) => `/api/dispatch/incidents/${id}/photo`,
};
