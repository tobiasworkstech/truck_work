import { useQuery } from '@tanstack/react-query';
import { Link, useParams } from 'react-router-dom';
import { jobsApi, TimelineEvent } from '../api/dispatch';
import { ArrivalLine } from '../components/ArrivalLine';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { StatusBadge } from '../components/StatusBadge';
import { TicketReview } from '../components/TicketReview';
import { personLabel } from '../util/person';
// Terminal statuses never change again — stop polling so a finished job
// doesn't keep hitting the API or imply live data with a climbing chip.
import { TERMINAL_STATUSES as TERMINAL, timelineSteps } from '../util/timeline';

const REFRESH_MS = 8000;

export function JobDetail() {
  const { id = '' } = useParams();
  const q = useQuery({
    queryKey: ['customer-job', id],
    queryFn: () => jobsApi.get(id),
    enabled: !!id,
    refetchInterval: (query) =>
      query.state.data && TERMINAL.has(query.state.data.status) ? false : REFRESH_MS,
  });

  const finished = !!q.data && TERMINAL.has(q.data.status);
  const timeline = useQuery({
    // The status in the key refetches the history as soon as the job moves.
    queryKey: ['customer-job', id, 'timeline', q.data?.status],
    queryFn: () => jobsApi.timeline(id),
    enabled: !!q.data,
    placeholderData: (previous) => previous,
    refetchInterval: finished ? false : REFRESH_MS,
  });

  if (q.isLoading) return <p className="muted">Loading job...</p>;
  // A failed refresh keeps the page, and anything half typed, on screen.
  if (q.error && !q.data) return <ErrorBox error={q.error} />;
  if (!q.data) return null;

  const job = q.data;
  const terminal = TERMINAL.has(job.status);

  return (
    <>
      <div className="card">
        <div className="row" style={{ justifyContent: 'space-between', marginBottom: 12 }}>
          <Link to="/" className="muted">Back to jobs</Link>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} paused={terminal} label={terminal ? 'Finished' : 'Live'} />
            <StatusBadge status={job.status} />
          </div>
        </div>
        <h2>Job {job.id.slice(0, 8)}</h2>
        <ArrivalLine jobId={job.id} status={job.status} />
        <dl className="kv">
          {job.order_id && (
            <>
              <dt>Order</dt>
              <dd>
                <Link to={`/orders/${job.order_id}`}>
                  {job.load_number != null ? `Load ${job.load_number} of order` : 'Order'} {job.order_id.slice(0, 8)}
                </Link>
              </dd>
            </>
          )}
          {job.material && (
            <>
              <dt>Material</dt>
              <dd>{job.material}</dd>
            </>
          )}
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

      {job.status === 'completed' && <TicketReview key={job.id} jobId={job.id} />}

      <div className="card">
        <h2>Timeline</h2>
        <ErrorBox error={timeline.error} />
        {timeline.data && <Steps events={timeline.data.events ?? []} />}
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

function Steps({ events }: { events: TimelineEvent[] }) {
  const steps = timelineSteps(events);
  if (steps.length === 0) return <p className="muted">No history yet.</p>;
  return (
    <ol className="timeline">
      {steps.map((s, i) => (
        <li key={`${s.at}-${i}`}>
          <strong>{s.title}</strong>
          <span className="muted">{new Date(s.at).toLocaleString()}</span>
          {s.detail && <span>Reason: {s.detail}</span>}
        </li>
      ))}
    </ol>
  );
}

function formatCoord(lat?: number | null, lng?: number | null) {
  if (lat == null || lng == null) return 'Not set';
  return `${lat.toFixed(5)}, ${lng.toFixed(5)}`;
}
