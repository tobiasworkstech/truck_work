import { describe, expect, it } from 'vitest';
import { availability, BUSY_JOB_STATUSES, busyDriverIds } from './driverState';

describe('driver availability', () => {
  it('counts a driver heading to the dropoff as busy', () => {
    expect(BUSY_JOB_STATUSES.has('en_route_dropoff')).toBe(true);
    const busy = busyDriverIds([
      { status: 'en_route_dropoff', driver_id: 'a' },
      { status: 'completed', driver_id: 'b' },
      { status: 'rejected', driver_id: 'c' },
    ]);
    expect([...busy]).toEqual(['a']);
  });
  it('prefers the API values, off duty first', () => {
    expect(availability({ id: 'a', on_duty: false, active_jobs: 2 })).toBe('off duty');
    expect(availability({ id: 'a', on_duty: true, active_jobs: 1 })).toBe('busy');
    expect(availability({ id: 'a', on_duty: true, active_jobs: 0 }, new Set(['a']))).toBe('available');
    expect(availability({ id: 'a' }, new Set(['a']))).toBe('busy');
    expect(availability({ id: 'a' })).toBe('available');
  });
});
