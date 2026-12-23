import type { OrderInput, ScheduleInput } from '../api/orders';

export const WEEKDAYS = [
  { value: 1, label: 'Mon' },
  { value: 2, label: 'Tue' },
  { value: 3, label: 'Wed' },
  { value: 4, label: 'Thu' },
  { value: 5, label: 'Fri' },
  { value: 6, label: 'Sat' },
  { value: 7, label: 'Sun' },
];

export const MAX_LOADS = 200;

export function progressText(completed: number | undefined, ordered: number): string {
  return `${completed ?? 0} of ${ordered} ${ordered === 1 ? 'load' : 'loads'} delivered`;
}

export function weekdaysText(days: number[] | undefined): string {
  return WEEKDAYS.filter((d) => days?.includes(d.value))
    .map((d) => d.label)
    .join(', ');
}

export interface OrderForm {
  customerId: string;
  pickup: string;
  pickupGeo: { lat: number; lng: number } | null;
  dropoff: string;
  dropoffGeo: { lat: number; lng: number } | null;
  material: string;
  loads: string;
  scheduledAt: string;
  notes: string;
  repeat: boolean;
  weekdays: number[];
  localTime: string;
  timezone: string;
  startDate: string;
  endDate: string;
}

export function isTimeZone(name: string): boolean {
  if (!name) return false;
  try {
    new Intl.DateTimeFormat('en-US', { timeZone: name });
    return true;
  } catch {
    return false;
  }
}

// The first thing still wrong with the form, or null when it can be sent.
export function orderFormError(f: OrderForm): string | null {
  if (!f.customerId) return 'Choose a customer.';
  if (!f.pickup.trim()) return 'Give the pickup address.';
  if (!f.dropoff.trim()) return 'Give the dropoff address.';
  const loads = Number(f.loads);
  if (!Number.isInteger(loads) || loads < 1 || loads > MAX_LOADS) {
    return `Loads must be a whole number from 1 to ${MAX_LOADS}.`;
  }
  if (!f.repeat) return null;
  if (f.weekdays.length === 0) return 'Choose at least one day.';
  if (!/^\d{2}:\d{2}$/.test(f.localTime)) return 'Give the pickup time.';
  if (!isTimeZone(f.timezone.trim())) return 'Give a time zone such as America/Chicago.';
  if (!f.startDate) return 'Give the first date.';
  if (f.endDate && f.endDate < f.startDate) return 'The last date is before the first.';
  return null;
}

// Field names match the job create body. Empty optional fields are left out.
export function orderBody(f: OrderForm): OrderInput {
  const body: OrderInput = {
    customer_id: f.customerId,
    pickup: f.pickup.trim(),
    dropoff: f.dropoff.trim(),
    loads_ordered: Number(f.loads),
  };
  if (f.pickupGeo) {
    body.pickup_lat = f.pickupGeo.lat;
    body.pickup_lng = f.pickupGeo.lng;
  }
  if (f.dropoffGeo) {
    body.dropoff_lat = f.dropoffGeo.lat;
    body.dropoff_lng = f.dropoffGeo.lng;
  }
  if (f.material.trim()) body.material = f.material.trim();
  if (f.notes.trim()) body.notes = f.notes.trim();
  if (!f.repeat && f.scheduledAt) body.scheduled_at = new Date(f.scheduledAt).toISOString();
  return body;
}

export function scheduleBody(f: OrderForm): ScheduleInput {
  const { scheduled_at: _unused, ...template } = orderBody(f);
  return {
    template,
    weekdays: [...f.weekdays].sort((a, b) => a - b),
    local_time: f.localTime,
    timezone: f.timezone.trim(),
    start_date: f.startDate,
    ...(f.endDate && { end_date: f.endDate }),
  };
}
