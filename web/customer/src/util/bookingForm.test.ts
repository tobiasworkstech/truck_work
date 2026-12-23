import { describe, expect, it } from 'vitest';
import { BookingForm, EMPTY_FORM, toRequest, validateBooking } from './bookingForm';

const now = Date.parse('2026-03-01T12:00:00Z');
const good: BookingForm = {
  ...EMPTY_FORM,
  pickup: ' North quarry ',
  dropoff: 'Lot 4',
  material: 'gravel',
  when: '2026-03-02T08:00:00Z',
};

describe('request a haul validation', () => {
  it('accepts a complete form', () => {
    expect(validateBooking(good, now)).toEqual({});
  });
  it('names every missing field', () => {
    expect(Object.keys(validateBooking(EMPTY_FORM, now)).sort()).toEqual([
      'dropoff',
      'material',
      'pickup',
      'when',
    ]);
  });
  it('refuses past times, long text and unreadable links', () => {
    const e = validateBooking(
      { ...good, when: '2026-03-01T11:00:00Z', notes: 'x'.repeat(1001), pickupLink: 'somewhere' },
      now,
    );
    expect(Object.keys(e).sort()).toEqual(['notes', 'pickupLink', 'when']);
  });
  it('builds the request, with coordinates only when given', () => {
    const r = toRequest({ ...good, dropoffLink: '41.5, -87.25' }, 'c1');
    expect(r).toMatchObject({
      customer_id: 'c1',
      pickup: 'North quarry',
      dropoff_lat: 41.5,
      dropoff_lng: -87.25,
      requested_for: '2026-03-02T08:00:00.000Z',
    });
    expect('pickup_lat' in r).toBe(false);
    expect(r.notes).toBeUndefined();
  });
});
