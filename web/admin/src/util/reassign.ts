import { MAX_REASON_LENGTH } from './reasons';

const REASSIGNABLE = new Set(['accepted', 'en_route', 'on_site', 'en_route_dropoff']);

export function canReassign(status: string): boolean {
  return REASSIGNABLE.has(status);
}

export function reassignReasonError(text: string): string | null {
  const t = text.trim();
  if (!t) return 'Give a reason for moving the job.';
  if (t.length > MAX_REASON_LENGTH) return `Keep the reason under ${MAX_REASON_LENGTH} characters.`;
  return null;
}
