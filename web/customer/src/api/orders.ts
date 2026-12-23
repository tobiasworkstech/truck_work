import { listOf } from '../util/list';
import { dispatchApi } from './client';
import type { JobStatus } from './dispatch';

export interface OrderLoad {
  id: string;
  load_number?: number | null;
  status: JobStatus;
}

export interface Order {
  id: string;
  pickup: string;
  dropoff: string;
  material?: string | null;
  status: 'open' | 'completed' | 'cancelled';
  loads_ordered: number;
  loads_completed?: number;
  created_at: string;
  jobs?: OrderLoad[];
}

export const ordersApi = {
  list: async (cursor?: string) => {
    const q = new URLSearchParams({ limit: '50' });
    if (cursor) q.set('cursor', cursor);
    const raw = await dispatchApi.get<unknown>(`/orders?${q.toString()}`);
    return {
      orders: listOf<Order>(raw, 'orders', 'items'),
      next_cursor: (raw as { next_cursor?: string } | null)?.next_cursor || undefined,
    };
  },
  get: (id: string) => dispatchApi.get<Order>(`/orders/${id}`),
};
