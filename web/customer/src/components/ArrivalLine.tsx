import { useQuery } from '@tanstack/react-query';
import { ApiError } from '../api/client';
import { trackingResource } from '../api/tracking';
import { arrivalText, Eta, isEnRoute } from '../util/eta';

const POLL_MS = 30_000;

export function ArrivalLine({ jobId, status }: { jobId: string; status: string }) {
  const enRoute = isEnRoute(status);
  const q = useQuery({
    // The status in the key drops the pickup estimate once the leg changes.
    queryKey: ['customer-eta', jobId, status],
    queryFn: () => trackingResource.eta(jobId),
    enabled: enRoute,
    refetchInterval: enRoute ? POLL_MS : false,
    retry: false,
  });
  if (!enRoute) return null;
  return <ArrivalView eta={q.data} error={q.error} loading={q.isLoading} now={Date.now()} />;
}

export function ArrivalView({
  eta,
  error,
  loading,
  now,
}: {
  eta: Eta | undefined;
  error: unknown;
  loading: boolean;
  now: number;
}) {
  // 404 means there is nothing to show; it also overrides an earlier answer.
  if (error instanceof ApiError && error.status === 404) return null;
  if (loading) return <p className="arrival muted">Checking arrival time…</p>;
  const line = eta ? arrivalText(eta, now) : null;
  // A failed refresh keeps the last answer on screen.
  if (!line) return error ? <p className="arrival muted">Arrival time is unavailable right now.</p> : null;
  return (
    <p className={`arrival${line.stale ? ' stale' : ''}`} role="status">
      {line.text}
    </p>
  );
}
