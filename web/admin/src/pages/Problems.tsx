import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { driversApi } from '../api/dispatch';
import { incidentsApi } from '../api/incidents';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { IncidentItem } from '../components/IncidentItem';
import { LoadMore } from '../components/LoadMore';

const REFRESH_MS = 10_000;

export function Problems() {
  const q = useInfiniteQuery({
    queryKey: ['incidents', 'open-page'],
    queryFn: ({ pageParam }) => incidentsApi.open({ cursor: pageParam, limit: 50 }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor,
    refetchInterval: REFRESH_MS,
  });
  const { data: drivers } = useQuery({ queryKey: ['drivers'], queryFn: () => driversApi.list() });
  const incidents = q.data?.pages.flatMap((p) => p.incidents) ?? [];

  return (
    <div className="card">
      <div className="card-head">
        <h2>Open problems</h2>
        <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} />
      </div>
      <ErrorBox error={q.error} />
      {q.isLoading ? (
        <p className="muted">Loading…</p>
      ) : incidents.length === 0 ? (
        !q.error && <div className="empty">No open problems.</div>
      ) : (
        <div className="list">
          {incidents.map((i) => (
            <IncidentItem
              key={i.id}
              incident={i}
              showJob
              driver={i.driver_id ? (drivers?.find((d) => d.id === i.driver_id)?.name ?? i.driver_id.slice(0, 8)) : null}
            />
          ))}
        </div>
      )}
      <LoadMore
        shown={incidents.length}
        hasMore={Boolean(q.hasNextPage)}
        isLoading={q.isFetchingNextPage}
        onMore={() => q.fetchNextPage()}
      />
    </div>
  );
}
