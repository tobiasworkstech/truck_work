import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { BookingRequest, BookingStatus, bookingsApi, customersApi } from '../api/dispatch';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { LoadMore } from '../components/LoadMore';
import { LocationPicker } from '../components/Map/LocationPicker';
import { changedTime, toLocalInput } from '../util/localTime';
import { approveChanges, missingPins, Pins, pinOf } from '../util/pins';
import { declineReasonError, MAX_REASON_LENGTH } from '../util/reasons';

const REFRESH_MS = 10000;
const PAGE_SIZE = 50;
const FILTERS: (BookingStatus | 'all')[] = ['pending', 'approved', 'declined', 'withdrawn', 'all'];

export function Bookings() {
  const [params, setParams] = useSearchParams();
  const filter = (params.get('status') || 'pending') as BookingStatus | 'all';

  const q = useInfiniteQuery({
    queryKey: ['bookings', 'page', filter],
    queryFn: ({ pageParam }) =>
      bookingsApi.list({
        status: filter === 'all' ? undefined : filter,
        cursor: pageParam,
        limit: PAGE_SIZE,
      }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    refetchInterval: REFRESH_MS,
  });
  const { data: customers } = useQuery({ queryKey: ['customers'], queryFn: () => customersApi.list() });
  const names = new Map((customers || []).map((c) => [c.id, c.name] as const));
  const requests = q.data?.pages.flatMap((p) => p.booking_requests ?? []) ?? [];

  return (
    <div className="card">
      <div className="card-head">
        <h2>Booking requests</h2>
        <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} />
      </div>
      <div className="row" style={{ marginBottom: 16 }}>
        {FILTERS.map((f) => (
          <button
            key={f}
            type="button"
            className={f === filter ? '' : 'secondary'}
            aria-pressed={f === filter}
            onClick={() => setParams(f === 'pending' ? {} : { status: f })}
          >
            {f}
          </button>
        ))}
      </div>
      <ErrorBox error={q.error} />
      {q.isLoading ? (
        <p className="muted">Loading…</p>
      ) : requests.length === 0 ? (
        <div className="empty">No {filter === 'all' ? '' : filter} requests.</div>
      ) : (
        <div className="list">
          {requests.map((r) => (
            <RequestItem key={r.id} request={r} customer={names.get(r.customer_id) || r.customer_id.slice(0, 8)} />
          ))}
        </div>
      )}
      <LoadMore
        shown={requests.length}
        hasMore={Boolean(q.hasNextPage)}
        isLoading={q.isFetchingNextPage}
        onMore={() => q.fetchNextPage()}
      />
    </div>
  );
}

function RequestItem({ request: r, customer }: { request: BookingRequest; customer: string }) {
  const qc = useQueryClient();
  const [mode, setMode] = useState<'approve' | 'decline' | null>(null);
  const [time, setTime] = useState('');
  const [reason, setReason] = useState('');
  const reasonError = declineReasonError(reason);
  const [pins, setPins] = useState<Pins>({});
  const [pickerFor, setPickerFor] = useState<'pickup' | 'dropoff' | null>(null);
  const missing = missingPins(r, pins);
  const current =
    pickerFor === 'pickup'
      ? (pins.pickup ?? pinOf(r.pickup_lat, r.pickup_lng))
      : (pins.dropoff ?? pinOf(r.dropoff_lat, r.dropoff_lng));

  // Refresh after failures too: a 409 means someone else already decided.
  const settled = () => {
    qc.invalidateQueries({ queryKey: ['bookings'] });
    qc.invalidateQueries({ queryKey: ['jobs'] });
  };
  const approve = useMutation({
    mutationFn: () =>
      bookingsApi.approve(r.id, approveChanges(changedTime(time, r.requested_for), pins)),
    onSettled: settled,
  });
  const decline = useMutation({
    mutationFn: () => bookingsApi.decline(r.id, reason.trim()),
    onSettled: settled,
  });
  const busy = approve.isPending || decline.isPending;

  return (
    <div className="list-item">
      <div className="top">
        <span className="title">{customer}</span>
        <span className={`badge ${r.status}`}>{r.status}</span>
      </div>
      <div>
        {r.pickup} → {r.dropoff}
      </div>
      <div className="sub">
        Wanted {new Date(r.requested_for).toLocaleString()}
        {r.material ? ` · ${r.material}` : ''}
      </div>
      {r.notes && <div className="sub pre">{r.notes}</div>}
      {r.decline_reason && <div className="sub pre">Declined: {r.decline_reason}</div>}
      {r.job_id && (
        <div>
          <Link to={`/jobs/${r.job_id}`}>Open job {r.job_id.slice(0, 8)} →</Link>
        </div>
      )}

      {r.status === 'pending' && (
        <>
          <ErrorBox error={approve.error || decline.error} />
          {mode === null && (
            <div className="row">
              <button
                type="button"
                onClick={() => {
                  setTime(toLocalInput(r.requested_for));
                  setMode('approve');
                }}
              >
                Approve…
              </button>
              <button type="button" className="secondary" onClick={() => setMode('decline')}>
                Decline…
              </button>
            </div>
          )}
          {mode === 'approve' && (
            <div className="row">
              {(['pickup', 'dropoff'] as const).map((end) => (
                <button key={end} type="button" className="secondary" onClick={() => setPickerFor(end)}>
                  {missing.includes(end) ? `Place ${end} pin` : `Move ${end} pin`}
                </button>
              ))}
              <label className="inline-field">
                Pickup time
                <input type="datetime-local" value={time} onChange={(e) => setTime(e.target.value)} />
              </label>
              <button type="button" disabled={busy} onClick={() => approve.mutate()}>
                {approve.isPending ? 'Approving…' : 'Approve and create job'}
              </button>
              <button type="button" className="secondary" onClick={() => setMode(null)}>
                Back
              </button>
            </div>
          )}
          {mode === 'approve' && missing.length > 0 && (
            <p className="banner" role="alert">
              No map pin for the {missing.join(' or ')}. Without one the job has no point on the
              map, no route estimate and no geofence.
            </p>
          )}
          <LocationPicker
            open={pickerFor !== null}
            title={pickerFor === 'pickup' ? 'Pickup location' : 'Dropoff location'}
            initial={
              current && { ...current, address: pickerFor === 'pickup' ? r.pickup : r.dropoff }
            }
            onCancel={() => setPickerFor(null)}
            onConfirm={(loc) => {
              if (pickerFor) setPins((p) => ({ ...p, [pickerFor]: { lat: loc.lat, lng: loc.lng } }));
              setPickerFor(null);
            }}
          />
          {mode === 'decline' && (
            <div className="row">
              <label className="inline-field grow">
                Reason (the customer sees this)
                <textarea
                  rows={2}
                  maxLength={MAX_REASON_LENGTH}
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                />
              </label>
              <button
                type="button"
                className="danger"
                disabled={busy || reasonError !== null}
                title={reasonError ?? undefined}
                onClick={() => decline.mutate()}
              >
                {decline.isPending ? 'Declining…' : 'Decline request'}
              </button>
              <button type="button" className="secondary" onClick={() => setMode(null)}>
                Back
              </button>
            </div>
          )}
        </>
      )}
    </div>
  );
}
