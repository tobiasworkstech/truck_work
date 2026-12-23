import { useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { DragEvent, useState } from 'react';
import { Link } from 'react-router-dom';
import { customersApi, Driver, driversApi, Job, jobsApi } from '../api/dispatch';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { OfferCountdown } from '../components/OfferCountdown';
import { StatusBadge } from '../components/StatusBadge';
import { useNow } from '../hooks/useNow';
import { availability, busyDriverIds } from '../util/driverState';
import { choiceLabel, driverChoices } from '../util/drivers';
import { BoardColumn, canOffer, groupBoard, OPEN_STATUSES, warningText } from '../util/jobBoard';

const REFRESH_MS = 5000;
const LIMIT = 200;
const DRAG_TYPE = 'application/x-truckwork-job';
const COLUMNS: { key: BoardColumn; title: string; hint: string }[] = [
  { key: 'unassigned', title: 'Unassigned', hint: 'Waiting for an offer' },
  { key: 'offered', title: 'Offered', hint: 'Waiting for the driver' },
  { key: 'active', title: 'Active', hint: 'Accepted and under way' },
  { key: 'late', title: 'Late', hint: 'Past pickup time, not at pickup' },
];

export function DispatchBoard() {
  const qc = useQueryClient();
  const now = useNow(5000);
  // One query per open status, so finished jobs never crowd open ones out of
  // the page limit.
  const queries = useQueries({
    queries: OPEN_STATUSES.map((status) => ({
      queryKey: ['jobs', 'board', status],
      queryFn: () => jobsApi.list({ status, limit: LIMIT }),
      refetchInterval: REFRESH_MS,
    })),
  });
  const drivers = useQuery({
    queryKey: ['drivers'],
    queryFn: () => driversApi.list(),
    refetchInterval: REFRESH_MS,
  });
  const customers = useQuery({ queryKey: ['customers'], queryFn: () => customersApi.list() });

  // A job changing status between two polls can be in both answers.
  const byId = new Map<string, Job>();
  for (const q of queries) {
    for (const job of q.data?.jobs ?? []) {
      const seen = byId.get(job.id);
      if (!seen || job.updated_at >= seen.updated_at) byId.set(job.id, job);
    }
  }
  const jobs = [...byId.values()];
  const columns = groupBoard(jobs, now);
  const busy = busyDriverIds(jobs);
  const driverList = drivers.data ?? [];
  const driverName = (id: string) => driverList.find((d) => d.id === id)?.name || id.slice(0, 8);
  const customerName = (id: string) => customers.data?.find((c) => c.id === id)?.name || id.slice(0, 8);

  const [over, setOver] = useState<string | null>(null);
  const [notice, setNotice] = useState<{ text: string; warn: boolean } | null>(null);
  const offer = useMutation({
    mutationFn: ({ jobId, driverId }: { jobId: string; driverId: string }) => jobsApi.assign(jobId, driverId),
    onMutate: () => setNotice(null),
    onSuccess: (result, { driverId }) => {
      const warning = warningText(result.warnings, driverName(driverId));
      setNotice(
        warning
          ? { text: warning, warn: true }
          : { text: `Offer sent to ${driverName(driverId)}.`, warn: false },
      );
    },
    onSettled: () => qc.invalidateQueries({ queryKey: ['jobs'] }),
  });

  const drop = (e: DragEvent, driverId: string) => {
    e.preventDefault();
    setOver(null);
    const jobId = e.dataTransfer.getData(DRAG_TYPE);
    const job = byId.get(jobId);
    if (job && canOffer(job.status) && !offer.isPending) offer.mutate({ jobId, driverId });
  };

  const error = queries.find((q) => q.error)?.error || drivers.error;
  const loading = queries.some((q) => q.isLoading);
  const updatedAt = Math.min(...queries.map((q) => q.dataUpdatedAt || 0)) || undefined;

  return (
    <div className="card">
      <div className="card-head">
        <h2>Dispatch board</h2>
        <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={updatedAt} />
      </div>
      <p className="muted" style={{ marginTop: 0 }}>
        Drag an unassigned job onto a driver, or pick a driver on the job card and press Offer.
      </p>
      <ErrorBox error={error} />
      <ErrorBox error={offer.error} />
      <div role="status">
        {notice && <div className={notice.warn ? 'banner' : 'banner ok'}>{notice.text}</div>}
      </div>
      {queries.some((q) => q.data?.next_cursor) && (
        <div className="banner">Some statuses have more than {LIMIT} jobs; only the latest are shown.</div>
      )}

      <div className="board">
        <section className="board-drivers" aria-label="Drivers">
          <h3>Drivers</h3>
          {driverList.map((d) => {
            const state = availability(d, busy);
            return (
              <div
                key={d.id}
                className={`driver-drop${over === d.id ? ' over' : ''}`}
                onDragOver={(e) => {
                  if (!e.dataTransfer.types.includes(DRAG_TYPE)) return;
                  e.preventDefault();
                  setOver(d.id);
                }}
                onDragLeave={() => setOver(null)}
                onDrop={(e) => drop(e, d.id)}
              >
                <strong>{d.name}</strong>
                <span className={`badge ${state === 'available' ? 'completed' : state === 'busy' ? 'en_route' : ''}`}>
                  {state}
                </span>
              </div>
            );
          })}
          {!drivers.isLoading && driverList.length === 0 && <p className="muted">No drivers yet.</p>}
        </section>

        <div className="board-columns">
          {COLUMNS.map((c) => (
            <section key={c.key} className={`board-column ${c.key}`} aria-label={c.title}>
              <h3>
                {c.title} <span className="count">{columns[c.key].length}</span>
              </h3>
              <p className="muted hint">{c.hint}</p>
              {columns[c.key].map((job) => (
                <JobCard
                  key={job.id}
                  job={job}
                  drivers={driverList}
                  busy={busy}
                  customer={job.customer_name || customerName(job.customer_id)}
                  driver={job.driver_id ? job.driver_name || driverName(job.driver_id) : null}
                  pending={offer.isPending}
                  onOffer={(driverId) => offer.mutate({ jobId: job.id, driverId })}
                />
              ))}
              {!loading && columns[c.key].length === 0 && <p className="muted hint">None.</p>}
            </section>
          ))}
        </div>
      </div>
    </div>
  );
}

function JobCard({
  job,
  drivers,
  busy,
  customer,
  driver,
  pending,
  onOffer,
}: {
  job: Job;
  drivers: Driver[];
  busy: ReadonlySet<string>;
  customer: string;
  driver: string | null;
  pending: boolean;
  onOffer: (driverId: string) => void;
}) {
  const [driverId, setDriverId] = useState('');
  const offerable = canOffer(job.status);
  // Asked for only once the dispatcher reaches for this card's picker.
  const [wanted, setWanted] = useState(false);
  const suggested = useQuery({
    queryKey: ['job', job.id, 'suggested-drivers'],
    queryFn: () => jobsApi.suggestedDrivers(job.id),
    enabled: wanted && offerable,
    staleTime: 30_000,
    retry: false,
  });
  const label = `job ${job.id.slice(0, 8)} from ${job.pickup}`;

  return (
    <article
      className={`job-card${offerable ? ' draggable' : ''}`}
      draggable={offerable}
      onDragStart={(e) => {
        e.dataTransfer.setData(DRAG_TYPE, job.id);
        e.dataTransfer.effectAllowed = 'move';
      }}
    >
      <div className="top">
        <Link to={`/jobs/${job.id}`}>{job.id.slice(0, 8)}</Link>
        <StatusBadge status={job.status} />
      </div>
      <div>
        {job.pickup} → {job.dropoff}
      </div>
      <div className="muted">
        {new Date(job.scheduled_at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}
      </div>
      <div className="muted">
        {customer}
        {driver && job.status !== 'rejected' ? ` · ${driver}` : ''}
      </div>
      {Boolean(job.open_incidents) && (
        <Link to={`/jobs/${job.id}`} className="problem-flag">
          {job.open_incidents === 1 ? '1 open problem' : `${job.open_incidents} open problems`}
        </Link>
      )}
      {job.status === 'offered' && <OfferCountdown expiresAt={job.offer_expires_at} />}
      {offerable && (
        <div className="offer-row">
          <select
            aria-label={`Driver for ${label}`}
            value={driverId}
            onFocus={() => setWanted(true)}
            onPointerEnter={() => setWanted(true)}
            onChange={(e) => setDriverId(e.target.value)}
          >
            <option value="">Choose driver…</option>
            {driverChoices(drivers, suggested.data).map((c) => (
              <option key={c.id} value={c.id}>
                {choiceLabel(c, busy)}
              </option>
            ))}
          </select>
          <button
            type="button"
            aria-label={`Offer ${label}`}
            disabled={!driverId || pending}
            onClick={() => {
              onOffer(driverId);
              setDriverId('');
            }}
          >
            Offer
          </button>
        </div>
      )}
    </article>
  );
}
