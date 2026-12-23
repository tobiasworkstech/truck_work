import { useEffect, useRef } from 'react';
import { formatCents, toCents } from '../util/money';
import { SIMULATED_NOTE } from '../util/payment';

// The confirm step. A native modal dialog keeps focus inside and closes on
// Escape; focus starts on Cancel so a repeated Enter cannot pay.
export function PayDialog({
  amount,
  subject,
  sending,
  changed = false,
  expensesCents,
  onConfirm,
  onClose,
}: {
  // Everything that will be transferred, expenses included.
  amount: number;
  expensesCents?: number | null;
  subject: string;
  sending: boolean;
  // The server refused the amount confirmed before; this is the new one.
  changed?: boolean;
  onConfirm: () => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);

  const total = formatCents(toCents(amount));

  useEffect(() => {
    const dialog = ref.current;
    if (dialog && !dialog.open) dialog.showModal();
    cancel.current?.focus();
    return () => dialog?.close();
  }, []);

  return (
    <dialog
      ref={ref}
      className="dialog"
      aria-labelledby="pay-title"
      aria-describedby="pay-text"
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
    >
      <h2 id="pay-title">Confirm payment</h2>
      {changed && (
        <div className="banner" role="alert">
          The amount changed. Nothing was paid. Check the new amount and confirm again.
        </div>
      )}
      <p id="pay-text">
        Pay <strong>{total}</strong> {subject}?
      </p>
      {Boolean(expensesCents) && (
        <p className="muted">
          Amount {formatCents(toCents(amount) - expensesCents!)} plus expenses {formatCents(expensesCents)}.
        </p>
      )}
      <p className="muted">{SIMULATED_NOTE}</p>
      <div className="row">
        <button type="button" onClick={onConfirm} disabled={sending}>
          {sending ? 'Sending…' : `Pay ${total}`}
        </button>
        <button type="button" className="secondary" onClick={onClose} ref={cancel}>
          Cancel
        </button>
      </div>
    </dialog>
  );
}
