import { describe, expect, it } from 'vitest';
import { agoText, arrivalText, isEnRoute } from './eta';
import { listOf } from './list';
import { progressText } from './orders';

const now = Date.parse('2026-12-22T14:00:00Z');
const time = () => '14:20';

describe('arrival text', () => {
  it('is only asked for while the truck is on the road', () => {
    expect(isEnRoute('en_route')).toBe(true);
    expect(isEnRoute('en_route_dropoff')).toBe(true);
    for (const s of ['accepted', 'on_site', 'completed', 'cancelled', undefined]) expect(isEnRoute(s)).toBe(false);
  });

  it('gives an arrival time for a fresh position', () => {
    expect(arrivalText({ job_id: 'j', eta_at: '2026-12-22T14:20:00Z', target: 'dropoff' }, now, time)).toEqual({
      stale: false,
      text: 'Arriving at dropoff about 14:20',
    });
    expect(arrivalText({ job_id: 'j', eta_at: '2026-12-22T14:20:00Z' }, now, time)?.text).toBe('Arriving about 14:20');
  });

  it('gives only the age of an old position', () => {
    expect(
      arrivalText({ job_id: 'j', stale: true, eta_at: '2026-12-22T14:20:00Z', position_at: '2026-12-22T13:53:00Z' }, now),
    ).toEqual({ stale: true, text: 'Last position 7 min ago' });
    expect(arrivalText({ job_id: 'j', stale: true }, now)?.text).toBe('No recent position');
  });

  it('says nothing without a time', () => {
    expect(arrivalText({ job_id: 'j' }, now)).toBeNull();
    expect(arrivalText({ job_id: 'j', eta_at: 'soon' }, now)).toBeNull();
  });

  it('counts hours', () => {
    expect(agoText('2026-12-22T12:55:00Z', now)).toBe('1 h 5 min ago');
    expect(agoText('2026-12-22T14:00:30Z', now)).toBe('less than a minute ago');
  });
});

describe('orders', () => {
  it('describes progress', () => {
    expect(progressText(3, 10)).toBe('3 of 10 loads delivered');
    expect(progressText(undefined, 1)).toBe('0 of 1 load delivered');
    expect(listOf({ orders: [1] }, 'orders')).toEqual([1]);
    expect(listOf({}, 'orders')).toEqual([]);
  });
});
