import { useQuery } from '@tanstack/react-query';
import { ApiError } from '../api/client';
import { Incident, incidentsApi } from '../api/incidents';
import { ErrorBox } from './ErrorBox';
import { IncidentItem } from './IncidentItem';

export function JobIncidents({
  jobId,
  live,
  driverName,
}: {
  jobId: string;
  live: boolean;
  driverName: (id: string) => string;
}) {
  const q = useQuery({
    queryKey: ['job', jobId, 'incidents'],
    queryFn: () => incidentsApi.forJob(jobId),
    refetchInterval: live ? 10_000 : false,
  });
  // An older server has no such route: show nothing rather than an error.
  if (q.error instanceof ApiError && q.error.status === 404) return null;
  return (
    <div className="card">
      <h2>Problems</h2>
      <ErrorBox error={q.error} />
      {q.isLoading ? (
        <p className="muted">Loading…</p>
      ) : (
        !(q.error && !q.data) && <IncidentList incidents={q.data ?? []} driverName={driverName} />
      )}
    </div>
  );
}

function IncidentList({ incidents, driverName }: { incidents: Incident[]; driverName: (id: string) => string }) {
  if (incidents.length === 0) return <p className="muted">No problems reported for this job.</p>;
  // Open ones first, newest first.
  const sorted = [...incidents].sort(
    (a, b) => Number(a.status !== 'open') - Number(b.status !== 'open') || b.created_at.localeCompare(a.created_at),
  );
  return (
    <div className="list">
      {sorted.map((i) => (
        <IncidentItem key={i.id} incident={i} driver={i.driver_id ? driverName(i.driver_id) : null} />
      ))}
    </div>
  );
}
