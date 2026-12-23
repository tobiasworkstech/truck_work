import { describe, expect, it } from 'vitest';
import { boardColumn, canOffer, groupBoard, isLate, warningText } from './jobBoard';
import type { JobStatus } from '../api/dispatch';

const now = Date.parse('2026-03-01T12:00:00Z');
const past = '2026-03-01T11:00:00Z';
const future = '2026-03-01T13:00:00Z';
const job = (status: JobStatus, scheduled_at = future) => ({ status, scheduled_at });

describe('dispatch board grouping', () => {
  it('puts each open status in one column and drops finished jobs', () => {
    expect(boardColumn(job('pending'), now)).toBe('unassigned');
    expect(boardColumn(job('rejected'), now)).toBe('unassigned');
    expect(boardColumn(job('offered'), now)).toBe('offered');
    for (const s of ['assigned', 'accepted', 'en_route', 'on_site', 'en_route_dropoff'] as const) {
      expect(boardColumn(job(s), now)).toBe('active');
    }
    expect(boardColumn(job('completed', past), now)).toBeNull();
    expect(boardColumn(job('cancelled', past), now)).toBeNull();
  });

  it('is late only until the truck reaches pickup', () => {
    expect(isLate(job('pending', past), now)).toBe(true);
    expect(isLate(job('en_route', past), now)).toBe(true);
    expect(isLate(job('on_site', past), now)).toBe(false);
    expect(isLate(job('en_route_dropoff', past), now)).toBe(false);
    expect(isLate(job('pending', future), now)).toBe(false);
    expect(isLate(job('pending', 'nonsense'), now)).toBe(false);
  });

  it('lists a late job once, soonest first', () => {
    const g = groupBoard([job('offered', past), job('pending', '2026-03-01T09:00:00Z'), job('pending')], now);
    expect(g.late.map((j) => j.status)).toEqual(['pending', 'offered']);
    expect(g.offered).toHaveLength(0);
    expect(g.unassigned).toHaveLength(1);
  });

  it('offers only jobs without a driver', () => {
    expect(canOffer('pending')).toBe(true);
    expect(canOffer('rejected')).toBe(true);
    expect(canOffer('offered')).toBe(false);
    expect(canOffer('accepted')).toBe(false);
  });

  it('words the warnings', () => {
    expect(warningText(undefined, 'Ana')).toBeNull();
    expect(warningText([], 'Ana')).toBeNull();
    expect(warningText(['off_duty', 'busy'], 'Ana')).toBe(
      'The offer was sent, but Ana is off duty and already has a job in progress.',
    );
  });
});
