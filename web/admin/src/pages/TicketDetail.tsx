import { useState, useRef } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useParams } from 'react-router-dom';
import { ticketsResource } from '../api/tickets';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { StatusBadge } from '../components/StatusBadge';
import { AuthedImage } from '../components/AuthedImage';
import { TicketReview } from '../components/TicketReview';

const REFRESH_MS = 8000;

export function TicketDetail() {
  const { id = '' } = useParams();
  const qc = useQueryClient();
  const fileInput = useRef<HTMLInputElement>(null);

  const ticket = useQuery({
    queryKey: ['ticket', id],
    queryFn: () => ticketsResource.get(id),
    enabled: !!id,
    refetchInterval: REFRESH_MS,
  });

  const [notes, setNotes] = useState('');

  const upload = useMutation({
    mutationFn: (file: File) => ticketsResource.uploadPhoto(id, file),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['ticket', id] });
      qc.invalidateQueries({ queryKey: ['tickets'] });
      if (fileInput.current) fileInput.current.value = '';
    },
  });

  const complete = useMutation({
    mutationFn: () => ticketsResource.complete(id, notes),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['ticket', id] });
      qc.invalidateQueries({ queryKey: ['tickets'] });
      setNotes('');
    },
  });

  if (ticket.isLoading) return <p className="muted">Loading…</p>;
  // A failed refresh keeps the ticket, and anything half typed, on screen.
  if (ticket.error && !ticket.data) return <ErrorBox error={ticket.error} />;
  if (!ticket.data) return null;

  const t = ticket.data.ticket;
  const urls = ticket.data.photo_urls;


  return (
    <>
      <div className="card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 8, gap: 10, flexWrap: 'wrap' }}>
          <h2 style={{ margin: 0 }}>Ticket {t.id.slice(0, 8)}…</h2>
          <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={ticket.dataUpdatedAt} />
        </div>
        <p>
          <Link to="/tickets">← Back to tickets</Link>
        </p>
        <table>
          <tbody>
            <tr>
              <th style={{ width: 160 }}>Status</th>
              <td>
                <StatusBadge status={t.status} />
              </td>
            </tr>
            <tr>
              <th>Job</th>
              <td>
                <Link to={`/jobs/${t.job_id}`}>
                  <code>{t.job_id}</code>
                </Link>
              </td>
            </tr>
            <tr>
              <th>Driver</th>
              <td>
                <code>{t.driver_id}</code>
              </td>
            </tr>
            <tr>
              <th>Notes</th>
              <td>{t.notes || <span className="muted">—</span>}</td>
            </tr>
            <tr>
              <th>Photos</th>
              <td>{t.photo_keys.length}</td>
            </tr>
            <tr>
              <th>Route</th>
              <td>
                {t.route_distance_meters != null && t.route_duration_seconds != null ? (
                  <>
                    {formatDistance(t.route_distance_meters)} · {formatDuration(t.route_duration_seconds)}
                    {t.route_source && (
                      <span className="muted"> via {t.route_source.toUpperCase()}</span>
                    )}
                  </>
                ) : (
                  <span className="muted">Not estimated</span>
                )}
              </td>
            </tr>
            {t.route_computed_at && (
              <tr>
                <th>Route computed</th>
                <td className="muted">{new Date(t.route_computed_at).toLocaleString()}</td>
              </tr>
            )}
            <tr>
              <th>Created</th>
              <td className="muted">{new Date(t.created_at).toLocaleString()}</td>
            </tr>
            {t.completed_at && (
              <tr>
                <th>Completed</th>
                <td className="muted">
                  {new Date(t.completed_at).toLocaleString()}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {t.review_status && t.review_status !== 'none' && (
        <div className="card">
          <h2>Customer review</h2>
          <TicketReview ticket={t} />
        </div>
      )}

      {urls.length > 0 && (
        <div className="card">
          <h2>Photos ({urls.length})</h2>
          <div className="thumbs">
            {urls.map((u, i) => (
              <AuthedImage
                key={i}
                url={u}
                alt={`Ticket photo ${i + 1}`}
                style={{ width: 120, height: 90, objectFit: 'cover', borderRadius: 8, border: '1px solid var(--border)', cursor: 'pointer' }}
                onClick={(resolved) => window.open(resolved, '_blank', 'noopener,noreferrer')}
              />
            ))}
          </div>
        </div>
      )}

      <div className="card">
        <h2>Upload photo</h2>
        <ErrorBox error={upload.error} />
        <input
          ref={fileInput}
          type="file"
          accept="image/*"
          onChange={(e) => {
            const file = e.target.files?.[0];
            if (file) upload.mutate(file);
          }}
          disabled={upload.isPending || t.status === 'completed'}
        />
        {t.status === 'completed' && (
          <p className="muted" style={{ fontSize: 12, marginTop: 8 }}>
            Ticket is completed; uploads disabled.
          </p>
        )}
      </div>

      {t.status !== 'completed' && (
        <div className="card">
          <h2>Complete ticket</h2>
          <ErrorBox error={complete.error} />
          <div className="form-row">
            <label>Notes</label>
            <textarea
              rows={3}
              value={notes}
              onChange={(e) => setNotes(e.target.value)}
              placeholder="Optional notes"
            />
          </div>
          <button
            disabled={complete.isPending}
            onClick={() => complete.mutate()}
          >
            {complete.isPending ? 'Completing…' : 'Mark as completed'}
          </button>
        </div>
      )}
    </>
  );
}

function formatDistance(meters: number) {
  const miles = meters / 1609.344;
  const km = meters / 1000;
  return `${miles.toFixed(1)} mi / ${km.toFixed(1)} km`;
}

function formatDuration(seconds: number) {
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `${minutes} min`;
  const hours = Math.floor(minutes / 60);
  const remaining = minutes % 60;
  return remaining ? `${hours} hr ${remaining} min` : `${hours} hr`;
}
