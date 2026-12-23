import { useQuery } from '@tanstack/react-query';
import { ticketsResource } from '../api/tickets';
import { countBadge } from '../util/incidents';

// Disputed tickets waiting for an answer, for the nav badge.
export function useOpenDisputes(): string | null {
  const q = useQuery({
    queryKey: ['tickets', 'disputed', 'count'],
    queryFn: () => ticketsResource.disputed(),
    refetchInterval: 10_000,
  });
  const n = q.data?.tickets.length ?? 0;
  return countBadge(n, Boolean(q.data?.next_cursor));
}
