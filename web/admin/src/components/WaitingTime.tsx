import { useQuery } from '@tanstack/react-query';
import { ApiError } from '../api/client';
import { Detention, jobsApi } from '../api/dispatch';
import { centsText, minutesText } from '../util/detention';
import { ErrorBox } from './ErrorBox';

export function WaitingTime({ jobId, atPickup }: { jobId: string; atPickup: boolean }) {
  const q = useQuery({
    // The flag refetches as soon as the truck arrives or leaves.
    queryKey: ['job', jobId, 'detention', atPickup],
    queryFn: () => jobsApi.detention(jobId),
    placeholderData: (previous) => previous,
    refetchInterval: atPickup ? 30_000 : false,
  });
  if (q.error instanceof ApiError && q.error.status === 404) return null;
  return (
    <div className="card">
      <h2>Waiting time</h2>
      <ErrorBox error={q.error} />
      {q.isLoading ? <p className="muted">Loading…</p> : q.data && <WaitingSummary data={q.data} />}
    </div>
  );
}

export function WaitingSummary({ data: d }: { data: Detention }) {
  if (!d.on_site_minutes && !d.running) return <p className="muted">No waiting time yet.</p>;
  return (
    <dl className="facts">
      <dt>Time on site</dt>
      <dd>
        {minutesText(d.on_site_minutes)}
        {d.running ? ' so far' : ''}
      </dd>
      <dt>Free time</dt>
      <dd>{minutesText(d.free_minutes)}</dd>
      <dt>Billable</dt>
      <dd>{minutesText(d.billable_minutes)}</dd>
      <dt>Customer charge</dt>
      <dd>{centsText(d.customer_cents)}</dd>
      <dt>Driver pay</dt>
      <dd>{centsText(d.driver_cents)}</dd>
    </dl>
  );
}
