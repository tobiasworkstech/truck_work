import { useQuery } from '@tanstack/react-query';
import { incidentsApi } from '../api/incidents';
import { countBadge } from '../util/incidents';

// Number of unresolved problems, for the nav badge. No badge while unknown.
export function useOpenProblems(): string | null {
  const q = useQuery({
    queryKey: ['incidents', 'open-count'],
    queryFn: () => incidentsApi.open({ limit: 100 }),
    refetchInterval: 10_000,
  });
  return countBadge(q.data?.incidents.length ?? 0, Boolean(q.data?.next_cursor));
}
