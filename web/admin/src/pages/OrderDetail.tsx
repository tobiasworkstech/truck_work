import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { customersApi, driversApi } from '../api/dispatch';
import { ordersApi } from '../api/orders';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { StatusBadge } from '../components/StatusBadge';
import { progressText } from '../util/orders';
import { MAX_REASON_LENGTH } from '../util/reasons';

const REFRESH_MS = 8000;

export function OrderDetail() {
  const { id = '' } = useParams();
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ['orders', id],
    queryFn: () => ordersApi.get(id),
    refetchInterval: (query) => (query.state.data && query.state.data.status !== 'open' ? false : REFRESH_MS),
  });
  const { data: customers } = useQuery({ queryKey: ['customers'], queryFn: () => customersApi.list() });
  const { data: drivers } = useQuery({ queryKey: ['drivers'], queryFn: () => driversApi.list() });
  const [cancelling, setCancelling] = useState(false);
  const [reason, setReason] = useState('');
  const cancel = useMutation({
    mutationFn: () => ordersApi.cancel(id, reason.trim() || undefined),
    onSuccess: () => setCancelling(false),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['orders'] });
      qc.invalidateQueries({ queryKey: ['jobs'] });
    },
  });

  if (q.isLoading) return <p className="muted">Loading…</p>;
  if (!q.data) return <ErrorBox error={q.error} />;
  const o = q.data;
  const jobs = [...(o.jobs ?? [])].sort((a, b) => (a.load_number ?? 0) - (b.load_number ?? 0));

  return (
    <>
      <div className="card">
        <div className="card-head">
          <h2>Order {o.id.slice(0, 8)}</h2>
          <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} paused={o.status !== 'open'} label={o.status !== 'open' ? o.status : 'Live'} />
        </div>
        <p>
          <Link to="/orders">← Back to orders</Link>
        </p>
        <ErrorBox error={q.error} />
        <p className="progress-line">
          <strong>{progressText(o.loads_completed, o.loads_ordered)}</strong>
          <span className={`badge ${o.status}`}>{o.status}</span>
        </p>
        <progress value={o.loads_completed ?? 0} max={o.loads_ordered} aria-label="Loads delivered" />
        <dl className="facts">
          <dt>Customer</dt>
          <dd>{customers?.find((c) => c.id === o.customer_id)?.name ?? o.customer_id.slice(0, 8)}</dd>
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
          {o.scheduled_at && (
            <>
              <dt>Pickup time</dt>
              <dd>{new Date(o.scheduled_at).toLocaleString()}</dd>
            </>
          )}
          {o.loads_active != null && (
            <>
              <dt>Loads</dt>
              <dd>
                {o.loads_active} active · {o.loads_pending ?? 0} pending · {o.loads_cancelled ?? 0} cancelled
              </dd>
            </>
          )}
          {o.notes && (
            <>
              <dt>Notes</dt>
              <dd className="pre">{o.notes}</dd>
            </>
          )}
        </dl>

        {o.status === 'open' && (
          <>
            <ErrorBox error={cancel.error} />
            {!cancelling ? (
              <button type="button" className="secondary" onClick={() => setCancelling(true)}>
                Cancel order…
              </button>
            ) : (
              <div className="row">
                <label className="inline-field grow">
                  Reason (optional). Only loads not yet started are cancelled.
                  <input maxLength={MAX_REASON_LENGTH} value={reason} onChange={(e) => setReason(e.target.value)} autoFocus />
                </label>
                <button type="button" className="danger" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
                  {cancel.isPending ? 'Cancelling…' : 'Cancel order'}
                </button>
                <button type="button" className="secondary" onClick={() => setCancelling(false)}>
                  Keep order
                </button>
              </div>
            )}
          </>
        )}
      </div>

      <div className="card">
        <h2>Loads</h2>
        {jobs.length === 0 ? (
          <p className="muted">No loads.</p>
        ) : (
          <div className="list">
            {jobs.map((j) => (
              <Link key={j.id} to={`/jobs/${j.id}`} className="list-item">
                <div className="top">
                  <span className="title">Load {j.load_number ?? j.id.slice(0, 8)}</span>
                  <StatusBadge status={j.status} />
                </div>
                <div className="sub">
                  {j.driver_id ? (drivers?.find((d) => d.id === j.driver_id)?.name ?? j.driver_id.slice(0, 8)) : 'No driver'}
                </div>
              </Link>
            ))}
          </div>
        )}
      </div>
    </>
  );
}
