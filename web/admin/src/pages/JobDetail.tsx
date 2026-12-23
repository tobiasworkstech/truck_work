import { useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useParams } from 'react-router-dom';
import { jobsApi, driversApi, customersApi, JOB_STATUSES, JobStatus } from '../api/dispatch';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { StatusBadge } from '../components/StatusBadge';
import { SearchableSelect } from '../components/SearchableSelect';
import { trackingResource } from '../api/tracking';
import { ticketsResource } from '../api/tickets';
import { invoiceResource, Invoice } from '../api/invoices';
import { payoutResource, Payout } from '../api/payouts';
import { downloadAuthed } from '../api/downloads';
import { AuthedImage } from '../components/AuthedImage';
import { HeldNote } from '../components/HeldNote';
import { MessagesPanel } from '../components/MessagesPanel';
import { PayoutExpenses } from '../components/PayoutExpenses';
import { TicketReview } from '../components/TicketReview';
import { FlyTo, JobStop, LiveMap, distanceMiles, formatDistance } from '../components/Map/LiveMap';
import { statusText } from '../util/status';
import { JobIncidents } from '../components/JobIncidents';
import { OfferCountdown } from '../components/OfferCountdown';
import { ReassignDialog } from '../components/ReassignDialog';
import { SuggestedCharge } from '../components/SuggestedCharge';
import { PaymentInfo } from '../components/PaymentInfo';
import {
  amountLocked,
  isProcessing,
  PROCESSING_REFRESH_MS,
  showSimulatedNote,
  SIMULATED_NOTE,
  statusLabel,
} from '../util/payment';
import { WaitingTime } from '../components/WaitingTime';
import { choiceLabel, choiceWarning, driverChoices } from '../util/drivers';
import { canSetInvoiceAmount } from '../util/amount';
import { canReassign } from '../util/reassign';
import { Timeline } from '../components/Timeline';
import { warningText } from '../util/jobBoard';
import { CANCEL_REASONS, MAX_REASON_LENGTH } from '../util/reasons';

