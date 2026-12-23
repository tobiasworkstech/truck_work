import { describe, expect, it, vi, beforeEach } from 'vitest';

// The gateway proxies /api/<svc>/* to each upstream and strips the
// /api/<svc> prefix, so a single-resource service like invoice-svc
// (which serves GET /invoices) only gets hit when the SPA sends
// /api/invoices/invoices. These tests lock in that the resource modules
// include the resource segment — a bare /api/invoices 404s.
const get = vi.fn((..._a: unknown[]) => Promise.resolve({}));
const post = vi.fn((..._a: unknown[]) => Promise.resolve({}));
const put = vi.fn((..._a: unknown[]) => Promise.resolve({}));
vi.mock('./client', () => {
  const mk = () => ({
    get: (...a: unknown[]) => get(...a),
    post: (...a: unknown[]) => post(...a),
    put: (...a: unknown[]) => put(...a),
  });
  return { invoicesApi: mk(), trucksApi: mk(), payoutsApi: mk() };
});

import { invoiceResource } from './invoices';
import { truckResource } from './trucks';
import { payoutResource } from './payouts';

beforeEach(() => { get.mockClear(); post.mockClear(); put.mockClear(); });

describe('resource paths include the resource segment', () => {
  it('invoices', () => {
    invoiceResource.list();
    expect(get).toHaveBeenCalledWith('/invoices');
    invoiceResource.list({ customerId: 'cust-1' });
    expect(get).toHaveBeenCalledWith('/invoices?customer_id=cust-1');
    invoiceResource.list({ cursor: 'abc', limit: 50 });
    expect(get).toHaveBeenCalledWith('/invoices?cursor=abc&limit=50');
    invoiceResource.get('abc');
    expect(get).toHaveBeenCalledWith('/invoices/abc');
    invoiceResource.create({ amount: 10 });
    expect(post).toHaveBeenCalledWith('/invoices', { amount: 10 });
    invoiceResource.setAmount('abc', 25);
    expect(put).toHaveBeenCalledWith('/invoices/abc', { amount: 25 });
  });

  it('trucks', () => {
    truckResource.list();
    expect(get).toHaveBeenCalledWith('/trucks');
    truckResource.updateStatus('t1', 'busy');
    expect(post).toHaveBeenCalledWith('/trucks/t1/status', { status: 'busy' });
  });

  it('payouts', () => {
    payoutResource.list({ driverId: 'drv-1' });
    expect(get).toHaveBeenCalledWith('/payouts?driver_id=drv-1');
    payoutResource.setAmount('p1', 50);
    expect(put).toHaveBeenCalledWith('/payouts/p1', { amount: 50 });
    payoutResource.markPaid('p1', 30000);
    expect(post).toHaveBeenCalledWith('/payouts/p1/pay', { expected_amount_cents: 30000 });
  });
});
