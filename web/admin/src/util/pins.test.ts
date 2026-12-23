import { describe, expect, it } from 'vitest';
import type { BookingRequest } from '../api/dispatch';
import { approveChanges, missingPins, pinOf } from './pins';

const request = (extra: Partial<BookingRequest> = {}) => ({ ...extra }) as BookingRequest;

describe('booking map pins', () => {
  it('warns about each end with no pin', () => {
    expect(missingPins(request(), {})).toEqual(['pickup', 'dropoff']);
    expect(missingPins(request({ pickup_lat: 0, pickup_lng: 0 }), {})).toEqual(['dropoff']);
    expect(missingPins(request(), { pickup: { lat: 1, lng: 2 }, dropoff: { lat: 3, lng: 4 } })).toEqual([]);
    expect(missingPins(request({ pickup_lat: 1 }), {})).toContain('pickup');
  });

  it('sends only what changed, in pairs', () => {
    expect(approveChanges(undefined, {})).toEqual({});
    expect(approveChanges('2026-12-24T09:00:00.000Z', { dropoff: { lat: 3, lng: 4 } })).toEqual({
      scheduled_at: '2026-12-24T09:00:00.000Z',
      dropoff_lat: 3,
      dropoff_lng: 4,
    });
  });

  it('needs both coordinates for a pin', () => {
    expect(pinOf(1, null)).toBeNull();
    expect(pinOf(undefined, 2)).toBeNull();
    expect(pinOf(1, 2)).toEqual({ lat: 1, lng: 2 });
  });
});
