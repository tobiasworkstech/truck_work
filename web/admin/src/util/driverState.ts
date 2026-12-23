import type { Driver, Job } from '../api/dispatch';

export type Availability = 'available' | 'busy' | 'off duty';

// Used only when the API does not send active_jobs.
export const BUSY_JOB_STATUSES: ReadonlySet<string> = new Set([
  'assigned',
  'offered',
  'accepted',
  'en_route',
  'on_site',
  'en_route_dropoff',
]);

export function busyDriverIds(jobs: Pick<Job, 'status' | 'driver_id'>[]): Set<string> {
  const ids = new Set<string>();
  for (const job of jobs) {
    if (job.driver_id && BUSY_JOB_STATUSES.has(job.status)) ids.add(job.driver_id);
  }
  return ids;
}

// Off duty wins: that is what a dispatcher needs to know before offering.
export function availability(
  driver: Pick<Driver, 'id' | 'on_duty' | 'active_jobs'>,
  busyIds: ReadonlySet<string> = new Set(),
): Availability {
  if (driver.on_duty === false) return 'off duty';
  const busy = driver.active_jobs != null ? driver.active_jobs > 0 : busyIds.has(driver.id);
  return busy ? 'busy' : 'available';
}
