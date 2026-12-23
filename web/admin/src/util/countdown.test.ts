import { describe, expect, it } from 'vitest';
import { offerCountdown } from './countdown';

const now = Date.parse('2026-03-01T12:00:00Z');

describe('offerCountdown', () => {
  it('counts down in minutes and hours', () => {
    expect(offerCountdown('2026-03-01T12:15:00Z', now)).toBe('15:00');
    expect(offerCountdown('2026-03-01T12:00:05Z', now)).toBe('0:05');
    expect(offerCountdown('2026-03-01T13:02:03Z', now)).toBe('1:02:03');
  });
  it('says expired at and after the deadline', () => {
    expect(offerCountdown('2026-03-01T12:00:00Z', now)).toBe('expired');
    expect(offerCountdown('2026-03-01T11:00:00Z', now)).toBe('expired');
  });
  it('shows nothing without an expiry', () => {
    expect(offerCountdown(null, now)).toBeNull();
    expect(offerCountdown(undefined, now)).toBeNull();
    expect(offerCountdown('x', now)).toBeNull();
  });
});
