import { beforeEach, describe, expect, it, vi } from 'vitest';

const get = vi.fn((..._a: unknown[]): Promise<unknown> => Promise.resolve({}));
const post = vi.fn((..._a: unknown[]): Promise<unknown> => Promise.resolve({}));
vi.mock('./client', () => ({
  dispatchApi: { get: (...a: unknown[]) => get(...a), post: (...a: unknown[]) => post(...a) },
}));

import { jobsApi } from './dispatch';
import { incidentsApi } from './incidents';
import { ordersApi, schedulesApi } from './orders';

beforeEach(() => {
  get.mockClear();
  post.mockClear();
});

describe('stage 2 paths', () => {
  it('reassign, suggestions and waiting time', async () => {
    await jobsApi.reassign('j', 'd', 'why');
    expect(post).toHaveBeenCalledWith('/jobs/j/reassign', { driver_id: 'd', reason: 'why' });
    get.mockResolvedValueOnce({ items: [{ driver_id: 'd' }] });
    expect(await jobsApi.suggestedDrivers('j')).toEqual([{ driver_id: 'd' }]);
    expect(get).toHaveBeenCalledWith('/jobs/j/suggested-drivers');
    await jobsApi.detention('j');
    expect(get).toHaveBeenCalledWith('/jobs/j/detention');
  });

  it('orders and schedules', async () => {
    get.mockResolvedValueOnce({ orders: [{ id: 'o' }], next_cursor: 'n' });
    expect(await ordersApi.list({ status: 'open', limit: 50 })).toEqual({ orders: [{ id: 'o' }], next_cursor: 'n' });
    expect(get).toHaveBeenCalledWith('/orders?status=open&limit=50');
    await ordersApi.cancel('o');
    expect(post).toHaveBeenLastCalledWith('/orders/o/cancel', {});
    await ordersApi.cancel('o', 'rain');
    expect(post).toHaveBeenLastCalledWith('/orders/o/cancel', { reason: 'rain' });
    await schedulesApi.setActive('s', false);
    expect(post).toHaveBeenLastCalledWith('/order-schedules/s/pause');
    await schedulesApi.setActive('s', true);
    expect(post).toHaveBeenLastCalledWith('/order-schedules/s/resume');
    get.mockResolvedValueOnce([{ id: 's' }]);
    expect(await schedulesApi.list()).toEqual([{ id: 's' }]);
  });

  it('incidents', async () => {
    get.mockResolvedValueOnce({ incidents: [{ id: 'i' }] });
    expect((await incidentsApi.open({ limit: 100 })).incidents).toEqual([{ id: 'i' }]);
    expect(get).toHaveBeenCalledWith('/incidents?status=open&limit=100');
    get.mockResolvedValueOnce([{ id: 'i' }]);
    expect(await incidentsApi.forJob('j')).toEqual([{ id: 'i' }]);
    await incidentsApi.resolve('i', 'fixed');
    expect(post).toHaveBeenCalledWith('/incidents/i/resolve', { note: 'fixed' });
    expect(incidentsApi.photoPath('i')).toBe('/api/dispatch/incidents/i/photo');
  });
});
