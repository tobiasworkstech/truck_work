import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { Link, useSearchParams } from 'react-router-dom';
import { jobsApi, driversApi, customersApi, JOB_STATUSES, JobStatus } from '../api/dispatch';
import { invoiceResource } from '../api/invoices';
import { payoutResource } from '../api/payouts';
import { financeBadgeClass, indexByJobId } from '../util/jobFinance';

function RouteCell({ label, lat, lng, primary }: { label: string; lat: number | null | undefined; lng: number | null | undefined; primary?: boolean }) {
  const style: React.CSSProperties = primary
    ? { fontWeight: 500 }
    : { fontSize: 12, color: 'var(--muted)' };
  if (lat == null || lng == null) return <span style={style}>{label}</span>;
  return (
    <a
      href={`https://www.google.com/maps/search/?api=1&query=${lat},${lng}`}
      target="_blank"
      rel="noopener noreferrer"
      style={{ ...style, color: primary ? undefined : 'var(--muted)' }}
      title="Open in Google Maps"
      onClick={(e) => e.stopPropagation()}
    >
      {label}
    </a>
  );
}
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { LoadMore } from '../components/LoadMore';
import { StatusBadge } from '../components/StatusBadge';
import { SearchableSelect } from '../components/SearchableSelect';
import { statusText } from '../util/status';
import { statusLabel } from '../util/payment';

const REFRESH_MS = 5000;
const PAGE_SIZE = 50;

export function JobsList() {
  const [params, setParams] = useSearchParams();
  const status = (params.get('status') || '') as JobStatus | '';

  // Cursor pagination: each page carries next_cursor; useInfiniteQuery
  // appends pages on "Load more" and re-fetches every loaded page on the
  // LIVE interval so the keyset windows stay current.
  const q = useInfiniteQuery({
    queryKey: ['jobs', status],
    queryFn: ({ pageParam }) =>
      jobsApi.list({ ...(status ? { status: status as JobStatus } : {}), cursor: pageParam, limit: PAGE_SIZE }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    refetchInterval: REFRESH_MS,
  });
  const { data: drivers } = useQuery({ queryKey: ['drivers'], queryFn: () => driversApi.list() });
  const { data: customers } = useQuery({ queryKey: ['customers'], queryFn: () => customersApi.list() });
  // Invoice/payout state per job, joined client-side on job_id and
  // refreshed on the same LIVE cadence so a completed job's auto-drafted
  // invoice/payout shows up without a manual reload.
  const { data: invoices } = useQuery({
    queryKey: ['invoices', 'by-job'],
    queryFn: () => invoiceResource.list({ limit: 500 }),
    refetchInterval: REFRESH_MS,
  });
  const { data: payouts } = useQuery({
    queryKey: ['payouts', 'by-job'],
    queryFn: () => payoutResource.list({ limit: 500 }),
    refetchInterval: REFRESH_MS,
  });

  const jobs = q.data?.pages.flatMap((p) => p.jobs) ?? [];
  const driverByID = new Map((drivers || []).map((d) => [d.id, d.name] as const));
  const customerByID = new Map((customers || []).map((c) => [c.id, c.name] as const));
  const invoiceByJob = indexByJobId(invoices?.items ?? []);
  const payoutByJob = indexByJobId((payouts?.items ?? []).filter((p) => p.kind !== 'expenses'));

  return (
    <div className="card">
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 16, gap: 10, flexWrap: 'wrap' }}>
        <h2 style={{ margin: 0 }}>Jobs</h2>
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} />
          {q.data && (
            <span className="muted" style={{ fontSize: 12 }}>
              {jobs.length}{q.hasNextPage ? '+' : ''} shown
            </span>
          )}
        </div>
      </div>
      <div className="row" style={{ marginBottom: 16, gap: 10 }}>
        <label className="muted" style={{ fontSize: 12, textTransform: 'uppercase', letterSpacing: '0.06em' }}>Status</label>
        <SearchableSelect
          value={status}
          onChange={(v) => {
            const next = new URLSearchParams(params);
            if (v) next.set('status', v);
            else next.delete('status');
            setParams(next);
          }}
          options={[
            { value: '', label: 'all' },
            ...JOB_STATUSES.map((s) => ({
              value: s,
              label: statusText(s),
            })),
          ]}
        />
        <span className="grow" style={{ flex: 1 }} />
        <Link to="/jobs/new">
          <button>+ New job</button>
        </Link>
      </div>

      <ErrorBox error={q.error} />
      {q.isLoading ? (
        <div style={{ padding: 32, textAlign: 'center' }} className="muted">Loading…</div>
      ) : jobs.length === 0 ? (
        <div style={{ padding: 48, textAlign: 'center' }}>
          <div style={{ fontSize: 48, opacity: 0.4 }}>📋</div>
          <div style={{ marginTop: 12 }}>No jobs yet.</div>
          <div className="muted" style={{ fontSize: 13, marginTop: 4 }}>
            Create one to get started.
          </div>
        </div>
      ) : (
        <table>
          <thead>
            <tr>
              <th>Status</th>
              <th>Route</th>
              <th>Customer</th>
              <th>Driver</th>
              <th>Invoice</th>
              <th>Payout</th>
              <th>Scheduled</th>
              <th style={{ width: 80 }}></th>
            </tr>
          </thead>
          <tbody>
            {jobs.map((j) => (
              <tr key={j.id}>
                <td>
                  <StatusBadge status={j.status} />
                  {Boolean(j.unread_messages) && (
                    <Link to={`/jobs/${j.id}`} className="unread-link">
                      {j.unread_messages} unread
                    </Link>
                  )}
                </td>
                <td>
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
                    <RouteCell label={j.pickup} lat={j.pickup_lat} lng={j.pickup_lng} primary />
                    <RouteCell label={`↓ ${j.dropoff}`} lat={j.dropoff_lat} lng={j.dropoff_lng} />
                  </div>
                </td>
                <td>{customerByID.get(j.customer_id) || <code className="muted">{j.customer_id.slice(0, 8)}…</code>}</td>
                <td>
                  {j.driver_id
                    ? (driverByID.get(j.driver_id) || <code className="muted">{j.driver_id.slice(0, 8)}…</code>)
                    : <span className="muted">unassigned</span>}
                </td>
                <td>
                  {(() => {
                    const inv = invoiceByJob.get(j.id);
                    return inv
                      ? <Link to="/invoices" title={`$${inv.amount.toFixed(2)}`}><span className={`badge ${financeBadgeClass(inv.status)}`}>{statusLabel(inv.status)}</span></Link>
                      : <span className="muted">—</span>;
                  })()}
                </td>
                <td>
                  {(() => {
                    const p = payoutByJob.get(j.id);
                    return p
                      ? <Link to="/payouts" title={`$${p.amount.toFixed(2)}`}><span className={`badge ${financeBadgeClass(p.status)}`}>{statusLabel(p.status)}</span></Link>
                      : <span className="muted">—</span>;
                  })()}
                </td>
                <td className="muted" style={{ fontSize: 12 }}>
                  {new Date(j.scheduled_at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}
                </td>
                <td style={{ textAlign: 'right' }}>
                  <Link to={`/jobs/${j.id}`}>
                    <button className="secondary" style={{ padding: '4px 12px', fontSize: 12 }}>Open</button>
                  </Link>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <LoadMore
        shown={jobs.length}
        hasMore={Boolean(q.hasNextPage)}
        isLoading={q.isFetchingNextPage}
        onMore={() => q.fetchNextPage()}
      />
    </div>
  );
}
