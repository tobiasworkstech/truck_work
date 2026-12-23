import { useQuery } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { invoiceResource } from '../api/invoices';
import { payoutResource } from '../api/payouts';
import { failureText, Payment, PROCESSING_REFRESH_MS, SIMULATED_NOTE, stateText } from '../util/payment';
import { ErrorBox } from './ErrorBox';

export function AttemptsDialog({
  resource,
  id,
  onClose,
}: {
  resource: 'invoices' | 'payouts';
  id: string;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const api = resource === 'invoices' ? invoiceResource : payoutResource;
  const q = useQuery({
    queryKey: [resource, 'attempts', id],
    queryFn: () => api.attempts(id),
    refetchInterval: (query) =>
      query.state.data?.some((a) => a.state === 'processing') ? PROCESSING_REFRESH_MS : false,
    staleTime: 0,
  });

  useEffect(() => {
    const dialog = ref.current;
    if (dialog && !dialog.open) dialog.showModal();
    return () => dialog?.close();
  }, []);

  return (
    <dialog
      ref={ref}
      className="dialog"
      aria-labelledby="attempts-title"
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
    >
      <h2 id="attempts-title">Payment attempts</h2>
      <ErrorBox error={q.error} />
      {q.isLoading ? <p className="muted">Loading…</p> : q.data && <AttemptList attempts={q.data} />}
      {q.data?.some((a) => a.simulated) && <p className="muted">{SIMULATED_NOTE}</p>}
      <button type="button" className="secondary" onClick={onClose}>
        Close
      </button>
    </dialog>
  );
}

// Newest first, as the server sends them.
export function AttemptList({ attempts }: { attempts: Payment[] }) {
  if (attempts.length === 0) return <p className="muted">No attempts yet.</p>;
  return (
    <ol className="timeline attempts">
      {attempts.map((a) => (
        <li key={a.created_at}>
          <strong>{stateText(a.state)}</strong>
          {a.failure_code && <span>{failureText(a.failure_code)}</span>}
          <span className="muted">
            Started {new Date(a.created_at).toLocaleString()} · updated {new Date(a.updated_at).toLocaleString()}
          </span>
        </li>
      ))}
    </ol>
  );
}