export function JobDetail() {
  const { id = '' } = useParams();
  const qc = useQueryClient();
  // A completed job is terminal: no driver pings, no status changes will come.
  // Stop polling the job + tracking endpoints (and freeze the LIVE badge) once
  // it reaches `completed` so we don't keep hammering /tracking/* for a job
  // that can never move again.
  const job = useQuery({
    queryKey: ['job', id],
    queryFn: () => jobsApi.get(id),
    enabled: !!id,
    refetchInterval: (query) => (query.state.data?.status === 'completed' ? false : 5000),
  });
  const jobCompleted = job.data?.status === 'completed';
  const { data: drivers } = useQuery({ queryKey: ['drivers'], queryFn: () => driversApi.list() });
  const { data: customers } = useQuery({ queryKey: ['customers'], queryFn: () => customersApi.list() });
  const ticketDetail = useQuery({
    queryKey: ['ticket', 'by-job', id],
    queryFn: () => ticketsResource.findForJob(id),
    enabled: !!id,
    refetchInterval: 8000,
  });

  // Invoice + payout lookups: the per-job auto-draft consumer + manual create
  // can both produce records linked by job_id. There's at most one of each per
  // job; we list-and-filter rather than add a new GET-by-job endpoint to avoid
  // forking the service API surface for the dashboard.
  const invoicesQ = useQuery({
    queryKey: ['invoices'],
    queryFn: () => invoiceResource.list(),
    refetchInterval: (query) =>
      query.state.data?.items.some((i) => i.job_id === id && isProcessing(i)) ? PROCESSING_REFRESH_MS : 10000,
  });
  const payoutsQ = useQuery({
    queryKey: ['payouts'],
    queryFn: () => payoutResource.list(),
    refetchInterval: (query) =>
      query.state.data?.items.some((p) => p.job_id === id && isProcessing(p)) ? PROCESSING_REFRESH_MS : 10000,
  });
  const jobInvoice = (invoicesQ.data?.items || []).find((inv) => inv.job_id === id) ?? null;
  const jobPayouts = (payoutsQ.data?.items || []).filter((p) => p.job_id === id);
  const liveLocations = useQuery({
    queryKey: ['tracking', 'live'],
    queryFn: () => trackingResource.live(),
    refetchInterval: jobCompleted ? false : 5000,
  });
  const history = useQuery({
    queryKey: ['tracking', 'history', id],
    queryFn: () => trackingResource.history(id),
    enabled: !!id,
    refetchInterval: jobCompleted ? false : 5000,
  });

  const [driverId, setDriverId] = useState('');
  const [nextStatus, setNextStatus] = useState<JobStatus>('en_route');

  const timeline = useQuery({
    queryKey: ['job', id, 'timeline'],
    queryFn: () => jobsApi.timeline(id),
    enabled: !!id,
    // Keeps its pace while the job can still move; the key shares the ['job', id]
    // prefix so assign and status changes refresh it at once.
    refetchInterval: jobCompleted ? false : 5000,
  });
  const [cancelReason, setCancelReason] = useState('');
  const [cancelNote, setCancelNote] = useState('');
  const [warning, setWarning] = useState<string | null>(null);
  const [reassigning, setReassigning] = useState(false);
  const status = job.data?.status;
  const reassignable = canReassign(status ?? '');
  // Without an answer the pickers fall back to the plain driver list.
  const suggested = useQuery({
    queryKey: ['job', id, 'suggested-drivers'],
    queryFn: () => jobsApi.suggestedDrivers(id),
    enabled: !!status && status !== 'completed' && status !== 'cancelled',
    refetchInterval: 30_000,
    retry: false,
  });

  const assign = useMutation({
    mutationFn: () => jobsApi.assign(id, driverId.trim()),
    onMutate: () => setWarning(null),
    onSuccess: (result) => {
      const name = drivers?.find((d) => d.id === result.driver_id)?.name ?? 'the driver';
      setWarning(warningText(result.warnings, name));
      setDriverId('');
      qc.invalidateQueries({ queryKey: ['job', id] });
      qc.invalidateQueries({ queryKey: ['jobs'] });
    },
  });

  const setStatus = useMutation({
    mutationFn: () =>
      jobsApi.setStatus(
        id,
        nextStatus,
        nextStatus === 'cancelled'
          ? { reason: cancelReason || undefined, note: cancelNote.trim() || undefined }
          : {},
      ),
    onSuccess: () => {
      setCancelReason('');
      setCancelNote('');
      qc.invalidateQueries({ queryKey: ['job', id] });
      qc.invalidateQueries({ queryKey: ['jobs'] });
    },
  });

  if (job.isLoading) return <p className="muted">Loading…</p>;
  // A failed refresh keeps the page, and a half typed message, on screen.
  if (job.error && !job.data) return <ErrorBox error={job.error} />;
  if (!job.data) return null;

  const j = job.data;
  const driver = drivers?.find((d) => d.id === j.driver_id);
  const choices = driverChoices(drivers ?? [], suggested.data, reassignable ? j.driver_id : null);
  const preWarning = choiceWarning(choices.find((c) => c.id === driverId));
  const customer = customers?.find((c) => c.id === j.customer_id);
  const live = liveLocations.data?.find((loc) => loc.JobID === j.id);
  const jobStops: JobStop[] = [];
  if (j.pickup_lat != null && j.pickup_lng != null) {
    jobStops.push({
      id: `${j.id}:pickup`,
      job_id: j.id,
      kind: 'pickup',
      label: j.pickup,
      lat: j.pickup_lat,
      lon: j.pickup_lng,
    });
  }
  if (j.dropoff_lat != null && j.dropoff_lng != null) {
    jobStops.push({
      id: `${j.id}:dropoff`,
      job_id: j.id,
      kind: 'dropoff',
      label: j.dropoff,
      lat: j.dropoff_lat,
      lon: j.dropoff_lng,
    });
  }
  const mapLocations = live
    ? [
        {
          id: live.ID,
          job_id: live.JobID,
          driver_id: live.DriverID,
          lat: live.Latitude,
          lon: live.Longitude,
          heading: live.Heading,
          driver_name: driver?.name || live.DriverID.slice(0, 8),
          status: j.status,
        },
      ]
    : [];
  const trajectories = (history.data || []).length > 1
    ? [(history.data || []).map((loc) => [loc.Longitude, loc.Latitude])]
    : [];
  const flyTo: FlyTo | null = live
    ? { lng: live.Longitude, lat: live.Latitude, zoom: 12 }
    : jobStops[0]
      ? { lng: jobStops[0].lon, lat: jobStops[0].lat, zoom: 12 }
      : null;

  return (
    <>
      <div className="card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 8, gap: 10, flexWrap: 'wrap' }}>
          <h2 style={{ margin: 0 }}>Job {j.id.slice(0, 8)}…</h2>
          <AutoRefresh
            intervalMs={5000}
            lastUpdatedAt={job.dataUpdatedAt}
            paused={jobCompleted}
            label={jobCompleted ? 'Completed · not live' : 'Live'}
          />
        </div>
        <p>
          <Link to="/jobs">← Back to jobs</Link>
        </p>
        <ErrorBox error={job.error} />
        {Boolean(j.unread_messages) && (
          <p>
            <button type="button" className="secondary small" onClick={showMessages}>
              {j.unread_messages} unread {j.unread_messages === 1 ? 'message' : 'messages'}
            </button>
          </p>
        )}
        <table>
          <tbody>
            <tr>
              <th style={{ width: 160 }}>Status</th>
              <td>
                <StatusBadge status={j.status} />{' '}
                {j.status === 'offered' && <OfferCountdown expiresAt={j.offer_expires_at} />}
              </td>
            </tr>
            <tr>
              <th>Job ID</th>
              <td>
                <code>{j.id}</code>
              </td>
            </tr>
            {j.order_id && (
              <tr>
                <th>Order</th>
                <td>
                  <Link to={`/orders/${j.order_id}`}>{j.order_id.slice(0, 8)}</Link>
                  {j.load_number != null ? ` · load ${j.load_number}` : ''}
                </td>
              </tr>
            )}
            {j.material && (
              <tr>
                <th>Material</th>
                <td>{j.material}</td>
              </tr>
            )}
            <tr>
              <th>Customer</th>
              <td>
                {customer ? <strong>{customer.name}</strong> : <span className="muted">…</span>}{' '}
                <code className="muted">{j.customer_id}</code>
              </td>
            </tr>
            <tr>
              <th>Driver</th>
              <td>
                {j.driver_id ? (
                  <>
                    {driver ? <strong>{driver.name}</strong> : <span className="muted">…</span>}{' '}
                    <code className="muted">{j.driver_id}</code>
                  </>
                ) : (
                  <span className="muted">—</span>
                )}
              </td>
            </tr>
            <tr>
              <th>Pickup</th>
              <td><LocationCell label={j.pickup} lat={j.pickup_lat} lng={j.pickup_lng} /></td>
            </tr>
            <tr>
              <th>Dropoff</th>
              <td><LocationCell label={j.dropoff} lat={j.dropoff_lat} lng={j.dropoff_lng} /></td>
            </tr>
            <tr>
              <th>Scheduled</th>
              <td>{new Date(j.scheduled_at).toLocaleString()}</td>
            </tr>
            <tr>
              <th>Created</th>
              <td className="muted">{new Date(j.created_at).toLocaleString()}</td>
            </tr>
            <tr>
              <th>Updated</th>
              <td className="muted">{new Date(j.updated_at).toLocaleString()}</td>
            </tr>
          </tbody>
        </table>
      </div>

      {live && (j.pickup_lat != null || j.dropoff_lat != null) && (
        <DriverDistancePanel
          driverName={driver?.name || (live.DriverID ? live.DriverID.slice(0, 8) : 'driver')}
          status={j.status}
          truck={{ lat: live.Latitude, lon: live.Longitude }}
          pickup={
            j.pickup_lat != null && j.pickup_lng != null
              ? { lat: j.pickup_lat, lon: j.pickup_lng, label: j.pickup }
              : null
          }
          dropoff={
            j.dropoff_lat != null && j.dropoff_lng != null
              ? { lat: j.dropoff_lat, lon: j.dropoff_lng, label: j.dropoff }
              : null
          }
          updatedAt={new Date(live.PingedAt)}
        />
      )}

      {(jobStops.length > 0 || mapLocations.length > 0) && (
        <div className="card">
          <h2>Job map</h2>
          <ErrorBox error={liveLocations.error || history.error} />
          <LiveMap
            locations={mapLocations}
            jobStops={jobStops}
            trajectories={trajectories}
            selectedDriverId={j.driver_id ?? null}
            flyTo={flyTo}
            fitToContent
            height={420}
          />
        </div>
      )}

      <JobIncidents
        jobId={id}
        live={!jobCompleted}
        driverName={(d) => drivers?.find((x) => x.id === d)?.name ?? d.slice(0, 8)}
      />

      <WaitingTime jobId={id} atPickup={j.status === 'on_site'} />

      <MessagesPanel key={j.id} jobId={j.id} unread={j.unread_messages} />

      <div className="card">
        <h2>Timeline</h2>
        <ErrorBox error={timeline.error} />
        {timeline.data && (
          <Timeline
            events={timeline.data.events ?? []}
            driverName={(d) => drivers?.find((x) => x.id === d)?.name ?? d.slice(0, 8)}
          />
        )}
      </div>

      <TicketCard
        jobId={id}
        jobStatus={j.status}
        detail={ticketDetail.data ?? null}
        loading={ticketDetail.isLoading}
      />

      <BillingCard
        jobId={id}
        invoice={jobInvoice}
        payouts={jobPayouts}
        loading={invoicesQ.isLoading || payoutsQ.isLoading}
      />

      <div className="card">
        <h2>{reassignable ? 'Reassign driver' : 'Assign driver'}</h2>
        <ErrorBox error={assign.error} />
        <div role="status">{warning && <div className="banner">{warning}</div>}</div>
        {reassignable ? (
          <>
            <button type="button" onClick={() => setReassigning(true)}>
              Reassign…
            </button>
            <p className="muted" style={{ fontSize: 12, marginTop: 8 }}>
              Moves the job to another driver, who gets a new offer. A reason is required.
            </p>
          </>
        ) : (
          <>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <SearchableSelect
                value={driverId}
                onChange={setDriverId}
                placeholder="Select a driver"
                style={{ width: '100%' }}
                options={choices.map((c) => ({
                  value: c.id,
                  label: `${choiceLabel(c)} (${c.id.slice(0, 8)})`,
                }))}
              />
              {preWarning && <div className="banner">{preWarning}</div>}
              <div style={{ display: 'flex', justifyContent: 'flex-start' }}>
                <button
                  disabled={!driverId.trim() || assign.isPending}
                  onClick={() => assign.mutate()}
                >
                  Assign
                </button>
              </div>
            </div>
            <p className="muted" style={{ fontSize: 12, marginTop: 8 }}>
              {suggested.data?.length ? 'Suggested drivers are listed first. ' : ''}
              Sends the driver an offer and an SMS (<code>jobs.offered</code>). The ticket is created when
              the driver accepts (<code>jobs.assigned</code>).
            </p>
          </>
        )}
        {reassigning && reassignable && (
          <ReassignDialog
            jobId={id}
            choices={choices}
            currentDriver={driver?.name ?? 'The current driver'}
            onClose={() => setReassigning(false)}
            onDone={(result) => {
              const name = drivers?.find((d) => d.id === result.driver_id)?.name ?? 'the driver';
              setWarning(warningText(result.warnings, name));
            }}
          />
        )}
      </div>

      <div className="card">
        <h2>Change status</h2>
        <ErrorBox error={setStatus.error} />
        <div className="row">
          <SearchableSelect
            value={nextStatus}
            onChange={(value) => setNextStatus(value as JobStatus)}
            options={JOB_STATUSES.map((s) => ({
              value: s,
              label: statusText(s),
            }))}
          />
          <button
            disabled={setStatus.isPending}
            onClick={() => setStatus.mutate()}
          >
            Update
          </button>
        </div>
        {nextStatus === 'cancelled' && (
          <div style={{ marginTop: 12, maxWidth: 480 }}>
            <div className="form-row">
              <label htmlFor="cancel-reason">Cancel reason</label>
              <select id="cancel-reason" value={cancelReason} onChange={(e) => setCancelReason(e.target.value)}>
                <option value="">No reason given</option>
                {CANCEL_REASONS.map((r) => (
                  <option key={r.value} value={r.value}>
                    {r.label}
                  </option>
                ))}
              </select>
            </div>
            <div className="form-row">
              <label htmlFor="cancel-note">Note (staff only)</label>
              <textarea
                id="cancel-note"
                rows={2}
                maxLength={MAX_REASON_LENGTH}
                value={cancelNote}
                onChange={(e) => setCancelNote(e.target.value)}
              />
            </div>
          </div>
        )}
      </div>
    </>
  );
}

