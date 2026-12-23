import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { DisputeOutcome, OUTCOMES, Ticket, ticketsResource } from '../api/tickets';
import { MAX_REASON_LENGTH } from '../util/reasons';
import { ErrorBox } from './ErrorBox';
import { Modal } from './Modal';

export function ResolveDialog({ ticket, onClose }: { ticket: Ticket; onClose: () => void }) {
  const qc = useQueryClient();
  const [note, setNote] = useState('');
  const [outcome, setOutcome] = useState<DisputeOutcome | ''>('');
  const resolve = useMutation({
    mutationFn: () => ticketsResource.resolve(ticket.id, note.trim(), outcome as DisputeOutcome),
    onSuccess: onClose,
    // Also after a failure: someone else may have resolved it.
    onSettled: () => {
      for (const queryKey of [['tickets'], ['ticket'], ['invoices']]) qc.invalidateQueries({ queryKey });
    },
  });
  const ready = note.trim() !== '' && outcome !== '' && !resolve.isPending;

  return (
    <Modal title="Resolve dispute" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) resolve.mutate();
        }}
      >
        <ErrorBox error={resolve.error} />
        <fieldset className="choices">
          <legend>Outcome</legend>
          {OUTCOMES.map(({ value, label, help }) => (
            <label key={value}>
              <input
                type="radio"
                name="outcome"
                value={value}
                checked={outcome === value}
                onChange={() => setOutcome(value)}
              />
              <span>
                <strong>{label}</strong> <span className="muted">{help}</span>
              </span>
            </label>
          ))}
        </fieldset>
        <div className="form-row">
          <label htmlFor="resolve-note">Answer to the customer (required)</label>
          <textarea
            id="resolve-note"
            rows={4}
            required
            maxLength={MAX_REASON_LENGTH}
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
        </div>
        <p className="muted">Resolving releases the hold on the invoice. Change its amount afterwards if needed.</p>
        <div className="row">
          <button type="submit" disabled={!ready}>
            {resolve.isPending ? 'Resolving…' : 'Resolve'}
          </button>
          <button type="button" className="secondary" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
