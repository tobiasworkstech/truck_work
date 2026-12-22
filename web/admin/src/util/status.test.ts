import { describe, expect, it } from 'vitest';
import { jobsInFlight, statusText } from './status';

describe('job status helpers', () => {
  it('replaces every underscore', () => {
    expect(statusText('en_route_dropoff')).toBe('en route dropoff');
    expect(statusText('completed')).toBe('completed');
  });

  it('counts both driving legs as in flight', () => {
    expect(
      jobsInFlight({ accepted: 1, en_route: 2, on_site: 3, en_route_dropoff: 4, offered: 5, completed: 6 }),
    ).toBe(10);
    expect(jobsInFlight({})).toBe(0);
  });
});
