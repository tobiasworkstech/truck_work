import { useState } from 'react';
import { OUTCOMES, Ticket } from '../api/tickets';
import { ResolveDialog } from './ResolveDialog';

const when = (at: string | null | undefined) => (at ? new Date(at).toLocaleString() : '');

// What the customer said about a completed ticket, and the answer. Renders
// nothing until they have said something.
export function TicketReview({ ticket }: { ticket: Ticket }) {
  const [resolving, setResolving] = useState(false);
  const status = ticket.review_status;
  const outcome = OUTCOMES.find((o) => o.value === ticket.resolved_outcome);
  if (!status || status === 'none') return null;
  return (
    <div className="review">
      <span className={`badge ${status === 'disputed' ? 'pending' : 'completed'}`}>{status}</span>
      {status === 'confirmed' && <p className="muted">The customer confirmed this ticket.</p>}
      {ticket.dispute_reason && (
        <p className="pre wrap">
          <span className="muted">Customer reported {when(ticket.disputed_at)}:</span>
          {'\n'}
          {ticket.dispute_reason}
        </p>
      )}
      {ticket.resolved_note && (
        <p className="pre wrap">
          <span className="muted">Answered {when(ticket.resolved_at)}{outcome ? `, ${outcome.label.toLowerCase()}` : ''}:</span>
          {'\n'}
          {ticket.resolved_note}
        </p>
      )}
      {status === 'disputed' && (
        <button type="button" onClick={() => setResolving(true)}>
          Resolve
        </button>
      )}
      {resolving && <ResolveDialog ticket={ticket} onClose={() => setResolving(false)} />}
    </div>
  );
}
