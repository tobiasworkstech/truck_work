import { useEffect, useRef } from 'react';
import { money, SIMULATED_NOTE } from '../util/payment';

// The confirm step. A native modal dialog keeps focus inside and closes on
// Escape; focus starts on Cancel so a repeated Enter cannot pay.
export function PayDialog({
  amount,
  subject,
  sending,
  changed = false,
  onConfirm,
  onClose,
}: {
  amount: number;
  subject: string;
  sending: boolean;
  // The server refused the amount confirmed before; this is the new one.
  changed?: boolean;
  onConfirm: () => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);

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
        Pay <strong className="amount">{money(amount)}</strong> for {subject}?
      </p>
      <p className="muted">{SIMULATED_NOTE}</p>
      <div className="row">
        <button type="button" onClick={onConfirm} disabled={sending}>
          {sending ? 'Sending…' : `Pay ${money(amount)}`}
        </button>
        <button type="button" className="secondary" onClick={onClose} ref={cancel}>
          Cancel
        </button>
      </div>
    </dialog>
  );
}
