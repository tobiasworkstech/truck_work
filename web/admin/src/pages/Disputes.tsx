import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { invoiceResource } from '../api/invoices';
import { ticketsResource } from '../api/tickets';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { TicketReview } from '../components/TicketReview';
import { formatCents, toCents } from '../util/money';
import { statusLabel } from '../util/payment';

const REFRESH_MS = 10_000;

export function Disputes() {
  const q = useInfiniteQuery({
    queryKey: ['tickets', 'disputed', 'page'],
    queryFn: ({ pageParam }) => ticketsResource.disputed(pageParam || undefined, 50),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor,
    refetchInterval: REFRESH_MS,
  });
  const invoices = useQuery({ queryKey: ['invoices'], queryFn: () => invoiceResource.list() });
  const tickets = q.data?.pages.flatMap((p) => p.tickets) ?? [];

  return (
    <div className="card">
      <div className="card-head">
        <h2>Open disputes</h2>
        <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} />
      </div>
      <ErrorBox error={q.error} />
      {q.isLoading ? (
        <p className="muted">Loading…</p>
      ) : tickets.length === 0 ? (
        !q.error && !q.hasNextPage && <div className="empty">No open disputes.</div>
      ) : (
        <div className="list">
          {tickets.map((t) => {
            const inv = invoices.data?.items.find((i) => i.job_id === t.job_id);
            return (
              <div key={t.id} className="list-item">
                <div className="sub">
                  <Link to={`/tickets/${t.id}`}>Ticket {t.id.slice(0, 8)}</Link> ·{' '}
                  <Link to={`/jobs/${t.job_id}`}>job {t.job_id.slice(0, 8)}</Link>
                  {inv && (
                    <>
                      {' '}
                      · <Link to="/invoices">invoice {formatCents(toCents(inv.amount))}</Link>,{' '}
                      {inv.on_hold ? 'held' : `${statusLabel(inv.status)}, not held`}
                    </>
                  )}
                </div>
                <TicketReview ticket={t} />
              </div>
            );
          })}
        </div>
      )}
      {q.hasNextPage && (
        <button type="button" className="secondary" disabled={q.isFetchingNextPage} onClick={() => q.fetchNextPage()}>
          {q.isFetchingNextPage ? 'Loading…' : 'Load more'}
        </button>
      )}
    </div>
  );
}
