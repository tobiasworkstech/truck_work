import { useQuery } from '@tanstack/react-query';
import { Link, useParams } from 'react-router-dom';
import { jobsApi } from '../api/dispatch';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { StatusBadge } from '../components/StatusBadge';
import { personLabel } from '../util/person';

const REFRESH_MS = 8000;
// Terminal statuses never change again — stop polling so a finished job
// doesn't keep hitting the API or imply live data with a climbing chip.
const TERMINAL = new Set(['completed', 'cancelled', 'rejected']);

export function JobDetail() {
  const { id = '' } = useParams();
  const q = useQuery({
    queryKey: ['customer-job', id],
    queryFn: () => jobsApi.get(id),
    enabled: !!id,
    refetchInterval: (query) =>
      query.state.data && TERMINAL.has(query.state.data.status) ? false : REFRESH_MS,
  });

  if (q.isLoading) return <p className="muted">Loading job...</p>;
  if (q.error) return <ErrorBox error={q.error} />;
  if (!q.data) return null;

  const job = q.data;
  const terminal = TERMINAL.has(job.status);

  return (
    <>
      <div className="card">
        <div className="row" style={{ justifyContent: 'space-between', marginBottom: 12 }}>
          <Link to="/" className="muted">Back to jobs</Link>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} paused={terminal} />
            <StatusBadge status={job.status} />
          </div>
        </div>
        <h2>Job {job.id.slice(0, 8)}</h2>
        <dl className="kv">
          <dt>Pickup</dt>
          <dd>{job.pickup}</dd>
          <dt>Dropoff</dt>
          <dd>{job.dropoff}</dd>
          <dt>Scheduled</dt>
          <dd>{new Date(job.scheduled_at).toLocaleString()}</dd>
          <dt>Driver</dt>
          <dd>{job.driver_id ? personLabel(job.driver_name, 'Driver', job.driver_id) : 'Not assigned'}</dd>
          <dt>Customer</dt>
          <dd>{personLabel(job.customer_name, 'Customer', job.customer_id)}</dd>
          <dt>Created</dt>
          <dd>{new Date(job.created_at).toLocaleString()}</dd>
          <dt>Updated</dt>
          <dd>{new Date(job.updated_at).toLocaleString()}</dd>
          <dt>Job ID</dt>
          <dd><code>{job.id}</code></dd>
        </dl>
      </div>

      {(job.pickup_lat != null || job.dropoff_lat != null) && (
        <div className="card">
          <h2>Coordinates</h2>
          <dl className="kv">
            <dt>Pickup</dt>
            <dd>{formatCoord(job.pickup_lat, job.pickup_lng)}</dd>
            <dt>Dropoff</dt>
            <dd>{formatCoord(job.dropoff_lat, job.dropoff_lng)}</dd>
          </dl>
        </div>
      )}
    </>
  );
}

function formatCoord(lat?: number | null, lng?: number | null) {
  if (lat == null || lng == null) return 'Not set';
  return `${lat.toFixed(5)}, ${lng.toFixed(5)}`;
}
