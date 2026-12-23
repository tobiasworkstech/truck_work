import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Link } from 'react-router-dom';
import { Expense, expensesApi } from '../api/expenses';
import { formatCents } from '../util/money';
import { MAX_REASON_LENGTH } from '../util/reasons';
import { AuthedImage } from './AuthedImage';
import { ErrorBox } from './ErrorBox';
import { Modal } from './Modal';

export function ExpenseItem({ expense: e, driver }: { expense: Expense; driver: string }) {
  const qc = useQueryClient();
  const [dialog, setDialog] = useState<'receipt' | 'reject' | null>(null);
  const [note, setNote] = useState('');
  const close = () => setDialog(null);
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['expenses'] });
    qc.invalidateQueries({ queryKey: ['payouts'] });
  };
  const approve = useMutation({ mutationFn: () => expensesApi.approve(e.id), onSettled: refresh });
  const reject = useMutation({
    mutationFn: () => expensesApi.reject(e.id, note.trim()),
    onSuccess: close,
    onSettled: refresh,
  });
  const amount = formatCents(e.amount_cents);
  const busy = approve.isPending || reject.isPending;

  return (
    <div className="list-item">
      <div className="top">
        <span className="title">
          {amount} <span className="capitalize">{e.kind}</span>
        </span>
        <span className={`badge ${e.status === 'submitted' ? 'pending' : e.status}`}>{e.status}</span>
      </div>
      <div className="sub">
        {driver} · <Link to={`/jobs/${e.job_id}`}>job {e.job_id.slice(0, 8)}</Link> ·{' '}
        {new Date(e.created_at).toLocaleString()}
      </div>
      {e.note && <div className="pre wrap">{e.note}</div>}
      {e.decision_note && <div className="sub pre wrap">Decision note: {e.decision_note}</div>}
      <ErrorBox error={approve.error} />
      <div className="row">
        {e.has_receipt ? (
          <button type="button" className="secondary small" onClick={() => setDialog('receipt')}>
            View receipt
          </button>
        ) : (
          <span className="muted" style={{ fontSize: 12 }}>
            No receipt
          </span>
        )}
        {e.status === 'submitted' && (
          <>
            <button
              type="button"
              className="small"
              disabled={busy}
              onClick={() => {
                if (window.confirm(`Approve ${amount} ${e.kind} expense for ${driver}?`)) approve.mutate();
              }}
            >
              {approve.isPending ? 'Approving…' : 'Approve'}
            </button>
            <button type="button" className="secondary small" disabled={busy} onClick={() => setDialog('reject')}>
              Reject
            </button>
          </>
        )}
      </div>
      {dialog === 'receipt' && (
        <Modal title={`Receipt, ${amount} ${e.kind}`} onClose={close}>
          <AuthedImage className="receipt" url={expensesApi.receiptPath(e.id)} alt={`Receipt for ${amount} ${e.kind}`} />
          <div className="row">
            <button type="button" className="secondary" onClick={close} autoFocus>
              Close
            </button>
          </div>
        </Modal>
      )}
      {dialog === 'reject' && (
        <Modal title={`Reject ${amount} ${e.kind}`} onClose={close}>
          <form
            onSubmit={(ev) => {
              ev.preventDefault();
              if (note.trim() && !reject.isPending) reject.mutate();
            }}
          >
            <ErrorBox error={reject.error} />
            <div className="form-row">
              <label htmlFor="reject-note">Reason, shown to the driver (required)</label>
              <textarea
                id="reject-note"
                rows={3}
                required
                autoFocus
                maxLength={MAX_REASON_LENGTH}
                value={note}
                onChange={(ev) => setNote(ev.target.value)}
              />
            </div>
            <div className="row">
              <button type="submit" className="danger" disabled={!note.trim() || reject.isPending}>
                {reject.isPending ? 'Rejecting…' : 'Reject expense'}
              </button>
              <button type="button" className="secondary" onClick={close}>
                Cancel
              </button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  );
}
