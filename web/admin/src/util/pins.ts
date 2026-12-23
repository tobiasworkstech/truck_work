import type { ApproveChanges, BookingRequest } from '../api/dispatch';

export interface Pin {
  lat: number;
  lng: number;
}

export interface Pins {
  pickup?: Pin | null;
  dropoff?: Pin | null;
}

export function pinOf(lat?: number | null, lng?: number | null): Pin | null {
  return lat == null || lng == null ? null : { lat, lng };
}

// The ends of the haul that would have no map pin after approving.
export function missingPins(r: BookingRequest, placed: Pins): ('pickup' | 'dropoff')[] {
  const out: ('pickup' | 'dropoff')[] = [];
  if (!placed.pickup && !pinOf(r.pickup_lat, r.pickup_lng)) out.push('pickup');
  if (!placed.dropoff && !pinOf(r.dropoff_lat, r.dropoff_lng)) out.push('dropoff');
  return out;
}

// The approve body: only what staff changed, coordinates always in pairs.
export function approveChanges(scheduledAt: string | undefined, placed: Pins): ApproveChanges {
  const body: ApproveChanges = {};
  if (scheduledAt) body.scheduled_at = scheduledAt;
  if (placed.pickup) {
    body.pickup_lat = placed.pickup.lat;
    body.pickup_lng = placed.pickup.lng;
  }
  if (placed.dropoff) {
    body.dropoff_lat = placed.dropoff.lat;
    body.dropoff_lng = placed.dropoff.lng;
  }
  return body;
}
