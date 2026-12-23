import { describe, expect, it } from 'vitest';
import type { Driver } from '../api/dispatch';
import { centsText, minutesText } from './detention';
import { choiceLabel, choiceWarning, driverChoices, milesText } from './drivers';
import { countBadge, incidentKindLabel } from './incidents';
import { cursorOf, listOf } from './list';
import { OrderForm, orderBody, orderFormError, progressText, scheduleBody, weekdaysText } from './orders';
import { canReassign, reassignReasonError } from './reassign';

const driver = (id: string, extra: Partial<Driver> = {}): Driver => ({
  id,
  name: `Driver ${id}`,
  status: 'available',
  created_at: '',
  updated_at: '',
  ...extra,
});

describe('listOf', () => {
  it('takes a bare array or a known envelope', () => {
    expect(listOf([1], 'items')).toEqual([1]);
    expect(listOf({ orders: [2] }, 'orders', 'items')).toEqual([2]);
    expect(listOf({ items: null }, 'items')).toEqual([]);
    expect(listOf(null, 'items')).toEqual([]);
    expect(cursorOf({ next_cursor: 'a' })).toBe('a');
    expect(cursorOf({ next_cursor: '' })).toBeUndefined();
    expect(cursorOf(null)).toBeUndefined();
  });
});

describe('waiting charge', () => {
  it('formats money and time', () => {
    expect(centsText(4550)).toBe('$45.50');
    expect(minutesText(45)).toBe('45 min');
    expect(minutesText(120)).toBe('2 h');
    expect(minutesText(95)).toBe('1 h 35 min');
  });
});

describe('driver choices', () => {
  const drivers = [driver('a', { active_jobs: 1 }), driver('b', { on_duty: false }), driver('c')];

  it('keeps the suggested order and appends the rest', () => {
    const out = driverChoices(drivers, [
      { driver_id: 'c', name: 'Cy', on_duty: true, active_jobs: 0, distance_meters: 3218.688 },
      { driver_id: 'a', name: 'Al' },
    ]);
    expect(out.map((c) => c.id)).toEqual(['c', 'a', 'b']);
    expect(choiceLabel(out[0])).toBe('Cy · 2.0 mi');
    expect(choiceLabel(out[1])).toBe('Al · busy');
    expect(choiceLabel(out[2])).toBe('Driver b · off duty');
  });

  it('works without suggestions and leaves out the current driver', () => {
    expect(driverChoices(drivers, undefined, 'a').map((c) => c.id)).toEqual(['b', 'c']);
  });

  it('warns about off duty and busy', () => {
    expect(choiceWarning({ id: 'x', name: 'Al', on_duty: false, active_jobs: 2 })).toBe(
      'Al is off duty and already has a job in progress. You can still send the offer.',
    );
    expect(choiceWarning({ id: 'x', name: 'Al' })).toBeNull();
    expect(choiceWarning(undefined)).toBeNull();
    expect(milesText(160934.4)).toBe('100 mi');
  });
});

describe('reassign', () => {
  it('is offered only for accepted and under way jobs', () => {
    for (const s of ['accepted', 'en_route', 'on_site', 'en_route_dropoff']) expect(canReassign(s)).toBe(true);
    for (const s of ['pending', 'offered', 'rejected', 'completed', 'cancelled']) expect(canReassign(s)).toBe(false);
  });

  it('requires a reason', () => {
    expect(reassignReasonError('  ')).not.toBeNull();
    expect(reassignReasonError('x'.repeat(501))).not.toBeNull();
    expect(reassignReasonError('truck broke down')).toBeNull();
  });
});

describe('problems', () => {
  it('labels kinds and the menu count', () => {
    expect(incidentKindLabel('load_refused')).toBe('Load refused');
    expect(incidentKindLabel('new_kind')).toBe('new kind');
    expect(countBadge(0, false)).toBeNull();
    expect(countBadge(3, false)).toBe('3');
    expect(countBadge(100, true)).toBe('100+');
  });
});

describe('orders', () => {
  const form: OrderForm = {
    customerId: 'cust',
    pickup: ' Quarry ',
    pickupGeo: { lat: 41, lng: -87 },
    dropoff: 'Site',
    dropoffGeo: null,
    material: '',
    loads: '10',
    scheduledAt: '2026-12-23T08:00',
    notes: ' gate 2 ',
    repeat: false,
    weekdays: [5, 1],
    localTime: '07:30',
    timezone: 'America/Chicago',
    startDate: '2027-01-04',
    endDate: '',
  };

  it('builds the create body with the job field names', () => {
    expect(orderBody(form)).toEqual({
      customer_id: 'cust',
      pickup: 'Quarry',
      pickup_lat: 41,
      pickup_lng: -87,
      dropoff: 'Site',
      loads_ordered: 10,
      notes: 'gate 2',
      scheduled_at: new Date('2026-12-23T08:00').toISOString(),
    });
  });

  it('builds a schedule whose template has no time', () => {
    const body = scheduleBody({ ...form, repeat: true });
    expect(body.template).not.toHaveProperty('scheduled_at');
    expect(body).toMatchObject({ weekdays: [1, 5], local_time: '07:30', timezone: 'America/Chicago', start_date: '2027-01-04' });
    expect(body).not.toHaveProperty('end_date');
    expect(scheduleBody({ ...form, repeat: true, endDate: '2027-02-01' }).end_date).toBe('2027-02-01');
  });

  it.each<[string, Partial<OrderForm>]>([
    ['no customer', { customerId: '' }],
    ['no pickup', { pickup: ' ' }],
    ['no dropoff', { dropoff: '' }],
    ['no loads', { loads: '0' }],
    ['too many loads', { loads: '201' }],
    ['part of a load', { loads: '1.5' }],
    ['no days', { repeat: true, weekdays: [] }],
    ['no time', { repeat: true, localTime: '' }],
    ['bad zone', { repeat: true, timezone: 'Nowhere/Here' }],
    ['no start', { repeat: true, startDate: '' }],
    ['end before start', { repeat: true, endDate: '2027-01-01' }],
  ])('rejects %s', (_name, change) => {
    expect(orderFormError({ ...form, ...change })).not.toBeNull();
  });

  it('accepts a complete form, once or repeating', () => {
    expect(orderFormError(form)).toBeNull();
    expect(orderFormError({ ...form, repeat: true })).toBeNull();
  });

  it('describes progress and days', () => {
    expect(progressText(3, 10)).toBe('3 of 10 loads delivered');
    expect(progressText(undefined, 1)).toBe('0 of 1 load delivered');
    expect(weekdaysText([7, 1, 3])).toBe('Mon, Wed, Sun');
  });
});
