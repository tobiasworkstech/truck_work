import { useQuery } from '@tanstack/react-query';
import { Link, useParams } from 'react-router-dom';
import { ordersApi } from '../api/orders';
import { ErrorBox } from '../components/ErrorBox';
import { StatusBadge } from '../components/StatusBadge';
import { progressText } from '../util/orders';

const REFRESH_MS = 8000;

export function OrderDetail() {
  const { id = '' } = useParams();
  const q = useQuery({
    queryKey: ['customer-order', id],
    queryFn: () => ordersApi.get(id),
    refetchInterval: (query) => (query.state.data && query.state.data.status !== 'open' ? false : REFRESH_MS),
  });

  if (q.isLoading) return <p className="muted">Loading order…</p>;
  if (!q.data) return <ErrorBox error={q.error} />;
  const o = q.data;
  const jobs = [...(o.jobs ?? [])].sort((a, b) => (a.load_number ?? 0) - (b.load_number ?? 0));

  return (
    <>
      <div className="card">
        <div className="card-head">
          <Link to="/orders" className="muted">
            Back to orders
          </Link>
          <span className={`badge ${o.status}`}>{o.status}</span>
        </div>
        <ErrorBox error={q.error} />
        <h2>Order {o.id.slice(0, 8)}</h2>
        <p>
          <strong>{progressText(o.loads_completed, o.loads_ordered)}</strong>
        </p>
        <progress value={o.loads_completed ?? 0} max={o.loads_ordered} aria-label="Loads delivered" />
        <dl className="kv">
          <dt>Pickup</dt>
          <dd>{o.pickup}</dd>
          <dt>Dropoff</dt>
          <dd>{o.dropoff}</dd>
          {o.material && (
            <>
              <dt>Material</dt>
              <dd>{o.material}</dd>
            </>
          )}
        </dl>
      </div>
      <div className="card">
        <h2>Loads</h2>
        {jobs.length === 0 ? (
          <p className="muted">No loads yet.</p>
        ) : (
          <div className="list">
            {jobs.map((j) => (
              <Link key={j.id} to={`/jobs/${j.id}`} className="list-item">
                <div className="top">
                  <span className="title">Load {j.load_number ?? j.id.slice(0, 8)}</span>
                  <StatusBadge status={j.status} />
                </div>
              </Link>
            ))}
          </div>
        )}
      </div>
    </>
  );
}