function showMessages() {
  document.getElementById('messages')?.scrollIntoView({ behavior: 'smooth' });
  document.getElementById('message-text')?.focus({ preventScroll: true });
}

function TicketCard({
  jobId,
  jobStatus,
  detail,
  loading,
}: {
  jobId: string;
  jobStatus: JobStatus;
  detail: { ticket: import('../api/tickets').Ticket; photo_urls: string[] } | null;
  loading: boolean;
}) {
  const qc = useQueryClient();
  const fileInput = useRef<HTMLInputElement>(null);
  const [adminNotes, setAdminNotes] = useState('');

  const ticketId = detail?.ticket.id ?? '';
  const photos = detail?.photo_urls ?? [];
  const ticketStatus = detail?.ticket.status;
  const existingNotes = detail?.ticket.notes ?? '';

  const invalidate = () => {
    qc.invalidateQueries({ queryKey: ['ticket', 'by-job', jobId] });
    qc.invalidateQueries({ queryKey: ['tickets'] });
    qc.invalidateQueries({ queryKey: ['job', jobId] });
  };

  const upload = useMutation({
    mutationFn: (file: File) => ticketsResource.uploadPhoto(ticketId, file),
    onSuccess: () => {
      invalidate();
      if (fileInput.current) fileInput.current.value = '';
    },
  });

  // Two-step finalize: close the ticket with the typed notes, then push
  // the job to `completed`. The admin button below either does only the
  // first step (when the job is mid-trip) or both (when explicitly asked).
  const completeTicket = useMutation({
    mutationFn: () => ticketsResource.complete(ticketId, adminNotes || existingNotes || ''),
    onSuccess: () => {
      invalidate();
      setAdminNotes('');
    },
  });

  const completeBoth = useMutation({
    mutationFn: async () => {
      if (ticketStatus !== 'completed') {
        await ticketsResource.complete(ticketId, adminNotes || existingNotes || '');
      }
      if (jobStatus !== 'completed') {
        await jobsApi.setStatus(jobId, 'completed');
      }
    },
    onSuccess: () => {
      invalidate();
      setAdminNotes('');
    },
  });

  if (loading && !detail) {
    return (
      <div className="card">
        <h2>Ticket</h2>
        <p className="muted">Loading…</p>
      </div>
    );
  }
  if (!detail) {
    return (
      <div className="card">
        <h2>Ticket</h2>
        <p className="muted">No ticket yet — the driver hasn't started this trip.</p>
      </div>
    );
  }
  const t = detail.ticket;
  const miles = t.route_distance_meters != null ? t.route_distance_meters / 1609.344 : null;
  const hms = formatDuration(t.route_duration_seconds ?? null);
  const photoGateClosed = photos.length < 2;
  const ticketClosed = t.status === 'completed';
  const jobClosed = jobStatus === 'completed';

  return (
    <div className="card">
      <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap', marginBottom: 8 }}>
        <h2 style={{ margin: 0 }}>Ticket</h2>
        <Link to={`/tickets/${t.id}`} className="muted" style={{ fontSize: 12 }}>
          open full view →
        </Link>
      </div>
      <table>
        <tbody>
          <tr><th style={{ width: 160 }}>Status</th><td><StatusBadge status={t.status} /></td></tr>
          <tr><th>Ticket ID</th><td><code>{t.id}</code></td></tr>
          {miles != null && (
            <tr><th>Distance</th><td>{miles.toFixed(1)} mi / {(miles * 1.609344).toFixed(1)} km</td></tr>
          )}
          {hms && (
            <tr><th>Est. duration</th><td>{hms}</td></tr>
          )}
          {t.route_source && (
            <tr><th>Route source</th><td className="muted">{t.route_source}{t.route_profile ? ` · ${t.route_profile}` : ''}</td></tr>
          )}
          {t.completed_at && (
            <tr><th>Completed</th><td>{new Date(t.completed_at).toLocaleString()}</td></tr>
          )}
          {t.notes && (
            <tr><th>Notes</th><td style={{ whiteSpace: 'pre-wrap' }}>{t.notes}</td></tr>
          )}
        </tbody>
      </table>

      <TicketReview ticket={t} />

      <h3 style={{ marginTop: 16 }}>Photos ({photos.length})</h3>
      {photos.length === 0 ? (
        <p className="muted">No photos uploaded yet.</p>
      ) : (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, 1fr)', gap: 8 }}>
          {photos.map((url, i) => (
            <AuthedImage
              key={i}
              url={url}
              alt={`Ticket photo ${i + 1}`}
              style={{
                width: '100%',
                aspectRatio: '4/3',
                objectFit: 'cover',
                borderRadius: 8,
                border: '1px solid var(--border)',
                cursor: 'pointer',
                transition: 'transform 120ms ease, border-color 120ms ease',
              }}
              onClick={(resolved) => window.open(resolved, '_blank', 'noopener,noreferrer')}
            />
          ))}
        </div>
      )}

      {!ticketClosed && (
        <div style={{ marginTop: 16, paddingTop: 16, borderTop: '1px solid var(--border)' }}>
          <h3 style={{ marginBottom: 8 }}>Admin actions</h3>
          <ErrorBox error={upload.error || completeTicket.error || completeBoth.error} />

          <div className="form-row" style={{ marginTop: 8 }}>
            <label>Upload photo</label>
            <input
              ref={fileInput}
              type="file"
              accept="image/*"
              onChange={(e) => {
                const file = e.target.files?.[0];
                if (file) upload.mutate(file);
              }}
              disabled={upload.isPending}
            />
            {photoGateClosed && (
              <span className="muted" style={{ fontSize: 11, marginTop: 4 }}>
                ⚠ Photo gate: closing the ticket needs at least 2 photos. Currently {photos.length}.
              </span>
            )}
          </div>

          <div className="form-row" style={{ marginTop: 8 }}>
            <label>Notes (will be saved on close)</label>
            <textarea
              rows={3}
              value={adminNotes}
              onChange={(e) => setAdminNotes(e.target.value)}
              placeholder={existingNotes ? `Current: ${existingNotes}` : 'Optional notes…'}
            />
          </div>

          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', marginTop: 8 }}>
            <button
              disabled={completeTicket.isPending || completeBoth.isPending || photoGateClosed}
              onClick={() => completeTicket.mutate()}
              title={photoGateClosed ? 'Upload at least 2 photos before closing the ticket' : 'Close the ticket'}
            >
              {completeTicket.isPending ? 'Closing ticket…' : 'Close ticket'}
            </button>
            {!jobClosed && (
              <button
                disabled={completeBoth.isPending || completeTicket.isPending || photoGateClosed}
                onClick={() => {
                  if (confirm('Close the ticket and mark the job as completed?')) completeBoth.mutate();
                }}
                title={photoGateClosed ? 'Upload at least 2 photos before closing' : 'Close ticket and finalize the job'}
              >
                {completeBoth.isPending ? 'Finalising…' : '✓ Close ticket + complete job'}
              </button>
            )}
          </div>
        </div>
      )}

      {ticketClosed && !jobClosed && (
        <div style={{ marginTop: 16, paddingTop: 16, borderTop: '1px solid var(--border)' }}>
          <ErrorBox error={completeBoth.error} />
          <p className="muted" style={{ fontSize: 12, marginBottom: 8 }}>
            Ticket is closed; the job is still <code>{jobStatus}</code>. Mark it completed?
          </p>
          <button
            disabled={completeBoth.isPending}
            onClick={() => completeBoth.mutate()}
          >
            {completeBoth.isPending ? 'Updating…' : 'Mark job as completed'}
          </button>
        </div>
      )}
    </div>
  );
}

