import { cursorOf, listOf } from '../util/list';
import { dispatchApi } from './client';
import type { JobStatus } from './dispatch';

export type OrderStatus = 'open' | 'completed' | 'cancelled';

export interface OrderInput {
  customer_id: string;
  pickup: string;
  pickup_lat?: number;
  pickup_lng?: number;
  dropoff: string;
  dropoff_lat?: number;
  dropoff_lng?: number;
  material?: string;
  loads_ordered: number;
  scheduled_at?: string;
  notes?: string;
}

export interface OrderLoad {
  id: string;
  load_number?: number | null;
  status: JobStatus;
  driver_id?: string | null;
}

export interface Order extends Omit<OrderInput, 'scheduled_at'> {
  id: string;
  status: OrderStatus;
  scheduled_at?: string | null;
  loads_completed?: number;
  loads_active?: number;
  loads_pending?: number;
  loads_cancelled?: number;
  created_at: string;
  jobs?: OrderLoad[];
}

export interface ScheduleInput {
  template: Omit<OrderInput, 'scheduled_at'>;
  weekdays: number[];
  local_time: string;
  timezone: string;
  start_date: string;
  end_date?: string;
}

export interface OrderSchedule extends Partial<ScheduleInput> {
  id: string;
  active: boolean;
}

export const ordersApi = {
  list: async (params: { status?: OrderStatus; cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.status) q.set('status', params.status);
    if (params.cursor) q.set('cursor', params.cursor);
    if (params.limit) q.set('limit', String(params.limit));
    const qs = q.toString();
    const raw = await dispatchApi.get<unknown>(`/orders${qs ? `?${qs}` : ''}`);
    return { orders: listOf<Order>(raw, 'orders', 'items'), next_cursor: cursorOf(raw) };
  },
  get: (id: string) => dispatchApi.get<Order>(`/orders/${id}`),
  create: (input: OrderInput) => dispatchApi.post<Order>('/orders', input),
  cancel: (id: string, reason?: string) =>
    dispatchApi.post<Order>(`/orders/${id}/cancel`, reason ? { reason } : {}),
};

export const schedulesApi = {
  list: async () =>
    listOf<OrderSchedule>(
      await dispatchApi.get<unknown>('/order-schedules'),
      'order_schedules',
      'schedules',
      'items',
    ),
  create: (input: ScheduleInput) => dispatchApi.post<OrderSchedule>('/order-schedules', input),
  setActive: (id: string, active: boolean) =>
    dispatchApi.post<OrderSchedule>(`/order-schedules/${id}/${active ? 'resume' : 'pause'}`),
};
