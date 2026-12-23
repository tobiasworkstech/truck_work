// Validation for the "request a haul" form. Limits match dispatch-svc.
import type { NewBookingRequest } from '../api/dispatch';
import { parseMapsUrl } from './parseMapsUrl';

export const LIMITS = { address: 500, material: 100, notes: 1000 };

export interface BookingForm {
  pickup: string;
  pickupLink: string;
  dropoff: string;
  dropoffLink: string;
  material: string;
  when: string; // datetime-local value
  notes: string;
}

export const EMPTY_FORM: BookingForm = {
  pickup: '',
  pickupLink: '',
  dropoff: '',
  dropoffLink: '',
  material: '',
  when: '',
  notes: '',
};

export type BookingErrors = Partial<Record<keyof BookingForm, string>>;

const LINK_HELP =
  'No coordinates found. Paste a full map link or "latitude, longitude" (short links do not work).';

export function validateBooking(form: BookingForm, now: number): BookingErrors {
  const errors: BookingErrors = {};
  for (const key of ['pickup', 'dropoff'] as const) {
    const v = form[key].trim();
    if (!v) errors[key] = 'Enter an address.';
    else if (v.length > LIMITS.address) errors[key] = `Use at most ${LIMITS.address} characters.`;
  }
  for (const key of ['pickupLink', 'dropoffLink'] as const) {
    if (form[key].trim() && !parseMapsUrl(form[key])) errors[key] = LINK_HELP;
  }
  if (!form.material.trim()) errors.material = 'Say what needs hauling.';
  else if (form.material.trim().length > LIMITS.material) {
    errors.material = `Use at most ${LIMITS.material} characters.`;
  }
  const when = Date.parse(form.when);
  if (!Number.isFinite(when)) errors.when = 'Pick a date and time.';
  else if (when <= now) errors.when = 'Pick a time in the future.';
  if (form.notes.trim().length > LIMITS.notes) errors.notes = `Use at most ${LIMITS.notes} characters.`;
  return errors;
}

// Call only for a form without errors.
export function toRequest(form: BookingForm, customerId?: string): NewBookingRequest {
  const from = parseMapsUrl(form.pickupLink);
  const to = parseMapsUrl(form.dropoffLink);
  return {
    customer_id: customerId,
    pickup: form.pickup.trim(),
    ...(from && { pickup_lat: from.lat, pickup_lng: from.lng }),
    dropoff: form.dropoff.trim(),
    ...(to && { dropoff_lat: to.lat, dropoff_lng: to.lng }),
    material: form.material.trim(),
    notes: form.notes.trim() || undefined,
    requested_for: new Date(form.when).toISOString(),
  };
}
