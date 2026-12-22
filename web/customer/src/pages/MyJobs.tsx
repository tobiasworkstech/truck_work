import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from 'react-router-dom';
import { jobsApi } from '../api/dispatch';
import { ApiError } from '../api/client';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { StatusBadge } from '../components/StatusBadge';
import { useSession, loginRedirect } from '../auth/session';

// Poll cadence matches the customer mobile app's jobs stream (8s) so a
// dispatch update — new job, status change — shows up without a reload.
const REFRESH_MS = 8000;

export function MyJobs() {
  const nav = useNavigate();
  const { claims, loading } = useSession();

  const q = useQuery({
    queryKey: ['customer-jobs', claims?.sub],
    queryFn: () => jobsApi.list({ customer_id: claims?.sub }),
    enabled: !!claims,
    refetchInterval: REFRESH_MS,
  });

  if (loading && !claims) return <p className="muted">Checking session…</p>;

  if (!claims) {
    return (
      <div className="card">
        <h2>Welcome</h2>
        <p className="muted">Sign in to view your jobs and invoices.</p>
        <button onClick={() => loginRedirect('/')}>Sign in</button>
      </div>
    );
  }

  if (q.error instanceof ApiError && q.error.status === 401) {
    return (
      <div className="card">
        <h2>Session expired</h2>
        <p className="muted">Your token is no longer valid.</p>
        <button onClick={() => nav('/login')}>Sign in again</button>
      </div>
    );
  }

  if (q.isLoading) return <p className="muted">Loading jobs...</p>;
  if (q.error) return <ErrorBox error={q.error} />;

  // Newest-created first: the API sorts by scheduled_at, so a job booked
  // for a past date would otherwise sink below older jobs. A customer
  // wants the job they just had created to be at the top.
  const jobs = [...(q.data?.jobs ?? [])].sort(
    (a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime(),
  );

  return (
    <div className="card">
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10, flexWrap: 'wrap' }}>
        <h2 style={{ margin: 0 }}>My Jobs</h2>
        <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} />
      </div>
      {jobs.length === 0 ? (
        <div className="empty">
          <p>No jobs yet.</p>
          <p className="muted">Jobs created by dispatch will appear here.</p>
        </div>
      ) : (
        <div className="list">
          {jobs.map((job) => (
            <Link key={job.id} to={`/jobs/${job.id}`} className="list-item">
              <div className="top">
                <span className="title">{job.pickup} {'->'} {job.dropoff}</span>
                <StatusBadge status={job.status} />
              </div>
              <span className="sub">
                {new Date(job.scheduled_at).toLocaleString()} · job {job.id.slice(0, 8)}
              </span>
            </Link>
          ))}
        </div>
      )}
    </div>
  );
}
