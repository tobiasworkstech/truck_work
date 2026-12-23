import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useRef, useState } from 'react';
import { Invoice, invoicesApi } from '../api/invoices';
import {
  cents,
  failureText,
  money,
  newIdempotencyKey,
  paymentView,
  showSimulatedNote,
  SIMULATED_NOTE,
  singleFlight,
  submitPayment,
} from '../util/payment';
import { PayDialog } from './PayDialog';

// Shown only when the server says something about payments.
export function PaymentCard({ invoice }: { invoice: Invoice }) {
  const qc = useQueryClient();
  const once = useRef(singleFlight());
  // The open confirm step: the amount it shows and its key.
  const [confirm, setConfirm] = useState<{ amount: number; key: string; changed: boolean } | null>(null);
  const [message, setMessage] = useState<string | null>(null);

  const refresh = () =>
    Promise.all([
      qc.invalidateQueries({ queryKey: ['customer-invoice', invoice.id] }),
      qc.invalidateQueries({ queryKey: ['customer-invoices'] }),
    ]);

  const pay = useMutation({
    // Never queue a payment to be sent later.
    networkMode: 'always',
    mutationFn: ({ amount, key }: { amount: number; key: string }) =>
      submitPayment(
        invoice,
        () => invoicesApi.pay(invoice.id, cents(amount), key),
        () => invoicesApi.get(invoice.id),
      ),
    onSuccess: ({ record, message, amountChanged }) => {
      // Ask again with the new amount; only another click sends it.
      setConfirm(
        amountChanged && record ? { amount: record.amount, key: newIdempotencyKey(), changed: true } : null,
      );
      setMessage(message);
      if (record) qc.setQueryData(['customer-invoice', invoice.id], record);
      return refresh();
    },
  });

  const view = paymentView(invoice);
  if (view === 'none') return null;
  const canPay = Boolean(invoice.payable) && !invoice.on_hold && view !== 'processing' && view !== 'paid';
  const retry = view === 'failed' || view === 'returned';
  // Paid or started elsewhere: drop the open confirm step for good.
  if (confirm && !canPay) setConfirm(null);

  return (
    <div className="card">
      <h2>Payment</h2>
      <div role="status">
        {view === 'processing' && (
          <>
            <p className="pay-state">Payment processing</p>
            <p className="muted">Waiting for the bank. This page updates by itself.</p>
          </>
        )}
        {view === 'paid' && <p className="pay-state ok">Paid</p>}
        {/* An earlier failure must not read as the outcome of a request we lost track of. */}
        {retry && !message && (
          <>
            <p className="pay-state bad">{view === 'failed' ? 'Payment failed' : 'Payment returned'}</p>
            <p>{failureText(invoice.payment?.failure_code)}</p>
          </>
        )}
      </div>
      {message && view !== 'processing' && view !== 'paid' && (
        <div className="banner" role="alert">
          <p>{message}</p>
          <button type="button" className="secondary" onClick={() => refresh().then(() => setMessage(null))}>
            Check status
          </button>
        </div>
      )}
      {canPay && (
        <button
          type="button"
          disabled={pay.isPending}
          onClick={() => {
            setMessage(null);
            setConfirm({ amount: invoice.amount, key: newIdempotencyKey(), changed: false });
          }}
        >
          {pay.isPending ? 'Sending payment…' : retry && !message ? 'Try again' : `Pay ${money(invoice.amount)}`}
        </button>
      )}
      {showSimulatedNote(invoice) && <p className="muted sim-note">{SIMULATED_NOTE}</p>}
      {confirm && canPay && (
        <PayDialog
          key={confirm.key}
          amount={confirm.amount}
          changed={confirm.changed}
          subject={`invoice ${invoice.id.slice(0, 8)}`}
          sending={pay.isPending}
          onConfirm={() => once.current(() => pay.mutateAsync(confirm))}
          onClose={() => setConfirm(null)}
        />
      )}
    </div>
  );
}
