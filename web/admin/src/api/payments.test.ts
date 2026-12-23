import { describe, expect, it, vi } from 'vitest';

const get = vi.fn((..._a: unknown[]): Promise<unknown> => Promise.resolve({ items: [] }));
const post = vi.fn((..._a: unknown[]): Promise<unknown> => Promise.resolve({}));
vi.mock('./client', () => {
  const api = { get: (...a: unknown[]) => get(...a), post: (...a: unknown[]) => post(...a) };
  return { invoicesApi: api, payoutsApi: api };
});

import { invoiceResource } from './invoices';
import { payoutResource } from './payouts';

describe('payment paths', () => {
  it('pay, reopen, attempts and the status filter', async () => {
    await payoutResource.pay('p', 30000, 'k');
    expect(post).toHaveBeenLastCalledWith('/payouts/p/pay', { expected_amount_cents: 30000 }, { 'Idempotency-Key': 'k' });
    await payoutResource.reopen('p');
    expect(post).toHaveBeenLastCalledWith('/payouts/p/reopen');
    await invoiceResource.reopen('i');
    expect(post).toHaveBeenLastCalledWith('/invoices/i/reopen');
    expect(await invoiceResource.attempts('i')).toEqual([]);
    expect(get).toHaveBeenLastCalledWith('/invoices/i/payments');
    get.mockResolvedValueOnce([{ state: 'failed' }]);
    expect(await payoutResource.attempts('p')).toEqual([{ state: 'failed' }]);
    await invoiceResource.list({ status: 'processing' });
    expect(get).toHaveBeenLastCalledWith('/invoices?status=processing');
    await payoutResource.list({ status: 'payment_returned', limit: 50 });
    expect(get).toHaveBeenLastCalledWith('/payouts?status=payment_returned&limit=50');
  });
});
