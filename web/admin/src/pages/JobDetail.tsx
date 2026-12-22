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
import { FlyTo, JobStop, LiveMap, distanceMiles, formatDistance } from '../components/Map/LiveMap';
import { statusText } from '../util/status';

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
    refetchInterval: 10000,
  });
  const payoutsQ = useQuery({
    queryKey: ['payouts'],
    queryFn: () => payoutResource.list(),
    refetchInterval: 10000,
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

  const assign = useMutation({
    mutationFn: () => jobsApi.assign(id, driverId.trim()),
    onSuccess: () => {
      setDriverId('');
      qc.invalidateQueries({ queryKey: ['job', id] });
      qc.invalidateQueries({ queryKey: ['jobs'] });
    },
  });

  const setStatus = useMutation({
    mutationFn: () => jobsApi.setStatus(id, nextStatus),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['job', id] });
      qc.invalidateQueries({ queryKey: ['jobs'] });
    },
  });

  if (job.isLoading) return <p className="muted">Loading…</p>;
  if (job.error) return <ErrorBox error={job.error} />;
  if (!job.data) return null;

  const j = job.data;
  const driver = drivers?.find((d) => d.id === j.driver_id);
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
            label="Completed · not live"
          />
        </div>
        <p>
          <Link to="/jobs">← Back to jobs</Link>
        </p>
        <table>
          <tbody>
            <tr>
              <th style={{ width: 160 }}>Status</th>
              <td>
                <StatusBadge status={j.status} />
              </td>
            </tr>
            <tr>
              <th>Job ID</th>
              <td>
                <code>{j.id}</code>
              </td>
            </tr>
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
        <h2>Assign driver</h2>
        <ErrorBox error={assign.error} />
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <SearchableSelect
            value={driverId}
            onChange={setDriverId}
            placeholder="Select a driver"
            style={{ width: '100%' }}
            options={(drivers || []).map((d) => ({
              value: d.id,
              label: `${d.name} (${d.id.slice(0, 8)})`,
            }))}
          />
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
          Publishes <code>jobs.assigned</code> — ticket-svc will auto-create a ticket.
        </p>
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
      </div>
    </>
  );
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
              onClick={() => window.open(url, '_blank', 'noopener,noreferrer')}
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
    return '';
  };

  return (
    <div className="card">
      <h2>Billing &amp; payout</h2>
      {loading && !invoice && payouts.length === 0 ? (
        <p className="muted" style={{ padding: 12, textAlign: 'center' }}>Loading…</p>
      ) : (
        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 16 }}>
          {/* INVOICE column */}
          <div>
            <h3>Invoice</h3>
            {invoice ? (
              <table>
                <tbody>
                  <tr><th style={{ width: 90 }}>ID</th><td><code>{invoice.id.slice(0, 8)}…</code></td></tr>
                  <tr><th>Amount</th><td style={{ fontWeight: 600 }}>${invoice.amount.toFixed(2)}</td></tr>
                  <tr><th>Status</th><td><span className={`badge ${badge(invoice.status)}`}>{invoice.status}</span></td></tr>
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
                      <td style={{ textAlign: 'right', fontWeight: 600 }}>${p.amount.toFixed(2)}</td>
                      <td><span className={`badge ${badge(p.status)}`}>{p.status}</span></td>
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
