// Order and labels of the drivers offered in the assign and reassign pickers.
import type { Driver, SuggestedDriver } from '../api/dispatch';
import { availability } from './driverState';

export interface DriverChoice {
  id: string;
  name: string;
  on_duty?: boolean;
  active_jobs?: number;
  distance_meters?: number | null;
}

// Suggested drivers first, in the server's order, then anyone it left out.
// Without suggestions this is the plain driver list.
export function driverChoices(
  drivers: Driver[],
  suggested: SuggestedDriver[] | undefined,
  excludeId?: string | null,
): DriverChoice[] {
  const byId = new Map(drivers.map((d) => [d.id, d] as const));
  const out: DriverChoice[] = [];
  const seen = new Set<string>();
  for (const s of suggested ?? []) {
    if (seen.has(s.driver_id)) continue;
    seen.add(s.driver_id);
    const d = byId.get(s.driver_id);
    out.push({
      id: s.driver_id,
      name: s.name || d?.name || s.driver_id.slice(0, 8),
      on_duty: s.on_duty ?? d?.on_duty,
      active_jobs: s.active_jobs ?? d?.active_jobs,
      distance_meters: s.distance_meters,
    });
  }
  for (const d of drivers) {
    if (!seen.has(d.id)) out.push({ id: d.id, name: d.name, on_duty: d.on_duty, active_jobs: d.active_jobs });
  }
  return out.filter((c) => c.id !== excludeId);
}

export function milesText(meters: number): string {
  const miles = meters / 1609.344;
  return `${miles < 10 ? miles.toFixed(1) : Math.round(miles)} mi`;
}

export function choiceLabel(c: DriverChoice, busyIds: ReadonlySet<string> = new Set()): string {
  const state = availability(c, busyIds);
  const parts = [c.name];
  if (c.distance_meters != null) parts.push(milesText(c.distance_meters));
  if (state !== 'available') parts.push(state);
  return parts.join(' · ');
}

// What the dispatcher should know before offering to this driver.
export function choiceWarning(c: DriverChoice | undefined): string | null {
  if (!c) return null;
  const parts: string[] = [];
  if (c.on_duty === false) parts.push('is off duty');
  if ((c.active_jobs ?? 0) > 0) parts.push('already has a job in progress');
  return parts.length ? `${c.name} ${parts.join(' and ')}. You can still send the offer.` : null;
}
