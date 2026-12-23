import { describe, expect, it, vi } from 'vitest';
import { messagesApi } from '../api/messages';
import { dispatchApi, payoutsApi, ticketsApi, trucksApi } from '../api/client';
import { truckResource } from '../api/trucks';
import { payoutResource } from '../api/payouts';
import { settlementsApi } from '../api/settlements';
import { ticketsResource } from '../api/tickets';
import { canSendMessage, isUnread, messageLength, orderMessages } from './messages';
import { formatCents, parseCents, payoutTotalCents, toCents } from './money';
import { isoDay, lastDay, rangeError } from './settlement';

describe('money', () => {
  it('formats integer cents', () => {
    expect(formatCents(0)).toBe('$0.00');
    expect(formatCents(5)).toBe('$0.05');
    expect(formatCents(145050)).toBe('$1450.50');
    expect(formatCents(-2500)).toBe('−$25.00');
    expect(formatCents(undefined)).toBe('—');
  });

  it('parses typed dollars exactly', () => {
    expect(parseCents('19.99')).toBe(1999);
    expect(parseCents('-0.5')).toBe(-50);
    expect(parseCents('12')).toBe(1200);
    for (const bad of ['', '1.234', 'abc', '1e3', '.5']) expect(parseCents(bad)).toBeNull();
  });

  it('totals a payout with or without the server total', () => {
    expect(payoutTotalCents({ amount: 0.1 })).toBe(toCents(0.1));
    expect(payoutTotalCents({ amount: 300, expenses_cents: 4210 })).toBe(34210);
    expect(payoutTotalCents({ amount: 300, expenses_cents: 4210, total_cents: 34210 })).toBe(34210);
  });
});

describe('messages', () => {
  const m = (id: string, at: string, sender: 'staff' | 'driver' = 'driver') => ({ id, sender, text: id, created_at: at });

  it('orders oldest first and drops page overlaps', () => {
    const b = m('b', '2026-12-22T10:01:00Z');
    const a = m('a', '2026-12-22T10:00:00Z');
    expect(orderMessages([[b], [b, a]]).map((x) => x.id)).toEqual(['a', 'b']);
  });

  it('counts characters and limits to 1000', () => {
    expect(messageLength('  🚚 ')).toBe(1);
    expect(canSendMessage('   ')).toBe(false);
    expect(canSendMessage('x'.repeat(1000))).toBe(true);
    expect(canSendMessage('x'.repeat(1001))).toBe(false);
  });

  it('marks only driver messages after the last read', () => {
    const at = '2026-12-22T10:00:00Z';
    expect(isUnread(m('a', at), null)).toBe(true);
    expect(isUnread(m('a', at), at)).toBe(false);
    expect(isUnread(m('a', at, 'staff'), null)).toBe(false);
  });
});

it('limits a statement to 92 days', () => {
  expect(rangeError('2026-10-01', '2026-12-31')).toBeNull();
  expect(rangeError('2026-10-01', '2027-01-01')).toContain('92');
  expect(rangeError('2026-12-02', '2026-12-01')).toContain('before');
  expect(rangeError('', '2026-12-01')).toContain('both');
});

describe('stage 3 requests', () => {
  it('uses the service paths', async () => {
    const dGet = vi.spyOn(dispatchApi, 'get').mockResolvedValue({ messages: [], next_cursor: 'c2', last_read_at: null });
    const dPost = vi.spyOn(dispatchApi, 'post').mockResolvedValue(undefined);
    const tGet = vi.spyOn(ticketsApi, 'get').mockResolvedValue({ tickets: [{ id: 'a', review_status: 'disputed' }, { id: 'b' }] });
    const pPost = vi.spyOn(payoutsApi, 'post').mockResolvedValue({});

    expect((await messagesApi.page('j1', 'c1')).next_cursor).toBe('c2');
    expect(dGet).toHaveBeenCalledWith('/jobs/j1/messages?cursor=c1');
    await messagesApi.send('j1', 'hi', 'key-1');
    expect(dPost).toHaveBeenCalledWith('/jobs/j1/messages', { text: 'hi' }, { 'Idempotency-Key': 'key-1' });
    expect((await ticketsResource.disputed()).tickets.map((t) => t.id)).toEqual(['a']);
    expect(tGet).toHaveBeenCalledWith('/tickets?review_status=disputed&limit=100');
    await payoutResource.markPaid('p1', 34210);
    expect(pPost).toHaveBeenCalledWith('/payouts/p1/pay', { expected_amount_cents: 34210 });
    expect(settlementsApi.pdfPath({ driverId: 'd1', from: '2026-12-01', to: '2026-12-22' })).toBe(
      '/api/payouts/settlements/pdf?driver_id=d1&from=2026-12-01&to=2026-12-22',
    );
    await ticketsResource.findForJob('j1');
    expect(tGet).toHaveBeenLastCalledWith('/tickets?job_id=j1');
    const put = vi.spyOn(trucksApi, 'put').mockResolvedValue({});
    await truckResource.setDriver('t1', null);
    expect(put).toHaveBeenCalledWith('/trucks/t1/driver', { driver_id: null });
    vi.restoreAllMocks();
  });
});

describe('the default end of a statement', () => {
  it('covers today both here and on a UTC server', () => {
    for (const hour of [0, 12, 23]) {
      const now = new Date(2026, 11, 22, hour, 30);
      const end = lastDay(now);
      expect(end >= isoDay(now)).toBe(true);
      expect(end >= now.toISOString().slice(0, 10)).toBe(true);
      expect([isoDay(now), now.toISOString().slice(0, 10)]).toContain(end);
    }
  });
});
