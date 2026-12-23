import { useState } from 'react';
import { failureText, Payable, paymentView, stateText } from '../util/payment';
import { AttemptsDialog } from './AttemptsDialog';

// Payment state, reason and the attempts list under a record's status. Renders
// nothing until a payment exists.
export function PaymentInfo({ resource, record }: { resource: 'invoices' | 'payouts'; record: Payable & { id: string } }) {
  const [open, setOpen] = useState(false);
  const p = record.payment;
  if (!p) return null;
  const view = paymentView(record);
  const bad = view === 'failed' || view === 'returned';
  return (
    <div className="payment-info">
      <span className={bad ? 'bad' : 'muted'}>
        {stateText(p.state)}
        {bad ? `: ${failureText(p.failure_code)}` : ''}
      </span>
      <button type="button" className="secondary small" onClick={() => setOpen(true)}>
        Attempts
      </button>
      {open && <AttemptsDialog resource={resource} id={record.id} onClose={() => setOpen(false)} />}
    </div>
  );
}
