import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { driversApi } from '../api/dispatch';
import { expensesApi } from '../api/expenses';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { ExpenseItem } from '../components/ExpenseItem';
import { LoadMore } from '../components/LoadMore';

const REFRESH_MS = 10_000;

export function Expenses() {
  const [status, setStatus] = useState('submitted');
  const q = useInfiniteQuery({
    queryKey: ['expenses', 'page', status],
    queryFn: ({ pageParam }) => expensesApi.list({ status, cursor: pageParam, limit: 50 }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor,
    refetchInterval: REFRESH_MS,
  });
  const { data: drivers } = useQuery({ queryKey: ['drivers'], queryFn: () => driversApi.list() });
  const expenses = q.data?.pages.flatMap((p) => p.expenses) ?? [];

  return (
    <div className="card">
      <div className="card-head">
        <h2>Expenses</h2>
        <label className="inline-field">
          Show
          <select value={status} onChange={(e) => setStatus(e.target.value)}>
            <option value="submitted">Waiting for a decision</option>
            <option value="approved">Approved</option>
            <option value="rejected">Rejected</option>
            <option value="">All</option>
          </select>
        </label>
        <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={q.dataUpdatedAt} />
      </div>
      <ErrorBox error={q.error} />
      {q.isLoading ? (
        <p className="muted">Loading…</p>
      ) : expenses.length === 0 ? (
        !q.error && (
          <div className="empty">{status === 'submitted' ? 'No expenses are waiting.' : 'No expenses to show.'}</div>
        )
      ) : (
        <div className="list">
          {expenses.map((e) => (
            <ExpenseItem
              key={e.id}
              expense={e}
              driver={drivers?.find((d) => d.id === e.driver_id)?.name ?? e.driver_id.slice(0, 8)}
            />
          ))}
        </div>
      )}
      <LoadMore
        shown={expenses.length}
        hasMore={Boolean(q.hasNextPage)}
        isLoading={q.isFetchingNextPage}
        onMore={() => q.fetchNextPage()}
      />
    </div>
  );
}
