// Pure rules behind the dispatch board and the offer controls.
import type { AssignWarning, Job } from '../api/dispatch';

export type BoardColumn = 'unassigned' | 'offered' | 'active' | 'late';

// Every status that can appear on the board. completed and cancelled are done.
export const OPEN_STATUSES = [
  'pending',
  'rejected',
  'offered',
  'assigned',
  'accepted',
  'en_route',
  'on_site',
  'en_route_dropoff',
] as const;

// The truck should have reached pickup by the scheduled time.
const NOT_YET_AT_PICKUP = new Set(['pending', 'rejected', 'offered', 'assigned', 'accepted', 'en_route']);

export function isLate(job: Pick<Job, 'status' | 'scheduled_at'>, now: number): boolean {
  if (!NOT_YET_AT_PICKUP.has(job.status)) return false;
  const due = Date.parse(job.scheduled_at);
  return Number.isFinite(due) && due < now;
}

// A job sits in exactly one column; late wins over its status column.
export function boardColumn(job: Pick<Job, 'status' | 'scheduled_at'>, now: number): BoardColumn | null {
  if (!(OPEN_STATUSES as readonly string[]).includes(job.status)) return null;
  if (isLate(job, now)) return 'late';
  if (job.status === 'pending' || job.status === 'rejected') return 'unassigned';
  if (job.status === 'offered') return 'offered';
  return 'active';
}

export function groupBoard<T extends Pick<Job, 'status' | 'scheduled_at'>>(
  jobs: T[],
  now: number,
): Record<BoardColumn, T[]> {
  const out: Record<BoardColumn, T[]> = { unassigned: [], offered: [], active: [], late: [] };
  for (const job of jobs) {
    const column = boardColumn(job, now);
    if (column) out[column].push(job);
  }
  // Most urgent first.
  for (const list of Object.values(out)) {
    list.sort((a, b) => Date.parse(a.scheduled_at) - Date.parse(b.scheduled_at));
  }
  return out;
}

export function canOffer(status: string): boolean {
  return status === 'pending' || status === 'rejected';
}

export function warningText(warnings: AssignWarning[] | undefined, driverName: string): string | null {
  if (!warnings?.length) return null;
  const parts = warnings.map((w) =>
    w === 'off_duty' ? 'is off duty' : w === 'busy' ? 'already has a job in progress' : w,
  );
  return `The offer was sent, but ${driverName} ${parts.join(' and ')}.`;
}
