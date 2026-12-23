import { Link } from 'react-router-dom';

export function HeldNotice({ jobId }: { jobId: string | null }) {
  return (
    <div className="card">
      <h2>On hold</h2>
      <p className="pay-state">Nothing to pay right now</p>
      <p>
        You reported a problem with this delivery, so we have paused this invoice while we look into it. You can pay once
        we have answered; the amount may change.
      </p>
      {jobId && <Link to={`/jobs/${jobId}`}>See your report and our answer</Link>}
    </div>
  );
}