function BillingCard({
  jobId,
  invoice,
  payouts,
  loading,
}: {
  jobId: string;
  invoice: Invoice | null;
  payouts: Payout[];
  loading: boolean;
}) {
  const badge = (status: string) => {
    if (status === 'paid') return 'completed';
    if (status === 'pending' || status === 'draft') return 'pending';
    if (status === 'overdue' || status === 'cancelled') return 'rejected';
    if (status === 'processing' || status === 'payment_returned') return status;
    return '';
  };

  return (
    <div className="card">
      <h2>Billing &amp; payout</h2>
      {loading && !invoice && payouts.length === 0 ? (
        <p className="muted" style={{ padding: 12, textAlign: 'center' }}>Loading…</p>
      ) : (
        <div className="billing-grid">
          {/* INVOICE column */}
          <div>
            <h3>Invoice</h3>
            {invoice ? (
              <table>
                <tbody>
                  <tr><th style={{ width: 90 }}>ID</th><td><code>{invoice.id.slice(0, 8)}…</code></td></tr>
                  <tr><th>Amount</th><td style={{ fontWeight: 600 }}>${invoice.amount.toFixed(2)}</td></tr>
                  <tr><th>Status</th><td><span className={`badge ${badge(invoice.status)}`}>{statusLabel(invoice.status)}</span>
                    <HeldNote held={invoice.on_hold} disputed={invoice.disputed} />
                    <PaymentInfo resource="invoices" record={invoice} />
                  </td></tr>
                  {Boolean(invoice.detention_suggested_cents) && (
                    <tr><td colSpan={2}>
                      <SuggestedCharge
                        cents={invoice.detention_suggested_cents}
                        minutes={invoice.detention_minutes}
                        amount={invoice.amount}
                        editable={canSetInvoiceAmount(invoice.status) && !invoice.on_hold}
                      />
                    </td></tr>
                  )}
                  <tr><th>Created</th><td className="muted" style={{ fontSize: 12 }}>
                    {new Date(invoice.created_at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}
                  </td></tr>
                  <tr><td colSpan={2} style={{ paddingTop: 10 }}>
                    <button
                      style={{ padding: '6px 14px', fontSize: 12, marginRight: 6 }}
                      onClick={() =>
                        downloadAuthed(
                          `/api/invoices/invoices/${invoice.id}/pdf`,
                          `invoice_${invoice.id.slice(0, 8)}.pdf`,
                        ).catch(alert)
                      }
                    >
                      Download PDF
                    </button>
                    <Link to={`/invoices?customer_id=${invoice.customer_id || ''}`}>
                      <button className="secondary" style={{ padding: '6px 14px', fontSize: 12 }}>
                        Open in Invoices
                      </button>
                    </Link>
                  </td></tr>
                </tbody>
              </table>
            ) : (
              <p className="muted" style={{ padding: 12 }}>
                No invoice yet — drafted automatically when the job completes, or create one manually from the{' '}
                <Link to="/invoices">Invoices page</Link>.
              </p>
            )}
          </div>

          {/* PAYOUT column */}
          <div>
            <h3>Driver payout</h3>
            {payouts.length > 0 ? (
              <table>
                <thead>
                  <tr>
                    <th>ID</th>
                    <th style={{ textAlign: 'right' }}>Amount</th>
                    <th>Status</th>
                  </tr>
                </thead>
                <tbody>
                  {payouts.map((p) => (
                    <tr key={p.id}>
                      <td><code>{p.id.slice(0, 8)}…</code></td>
                      <td style={{ textAlign: 'right', fontWeight: 600 }}>
                        ${p.amount.toFixed(2)}
                        <PayoutExpenses payout={p} />
                        <SuggestedCharge
                          cents={p.detention_suggested_cents}
                          minutes={p.detention_minutes}
                          amount={p.amount}
                          editable={p.status === 'draft' || p.status === 'pending'}
                          locked={Boolean(p.payment) && amountLocked(p.status)}
                        />
                      </td>
                      <td><span className={`badge ${badge(p.status)}`}>{statusLabel(p.status)}</span>
                        <PaymentInfo resource="payouts" record={p} />
                      </td>
                    </tr>
                  ))}
                  <tr><td colSpan={3} style={{ paddingTop: 10 }}>
                    <Link to={`/payouts`}>
                      <button className="secondary" style={{ padding: '6px 14px', fontSize: 12 }}>
                        Open in Payouts
                      </button>
                    </Link>
                  </td></tr>
                </tbody>
              </table>
            ) : (
              <p className="muted" style={{ padding: 12 }}>
                No payout yet for this job. Drafted on <code>jobs.completed</code>, or create one from the{' '}
                <Link to="/payouts">Payouts page</Link>.
              </p>
            )}
            {/* jobId is preserved as part of the query key chain via the parent; quick reference for support */}
            <p className="muted" style={{ fontSize: 11, marginTop: 8 }}>Job ID: <code>{jobId}</code></p>
          </div>
        </div>
      )}
      {[...(invoice ? [invoice] : []), ...payouts].some(showSimulatedNote) && (
        <p className="muted sim-note">{SIMULATED_NOTE}</p>
      )}
    </div>
  );
}

/**
 * Inline pickup/dropoff cell that links the address text to Google Maps when
 * coordinates are available. Falls back to plain text otherwise. The link
 * opens in a new tab — Maps handles deep-linking to Apple Maps on macOS.
 */
function LocationCell({ label, lat, lng }: { label: string; lat: number | null | undefined; lng: number | null | undefined }) {
  if (lat == null || lng == null) {
    return <span>{label}</span>;
  }
  const url = `https://www.google.com/maps/search/?api=1&query=${lat},${lng}`;
  return (
    <a
      href={url}
      target="_blank"
      rel="noopener noreferrer"
      style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}
      title="Open in Google Maps"
    >
      {label}
      <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>
        <polyline points="15 3 21 3 21 9"/>
        <line x1="10" y1="14" x2="21" y2="3"/>
      </svg>
    </a>
  );
}

