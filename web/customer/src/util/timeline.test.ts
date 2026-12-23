import { describe, expect, it } from 'vitest';
import { TERMINAL_STATUSES, timelineSteps } from './timeline';

const at = '2026-03-01T12:00:00Z';

describe('customer timeline', () => {
  it('shows customer steps only, with the cancel reason', () => {
    const steps = timelineSteps([
      { from: '', to: 'pending', at },
      { to: 'offered', at },
      { to: 'rejected', at, reason: 'too_far' },
      { from: 'offered', to: 'pending', at, reason: 'offer_expired' },
      { to: 'accepted', at },
      { to: 'cancelled', at, reason: 'weather' },
    ]);
    expect(steps.map((s) => s.title)).toEqual(['Job created', 'Driver accepted', 'Cancelled']);
    expect(steps[2].detail).toBe('Weather');
    expect(steps[0].detail).toBeUndefined();
  });
  it('keeps polling a rejected job', () => {
    expect(TERMINAL_STATUSES.has('rejected')).toBe(false);
    expect(TERMINAL_STATUSES.has('completed')).toBe(true);
    expect(TERMINAL_STATUSES.has('cancelled')).toBe(true);
  });
});
