import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { BookingRequest, bookingsApi } from '../api/dispatch';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { loginRedirect, useSession } from '../auth/session';

const REFRESH_MS = 8000;

export function MyRequests() {
  const { claims, loading } = useSession();
  const q = useInfiniteQuery({
    queryKey: ['booking-requests', claims?.sub],
    queryFn: ({ pageParam }) => bookingsApi.list(pageParam),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    enabled: !!claims,
    refetchInterval: REFRESH_MS,
  });

  if (loading && !claims) return <p className="muted">Checking session…</p>;
  if (!claims) {
    return (
      <div className="card">
        <h2>My requests</h2>
        <p className="muted">Sign in to view your requests.</p>
        <button onClick={() => loginRedirect()}>Sign in</button>
      </div>
    );
  }

  const requests = q.data?.pages.flatMap((p) => p.booking_requests ?? []) ?? [];

  return (
    <div className="card">
      <div className="card-head">
        <h2>My requests</h2>
        <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} />
      </div>
      <p>
        <Link to="/request" className="btn">
          Request a haul
        </Link>
      </p>
      <ErrorBox error={q.error} />
      {q.isLoading ? (
        <p className="muted">Loading requests…</p>
      ) : requests.length === 0 && !q.error ? (
        <div className="empty">No requests yet.</div>
      ) : (
        <div className="list">
          {requests.map((r) => (
            <RequestItem key={r.id} request={r} />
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

function RequestItem({ request: r }: { request: BookingRequest }) {
  const qc = useQueryClient();
  const withdraw = useMutation({
    mutationFn: () => bookingsApi.withdraw(r.id),
    // Also after a 409: dispatch decided first, so show the decision.
    onSettled: () => qc.invalidateQueries({ queryKey: ['booking-requests'] }),
  });

  return (
    <div className="list-item static">
      <div className="top">
        <span className="title">
          {r.pickup} → {r.dropoff}
        </span>
        <span className={`badge ${r.status}`}>{r.status}</span>
      </div>
      <span className="sub">
        {new Date(r.requested_for).toLocaleString()}
        {r.material ? ` · ${r.material}` : ''}
      </span>
      {r.notes && <span className="sub pre">{r.notes}</span>}
      {r.status === 'declined' && r.decline_reason && (
        <span className="pre">Declined: {r.decline_reason}</span>
      )}
      {r.job_id && <Link to={`/jobs/${r.job_id}`}>View job {r.job_id.slice(0, 8)}</Link>}
      <ErrorBox error={withdraw.error} />
      {r.status === 'pending' && (
        <div>
          <button
            type="button"
            className="secondary"
            disabled={withdraw.isPending}
            onClick={() => {
              if (window.confirm('Withdraw this request?')) withdraw.mutate();
            }}
          >
            {withdraw.isPending ? 'Withdrawing…' : 'Withdraw'}
          </button>
        </div>
      )}
    </div>
  );
}