function formatDuration(seconds: number | null): string | null {
  if (seconds == null) return null;
  const total = Math.round(seconds);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  if (h > 0 && m > 0) return `${h}h ${m}m`;
  if (h > 0) return `${h}h`;
  return `${m}m`;
}

type LatLon = { lat: number; lon: number; label?: string };

/**
 * Live "how far is the truck" readout. While the driver is heading to pickup
 * the pickup leg is highlighted; once at on_site the dropoff leg lights up.
 * The dispatch state machine doesn't have a distinct "en route to dropoff"
 * state, so we infer the active leg from job.status.
 */
function DriverDistancePanel(props: {
  driverName: string;
  status: JobStatus;
  truck: LatLon;
  pickup: LatLon | null;
  dropoff: LatLon | null;
  updatedAt: Date;
}) {
  const pickupMiles = props.pickup ? distanceMiles(props.truck, props.pickup) : null;
  const dropoffMiles = props.dropoff ? distanceMiles(props.truck, props.dropoff) : null;

  // Active leg: en_route or accepted → heading to pickup. on_site → heading to
  // dropoff (in the simulator's view). completed → no active leg.
  let activeLeg: 'pickup' | 'dropoff' | null = null;
  if (props.status === 'accepted' || props.status === 'en_route') activeLeg = 'pickup';
  else if (props.status === 'on_site') activeLeg = 'dropoff';

  const Row = (p: {
    label: string;
    address?: string;
    miles: number | null;
    active: boolean;
  }) => (
    <div
      style={{
        display: 'flex',
        justifyContent: 'space-between',
        alignItems: 'baseline',
        padding: '8px 12px',
        borderRadius: 6,
        border: `1px solid ${p.active ? 'var(--accent)' : 'var(--border)'}`,
        background: p.active ? 'rgba(56,189,248,.08)' : 'var(--panel-2)',
        gap: 16,
      }}
    >
      <div style={{ minWidth: 0 }}>
        <div style={{ fontWeight: 600, color: p.active ? 'var(--accent)' : 'var(--text)' }}>
          {p.active ? '▶ ' : ''}
          {p.label}
        </div>
        {p.address && (
          <div
            className="muted"
            style={{
              fontSize: 12,
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              whiteSpace: 'nowrap',
              maxWidth: 480,
            }}
          >
            {p.address}
          </div>
        )}
      </div>
      <div
        style={{
          fontVariantNumeric: 'tabular-nums',
          fontWeight: 700,
          fontSize: 18,
          color: p.active ? 'var(--accent)' : 'var(--text)',
        }}
      >
        {p.miles == null ? '—' : formatDistance(p.miles)}
      </div>
    </div>
  );

  return (
    <div className="card">
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <h2 style={{ margin: 0 }}>Driver distance</h2>
        <span className="muted" style={{ fontSize: 12 }}>
          {props.driverName} · last ping {relativeTime(props.updatedAt)}
        </span>
      </div>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 12 }}>
        <Row
          label="To pickup"
          address={props.pickup?.label}
          miles={pickupMiles}
          active={activeLeg === 'pickup'}
        />
        <Row
          label="To final destination"
          address={props.dropoff?.label}
          miles={dropoffMiles}
          active={activeLeg === 'dropoff'}
        />
      </div>
    </div>
  );
}

function relativeTime(t: Date) {
  const secs = Math.max(0, Math.round((Date.now() - t.getTime()) / 1000));
  if (secs < 60) return `${secs}s ago`;
  const mins = Math.floor(secs / 60);
  if (mins < 60) return `${mins}m ago`;
  return t.toLocaleTimeString();
}
