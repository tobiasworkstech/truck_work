import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import { AssignResult, jobsApi } from '../api/dispatch';
import { choiceLabel, choiceWarning, DriverChoice } from '../util/drivers';
import { reassignReasonError } from '../util/reassign';
import { MAX_REASON_LENGTH } from '../util/reasons';
import { ErrorBox } from './ErrorBox';

// A native modal dialog: it keeps focus inside and closes on Escape.
export function ReassignDialog({
  jobId,
  choices,
  currentDriver,
  onClose,
  onDone,
}: {
  jobId: string;
  choices: DriverChoice[];
  currentDriver: string;
  onClose: () => void;
  onDone: (result: AssignResult) => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const qc = useQueryClient();
  const [driverId, setDriverId] = useState('');
  const [reason, setReason] = useState('');
  const reasonError = reassignReasonError(reason);
  const warning = choiceWarning(choices.find((c) => c.id === driverId));

  useEffect(() => {
    const dialog = ref.current;
    if (dialog && !dialog.open) dialog.showModal();
    return () => dialog?.close();
  }, []);

  const reassign = useMutation({
    mutationFn: () => jobsApi.reassign(jobId, driverId, reason.trim()),
    onSuccess: (result) => {
      onDone(result);
      onClose();
    },
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['job', jobId] });
      qc.invalidateQueries({ queryKey: ['jobs'] });
    },
  });

  return (
    <dialog
      ref={ref}
      className="dialog"
      aria-labelledby="reassign-title"
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (driverId && !reasonError && !reassign.isPending) reassign.mutate();
        }}
      >
        <h2 id="reassign-title">Reassign job</h2>
        <p className="muted">
          {currentDriver} loses access to the job, and the new driver gets an offer.
        </p>
        <ErrorBox error={reassign.error} />
        <div className="form-row">
          <label htmlFor="reassign-driver">New driver</label>
          <select id="reassign-driver" value={driverId} onChange={(e) => setDriverId(e.target.value)} autoFocus>
            <option value="">Choose driver…</option>
            {choices.map((c) => (
              <option key={c.id} value={c.id}>
                {choiceLabel(c)}
              </option>
            ))}
          </select>
        </div>
        <div role="status">{warning && <div className="banner">{warning}</div>}</div>
        <div className="form-row">
          <label htmlFor="reassign-reason">Reason (required)</label>
          <textarea
            id="reassign-reason"
            rows={3}
            required
            maxLength={MAX_REASON_LENGTH}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </div>
        <div className="row">
          <button type="submit" disabled={!driverId || reasonError !== null || reassign.isPending}>
            {reassign.isPending ? 'Reassigning…' : 'Reassign'}
          </button>
          <button type="button" className="secondary" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </dialog>
  );
}
