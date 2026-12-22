import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { Link, useSearchParams } from 'react-router-dom';
import { ticketsResource, TICKET_STATUSES, TicketStatus } from '../api/tickets';
import { driversApi } from '../api/dispatch';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { LoadMore } from '../components/LoadMore';
import { StatusBadge } from '../components/StatusBadge';
import { SearchableSelect } from '../components/SearchableSelect';
import { statusText } from '../util/status';

const REFRESH_MS = 8000;
const PAGE_SIZE = 50;

export function TicketsList() {
  const [params, setParams] = useSearchParams();
  const status = (params.get('status') || '') as TicketStatus | '';

  const q = useInfiniteQuery({
    queryKey: ['tickets', status],
    queryFn: ({ pageParam }) =>
      ticketsResource.list({ ...(status ? { status: status as TicketStatus } : {}), cursor: pageParam, limit: PAGE_SIZE }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    refetchInterval: REFRESH_MS,
  });
  const { data: drivers } = useQuery({ queryKey: ['drivers'], queryFn: () => driversApi.list() });
  const driverByID = new Map((drivers || []).map((d) => [d.id, d.name] as const));
  const tickets = q.data?.pages.flatMap((p) => p.tickets) ?? [];

  return (
    <div className="card">
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 16, gap: 10, flexWrap: 'wrap' }}>
        <h2 style={{ margin: 0 }}>Tickets</h2>
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} />
          {q.data && (
            <span className="muted" style={{ fontSize: 12 }}>
              {tickets.length}{q.hasNextPage ? '+' : ''} shown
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
            ...TICKET_STATUSES.map((s) => ({
              value: s,
              label: statusText(s),
            })),
          ]}
        />
      </div>

      <ErrorBox error={q.error} />
      {q.isLoading ? (
        <p className="muted" style={{ padding: 24, textAlign: 'center' }}>Loading…</p>
      ) : tickets.length === 0 ? (
        <div style={{ padding: 48, textAlign: 'center' }}>
          <div style={{ fontSize: 48, opacity: 0.4 }}>🎫</div>
          <div style={{ marginTop: 12 }}>No tickets yet.</div>
          <div className="muted" style={{ fontSize: 13, marginTop: 4 }}>Assign a job to a driver to create one.</div>
        </div>
      ) : (
        <table>
          <thead>
            <tr>
              <th>Ticket ID</th>
              <th>Status</th>
              <th>Driver</th>
              <th style={{ textAlign: 'right' }}>Photos</th>
              <th>Job</th>
              <th>Updated</th>
              <th style={{ width: 80 }}></th>
            </tr>
          </thead>
          <tbody>
            {tickets.map((t) => (
              <tr key={t.id}>
                <td><code>{t.id.slice(0, 8)}…</code></td>
                <td><StatusBadge status={t.status} /></td>
                <td>{driverByID.get(t.driver_id) || <code className="muted">{t.driver_id.slice(0, 8)}…</code>}</td>
                <td style={{ textAlign: 'right', fontWeight: 600 }}>{t.photo_keys.length}</td>
                <td><Link to={`/jobs/${t.job_id}`}><code>{t.job_id.slice(0, 8)}…</code></Link></td>
                <td className="muted" style={{ fontSize: 12 }}>
                  {new Date(t.updated_at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}
                </td>
                <td style={{ textAlign: 'right' }}>
                  <Link to={`/tickets/${t.id}`}>
                    <button className="secondary" style={{ padding: '4px 12px', fontSize: 12 }}>Open</button>
                  </Link>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <LoadMore
        shown={tickets.length}
        hasMore={Boolean(q.hasNextPage)}
        isLoading={q.isFetchingNextPage}
        onMore={() => q.fetchNextPage()}
      />
    </div>
  );
}
