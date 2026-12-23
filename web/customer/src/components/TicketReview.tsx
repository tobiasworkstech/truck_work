import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import { ApiError } from '../api/client';
import { MAX_DISPUTE_LENGTH, Ticket, ticketReviewApi } from '../api/tickets';
import { ErrorBox } from './ErrorBox';

const REFRESH_MS = 10_000;

// Confirm or dispute the delivery ticket of a completed job.
export function TicketReview({ jobId }: { jobId: string }) {
  const qc = useQueryClient();
  const queryKey = ['customer-ticket', jobId];
  const q = useQuery({
    queryKey,
    queryFn: () => {
      const known = qc.getQueryData<Ticket | null>(queryKey);
      return known ? ticketReviewApi.get(known.id) : ticketReviewApi.forJob(jobId);
    },
    // Confirmed and answered tickets do not change again.
    refetchInterval: (query) => {
      const review = query.state.data?.review_status;
      return review === 'confirmed' || review === 'resolved' ? false : REFRESH_MS;
    },
  });
  const settled = () =>
    Promise.all([
      qc.invalidateQueries({ queryKey }),
      // A dispute holds the invoice, and confirming settles the question.
      qc.invalidateQueries({ queryKey: ['customer-invoices'] }),
      qc.invalidateQueries({ queryKey: ['customer-invoice'] }),
    ]);
  const confirm = useMutation({ mutationFn: ticketReviewApi.confirm, onSettled: settled });
  const dispute = useMutation({
    mutationFn: ({ id, reason }: { id: string; reason: string }) => ticketReviewApi.dispute(id, reason),
    onSettled: settled,
  });

  const ticket = q.data;
  if (q.isLoading) return <p className="muted">Loading delivery ticket…</p>;
  if (q.error && !ticket) return <ErrorBox error={q.error} />;
  if (!ticket || ticket.status !== 'completed' || !ticket.review_status) return null;

  const failed = confirm.error ?? dispute.error;
  return (
    <div className="card">
      <h2>Delivery ticket</h2>
      {failed instanceof ApiError && failed.status === 409 ? (
        <div className="banner" role="alert">
          This ticket has changed since you opened it. Check what it says now.
        </div>
      ) : (
        <ErrorBox error={failed} />
      )}
      <ReviewView
        ticket={ticket}
        busy={confirm.isPending || dispute.isPending}
        onConfirm={() => {
          if (window.confirm('Confirm this delivery? You cannot report a problem with it afterwards.')) {
            dispute.reset();
            confirm.mutate(ticket.id);
          }
        }}
        onDispute={(reason) => {
          confirm.reset();
          dispute.mutate({ id: ticket.id, reason });
        }}
      />
    </div>
  );
}

const when = (at: string | null | undefined) => (at ? ` on ${new Date(at).toLocaleString()}` : '');

const OUTCOME_TEXT: Record<string, string> = {
  upheld: 'We agreed with you.',
  adjusted: 'We made a change.',
  declined: 'We checked, and nothing changes.',
};

export function ReviewView({
  ticket,
  busy,
  onConfirm,
  onDispute,
}: {
  ticket: Ticket;
  busy: boolean;
  onConfirm: () => void;
  onDispute: (reason: string) => void;
}) {
  const [reporting, setReporting] = useState(false);
  const [reason, setReason] = useState('');
  const field = useRef<HTMLTextAreaElement>(null);
  const opener = useRef<HTMLButtonElement>(null);
  const wasReporting = useRef(false);
  useEffect(() => {
    if (reporting) field.current?.focus();
    else if (wasReporting.current) opener.current?.focus();
    wasReporting.current = reporting;
  }, [reporting]);
  const status = ticket.review_status;

  if (status === 'confirmed') return <p className="pay-state ok">You confirmed this delivery</p>;
  if (status === 'disputed' || status === 'resolved') {
    return (
      <>
        <p className="pay-state">{status === 'disputed' ? 'Problem reported' : 'Answered'}</p>
        {ticket.dispute_reason && (
          <p className="pre wrap">
            <span className="muted">You wrote{when(ticket.disputed_at)}:</span>
            {'\n'}
            {ticket.dispute_reason}
          </p>
        )}
        {status === 'disputed' && <p className="muted">We have not answered yet. The answer will show here.</p>}
        {status === 'resolved' && OUTCOME_TEXT[ticket.resolved_outcome ?? ''] && (
          <p>
            <strong>{OUTCOME_TEXT[ticket.resolved_outcome ?? '']}</strong>
          </p>
        )}
        {status === 'resolved' && ticket.resolved_note && (
          <p className="pre wrap">
            <span className="muted">Our answer{when(ticket.resolved_at)}:</span>
            {'\n'}
            {ticket.resolved_note}
          </p>
        )}
      </>
    );
  }
  if (status !== 'none') return null;

  if (!reporting) {
    return (
      <>
        <p>Was this delivery right?</p>
        <div className="row">
          <button type="button" disabled={busy} onClick={onConfirm}>
            Confirm
          </button>
          <button type="button" className="secondary" disabled={busy} ref={opener} onClick={() => setReporting(true)}>
            Report a problem
          </button>
        </div>
      </>
    );
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (reason.trim() && !busy) onDispute(reason.trim());
      }}
    >
      <div className="field">
        <label htmlFor="dispute-reason">What is wrong?</label>
        <textarea
          id="dispute-reason"
          ref={field}
          rows={4}
          required
          maxLength={MAX_DISPUTE_LENGTH}
          value={reason}
          onChange={(e) => setReason(e.target.value)}
        />
        <span className="muted">
          {reason.length}/{MAX_DISPUTE_LENGTH}
        </span>
      </div>
      <div className="row">
        <button type="submit" disabled={!reason.trim() || busy}>
          {busy ? 'Sending…' : 'Send report'}
        </button>
        <button type="button" className="secondary" onClick={() => setReporting(false)}>
          Cancel
        </button>
      </div>
    </form>
  );
}
