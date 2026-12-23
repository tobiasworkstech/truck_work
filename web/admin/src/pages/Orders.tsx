import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useSearchParams } from 'react-router-dom';
import { customersApi } from '../api/dispatch';
import { OrderSchedule, OrderStatus, ordersApi, schedulesApi } from '../api/orders';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { LoadMore } from '../components/LoadMore';
import { progressText, weekdaysText } from '../util/orders';

const REFRESH_MS = 10_000;
const FILTERS: (OrderStatus | 'all')[] = ['open', 'completed', 'cancelled', 'all'];

export function Orders() {
  const [params, setParams] = useSearchParams();
  const filter = (params.get('status') || 'open') as OrderStatus | 'all';
  const q = useInfiniteQuery({
    queryKey: ['orders', 'page', filter],
    queryFn: ({ pageParam }) =>
      ordersApi.list({ status: filter === 'all' ? undefined : filter, cursor: pageParam, limit: 50 }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor,
    refetchInterval: REFRESH_MS,
  });
  const { data: customers } = useQuery({ queryKey: ['customers'], queryFn: () => customersApi.list() });
  const customerName = (id: string) => customers?.find((c) => c.id === id)?.name || id.slice(0, 8);
  const orders = q.data?.pages.flatMap((p) => p.orders) ?? [];

  return (
    <>
      <div className="card">
        <div className="card-head">
          <h2>Orders</h2>
          <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} />
        </div>
        <div className="row" style={{ marginBottom: 16 }}>
          {FILTERS.map((f) => (
            <button
              key={f}
              type="button"
              className={f === filter ? '' : 'secondary'}
              aria-pressed={f === filter}
              onClick={() => setParams(f === 'open' ? {} : { status: f })}
            >
              {f}
            </button>
          ))}
          <Link to="/orders/new">New order</Link>
        </div>
        <ErrorBox error={q.error} />
        {q.isLoading ? (
          <p className="muted">Loading…</p>
        ) : orders.length === 0 ? (
          !q.error && <div className="empty">No {filter === 'all' ? '' : filter} orders.</div>
        ) : (
          <div className="list">
            {orders.map((o) => (
              <Link key={o.id} to={`/orders/${o.id}`} className="list-item">
                <div className="top">
                  <span className="title">{customerName(o.customer_id)}</span>
                  <span className={`badge ${o.status}`}>{o.status}</span>
                </div>
                <div className="wrap">
                  {o.pickup} → {o.dropoff}
                </div>
                <div className="sub">
                  {progressText(o.loads_completed, o.loads_ordered)}
                  {o.material ? ` · ${o.material}` : ''}
                </div>
              </Link>
            ))}
          </div>
        )}
        <LoadMore
          shown={orders.length}
          hasMore={Boolean(q.hasNextPage)}
          isLoading={q.isFetchingNextPage}
          onMore={() => q.fetchNextPage()}
        />
      </div>
      <Schedules customerName={customerName} />
    </>
  );
}

function Schedules({ customerName }: { customerName: (id: string) => string }) {
  const q = useQuery({ queryKey: ['order-schedules'], queryFn: schedulesApi.list, refetchInterval: 30_000 });
  return (
    <div className="card">
      <h2>Repeat schedules</h2>
      <ErrorBox error={q.error} />
      {q.isLoading ? (
        <p className="muted">Loading…</p>
      ) : q.data?.length ? (
        <div className="list">
          {q.data.map((s) => (
            <ScheduleItem key={s.id} schedule={s} customerName={customerName} />
          ))}
        </div>
      ) : (
        !q.error && <p className="muted">No repeating orders.</p>
      )}
    </div>
  );
}

export function ScheduleItem({
  schedule: s,
  customerName,
}: {
  schedule: OrderSchedule;
  customerName: (id: string) => string;
}) {
  const qc = useQueryClient();
  const toggle = useMutation({
    mutationFn: () => schedulesApi.setActive(s.id, !s.active),
    onSettled: () => qc.invalidateQueries({ queryKey: ['order-schedules'] }),
  });
  const t = s.template;
  const name = t ? customerName(t.customer_id) : s.id.slice(0, 8);
  return (
    <div className="list-item">
      <div className="top">
        <span className="title">{name}</span>
        <span className={`badge ${s.active ? 'completed' : ''}`}>{s.active ? 'active' : 'paused'}</span>
      </div>
      {t && (
        <div className="wrap">
          {t.loads_ordered} × {t.pickup} → {t.dropoff}
        </div>
      )}
      <div className="sub">
        {weekdaysText(s.weekdays)} at {s.local_time} ({s.timezone}), from {s.start_date?.slice(0, 10)}
        {s.end_date ? ` to ${s.end_date.slice(0, 10)}` : ''}
      </div>
      <ErrorBox error={toggle.error} />
      <div className="row">
        <button
          type="button"
          className="secondary small"
          aria-label={`${s.active ? 'Pause' : 'Resume'} schedule for ${name}`}
          disabled={toggle.isPending}
          onClick={() => toggle.mutate()}
        >
          {s.active ? 'Pause' : 'Resume'}
        </button>
      </div>
    </div>
  );
}
