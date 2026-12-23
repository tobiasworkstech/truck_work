import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { expensesApi } from '../api/expenses';
import type { Payout } from '../api/payouts';
import { formatCents, payoutTotalCents } from '../util/money';
import { ErrorBox } from './ErrorBox';

// Expenses and the total under a payout's amount. Renders nothing for a payout
// without expenses.
export function PayoutExpenses({ payout: p }: { payout: Payout }) {
  const [open, setOpen] = useState(false);
  const lines = useQuery({
    queryKey: ['expenses', 'payout', p.id],
    queryFn: async () => {
      const { expenses } = await expensesApi.list({ status: 'approved', jobId: p.job_id ?? undefined, limit: 100 });
      return expenses.filter((e) => e.payout_id === p.id);
    },
    enabled: open,
  });
  if (!p.expenses_cents) return null;
  return (
    <div className="expense-total">
      <div className="muted">Expenses {formatCents(p.expenses_cents)}</div>
      <div>Total {formatCents(payoutTotalCents(p))}</div>
      <button type="button" className="secondary small" aria-expanded={open} onClick={() => setOpen(!open)}>
        {open ? 'Hide expenses' : 'Show expenses'}
      </button>
      {open && (
        <>
          <ErrorBox error={lines.error} />
          {lines.isLoading && <div className="muted">Loading…</div>}
          {lines.data?.length === 0 && <div className="muted">No expense lines found.</div>}
          {lines.data?.map((e) => (
            <div key={e.id} className="muted">
              <span className="capitalize">{e.kind}</span> {formatCents(e.amount_cents)}
            </div>
          ))}
        </>
      )}
    </div>
  );
}
