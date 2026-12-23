import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Link } from 'react-router-dom';
import { Incident, incidentsApi } from '../api/incidents';
import { incidentKindLabel } from '../util/incidents';
import { MAX_REASON_LENGTH } from '../util/reasons';
import { AuthedImage } from './AuthedImage';
import { ErrorBox } from './ErrorBox';

export function IncidentItem({
  incident: i,
  driver,
  showJob = false,
}: {
  incident: Incident;
  driver: string | null;
  showJob?: boolean;
}) {
  const qc = useQueryClient();
  const [note, setNote] = useState('');
  const resolve = useMutation({
    mutationFn: () => incidentsApi.resolve(i.id, note.trim() || undefined),
    // Also after a failure: someone else may have resolved it.
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['incidents'] });
      qc.invalidateQueries({ queryKey: ['job', i.job_id] });
    },
  });
  const kind = incidentKindLabel(i.kind);

  return (
    <div className="list-item">
      <div className="top">
        <span className="title">{kind}</span>
        <span className={`badge ${i.status === 'open' ? 'pending' : 'completed'}`}>{i.status}</span>
      </div>
      <div className="sub">
        {new Date(i.created_at).toLocaleString()}
        {driver ? ` · ${driver}` : ''}
      </div>
      {showJob && (
        <div>
          <Link to={`/jobs/${i.job_id}`}>Open job {i.job_id.slice(0, 8)} →</Link>
        </div>
      )}
      {i.note && <div className="pre wrap">{i.note}</div>}
      {i.has_photo && (
        <AuthedImage
          className="incident-photo"
          url={incidentsApi.photoPath(i.id)}
          alt={`Photo for ${kind.toLowerCase()} report`}
        />
      )}
      {i.status === 'resolved' ? (
        <div className="sub pre wrap">
          Resolved{i.resolved_at ? ` ${new Date(i.resolved_at).toLocaleString()}` : ''}
          {i.resolved_note ? `: ${i.resolved_note}` : ''}
        </div>
      ) : (
        <>
          <ErrorBox error={resolve.error} />
          <div className="row">
            <label className="inline-field grow">
              Resolution note (optional)
              <input maxLength={MAX_REASON_LENGTH} value={note} onChange={(e) => setNote(e.target.value)} />
            </label>
            <button type="button" disabled={resolve.isPending} onClick={() => resolve.mutate()}>
              {resolve.isPending ? 'Resolving…' : 'Resolve'}
            </button>
          </div>
        </>
      )}
    </div>
  );
}
