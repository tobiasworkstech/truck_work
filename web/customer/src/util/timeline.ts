import type { TimelineEvent } from '../api/dispatch';

const STEPS: Record<string, string> = {
  pending: 'Job created',
  accepted: 'Driver accepted',
  en_route: 'Driver on the way to pickup',
  on_site: 'Driver at pickup',
  en_route_dropoff: 'On the way to dropoff',
  completed: 'Completed',
  cancelled: 'Cancelled',
};

const CANCEL_REASONS: Record<string, string> = {
  customer_request: 'At your request',
  weather: 'Weather',
  site_closed: 'Site closed',
  no_driver: 'No driver available',
  duplicate: 'Duplicate booking',
  other: 'Other',
};

export interface Step {
  title: string;
  detail?: string;
  at: string;
}

// The server already leaves offers and rejections out for customers; anything
// else unknown is dropped here too.
export function timelineSteps(events: TimelineEvent[]): Step[] {
  return events.flatMap((e) => {
    // Only the first 'pending' row is the creation; a later one is internal.
    const title = e.to === 'pending' && e.from ? undefined : STEPS[e.to];
    if (!title) return [];
    const reason = e.to === 'cancelled' && e.reason ? CANCEL_REASONS[e.reason] : undefined;
    return [{ title, at: e.at, ...(reason && { detail: reason }) }];
  });
}

// 'rejected' is not final: dispatch offers the job to someone else.
export const TERMINAL_STATUSES: ReadonlySet<string> = new Set(['completed', 'cancelled']);
