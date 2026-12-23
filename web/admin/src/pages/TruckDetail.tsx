import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useParams } from 'react-router-dom';
import { driversApi } from '../api/dispatch';
import { Inspection, truckResource } from '../api/trucks';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { LoadMore } from '../components/LoadMore';
import { TruckDriver } from '../components/TruckDriver';
import { failedItems, hasDefects, inspectionTime, itemLabel } from '../util/inspection';
import { statusText } from '../util/status';

const REFRESH_MS = 10_000;

export function TruckDetail() {
  const { id = '' } = useParams();
  const qc = useQueryClient();
  const truck = useQuery({ queryKey: ['trucks', id], queryFn: () => truckResource.get(id), refetchInterval: REFRESH_MS });
  const inspections = useInfiniteQuery({
    queryKey: ['trucks', id, 'inspections'],
    queryFn: ({ pageParam }) => truckResource.inspections(id, pageParam || undefined),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor,
    refetchInterval: REFRESH_MS,
  });
  const { data: drivers } = useQuery({ queryKey: ['drivers'], queryFn: () => driversApi.list() });
  const back = useMutation({
    mutationFn: () => truckResource.updateStatus(id, 'available'),
    onSettled: () => qc.invalidateQueries({ queryKey: ['trucks'] }),
  });
  const driverName = (driverId: string | null | undefined) =>
    driverId ? (drivers?.find((d) => d.id === driverId)?.name ?? driverId.slice(0, 8)) : null;

  if (truck.isLoading) return <p className="muted">Loading…</p>;
  if (!truck.data) return <ErrorBox error={truck.error} />;
  const t = truck.data;
  const list = inspections.data?.pages.flatMap((p) => p.inspections) ?? [];

  return (
    <>
      <div className="card">
        <div className="card-head">
          <h2>{t.name}</h2>
          <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={truck.dataUpdatedAt} />
        </div>
        <p>
          <Link to="/trucks">← Back to trucks</Link>
        </p>
        <ErrorBox error={truck.error} />
        <dl className="facts">
          <dt>Status</dt>
          <dd>
            <span className={`badge ${truckBadge(t.status)}`}>{statusText(t.status)}</span>
          </dd>
          <dt>Type</dt>
          <dd className="capitalize">{t.type}</dd>
          <dt>Driver</dt>
          <dd>{driverName(t.driver_id) ?? 'Unassigned'}</dd>
        </dl>
        {t.status !== 'retired' && <TruckDriver key={t.id} truck={t} drivers={drivers ?? []} />}
        {t.status === 'maintenance' && (
          <>
            <ErrorBox error={back.error} />
            <button
              type="button"
              disabled={back.isPending}
              onClick={() => {
                if (window.confirm(`Return ${t.name} to available? Check that its defects are fixed first.`))
                  back.mutate();
              }}
            >
              {back.isPending ? 'Saving…' : 'Return to available'}
            </button>
          </>
        )}
      </div>

      <div className="card">
        <h2>Inspections and defects</h2>
        <p className="muted">A simple checklist filled in by drivers. It is not a legal compliance record.</p>
        <ErrorBox error={inspections.error} />
        {inspections.isLoading ? (
          <p className="muted">Loading…</p>
        ) : list.length === 0 ? (
          !inspections.error && <div className="empty">No inspections yet.</div>
        ) : (
          <div className="list">
            {list.map((i) => (
              <InspectionEntry key={i.id} inspection={i} driver={driverName(i.driver_id)} />
            ))}
          </div>
        )}
        <LoadMore
          shown={list.length}
          hasMore={Boolean(inspections.hasNextPage)}
          isLoading={inspections.isFetchingNextPage}
          onMore={() => inspections.fetchNextPage()}
        />
      </div>
    </>
  );
}

export function truckBadge(status: string): string {
  if (status === 'available') return 'completed';
  if (status === 'in_use') return 'accepted';
  if (status === 'maintenance') return 'pending';
  return 'rejected';
}

export function InspectionEntry({ inspection: i, driver }: { inspection: Inspection; driver: string | null }) {
  const failed = failedItems(i);
  const checked = i.items?.length ?? 0;
  return (
    <div className="list-item">
      <div className="top">
        <span className="title">{i.kind === 'pre' ? 'Before the trip' : 'After the trip'}</span>
        <span className={`badge ${i.unsafe ? 'payment_returned' : hasDefects(i) ? 'pending' : 'completed'}`}>
          {i.unsafe ? 'Unsafe' : hasDefects(i) ? 'Defects' : 'OK'}
        </span>
      </div>
      <div className="sub">
        {inspectionTime(i)}
        {driver ? ` · ${driver}` : ''}
        {checked > 0 ? ` · ${checked - failed.length} of ${checked} passed` : ''}
      </div>
      {failed.length > 0 && (
        <ul className="defects">
          {failed.map((item) => (
            <li key={item.code} className="wrap">
              <strong>{itemLabel(item.code)}</strong>
              {item.note ? `: ${item.note}` : ''}
            </li>
          ))}
        </ul>
      )}
      {i.note && <div className="pre wrap">{i.note}</div>}
    </div>
  );
}
