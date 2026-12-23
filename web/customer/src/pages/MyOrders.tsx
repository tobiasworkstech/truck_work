import { useInfiniteQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { ordersApi } from '../api/orders';
import { loginRedirect, useSession } from '../auth/session';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { progressText } from '../util/orders';

const REFRESH_MS = 15_000;

export function MyOrders() {
  const { claims, loading } = useSession();
  const q = useInfiniteQuery({
    queryKey: ['customer-orders', claims?.sub],
    queryFn: ({ pageParam }) => ordersApi.list(pageParam),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor,
    enabled: !!claims,
    refetchInterval: REFRESH_MS,
  });

  if (loading && !claims) return <p className="muted">Checking session…</p>;
  if (!claims) {
    return (
      <div className="card">
        <h2>My orders</h2>
        <p className="muted">Sign in to view your orders.</p>
        <button onClick={() => loginRedirect()}>Sign in</button>
      </div>
    );
  }

  const orders = q.data?.pages.flatMap((p) => p.orders) ?? [];
  return (
    <div className="card">
      <div className="card-head">
        <h2>My orders</h2>
        <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} />
      </div>
      <ErrorBox error={q.error} />
      {q.isLoading ? (
        <p className="muted">Loading orders…</p>
      ) : orders.length === 0 ? (
        !q.error && <div className="empty">No orders yet.</div>
      ) : (
        <div className="list">
          {orders.map((o) => (
            <Link key={o.id} to={`/orders/${o.id}`} className="list-item">
              <div className="top">
                <span className="title">
                  {o.pickup} → {o.dropoff}
                </span>
                <span className={`badge ${o.status}`}>{o.status}</span>
              </div>
              <span className="sub">
                {progressText(o.loads_completed, o.loads_ordered)}
                {o.material ? ` · ${o.material}` : ''}
              </span>
            </Link>
          ))}
        </div>
      )}
      {q.hasNextPage && (
        <p>
          <button className="secondary" disabled={q.isFetchingNextPage} onClick={() => q.fetchNextPage()}>
            {q.isFetchingNextPage ? 'Loading…' : 'Load more'}
          </button>
        </p>
      )}
    </div>
  );
}
