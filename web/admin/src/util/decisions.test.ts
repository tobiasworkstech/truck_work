import { describe, expect, it } from 'vitest';
import { declineReasonError, reasonLabel } from './reasons';
import { changedTime, toLocalInput } from './localTime';

describe('booking decisions', () => {
  it('requires a decline reason of at most 500 characters', () => {
    expect(declineReasonError('  ')).not.toBeNull();
    expect(declineReasonError('x'.repeat(501))).not.toBeNull();
    expect(declineReasonError('No truck that day')).toBeNull();
  });
  it('sends a time on approve only when it was changed', () => {
    const requested = '2026-03-01T12:00:30Z';
    expect(changedTime(toLocalInput(requested), requested)).toBeUndefined();
    expect(changedTime('', requested)).toBeUndefined();
    const later = toLocalInput('2026-03-02T12:00:00Z');
    expect(changedTime(later, requested)).toBe('2026-03-02T12:00:00.000Z');
  });
  it('labels reason codes and passes unknown ones through', () => {
    expect(reasonLabel('site_closed')).toBe('Site closed');
    expect(reasonLabel('offer_expired')).toBe('Offer expired');
    expect(reasonLabel('mystery')).toBe('mystery');
  });
});
