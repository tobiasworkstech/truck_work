import { useQuery } from '@tanstack/react-query';
import { expensesApi } from '../api/expenses';
import { countBadge } from '../util/incidents';

// Expenses waiting for a decision, for the nav badge.
export function usePendingExpenses(): string | null {
  const q = useQuery({
    queryKey: ['expenses', 'submitted-count'],
    queryFn: () => expensesApi.list({ status: 'submitted', limit: 100 }),
    refetchInterval: 10_000,
    retry: false,
  });
  return countBadge(q.data?.expenses.length ?? 0, Boolean(q.data?.next_cursor));
}
