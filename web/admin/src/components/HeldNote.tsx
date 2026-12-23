import { Link } from 'react-router-dom';

// A dispute holds an unpaid invoice. One already being paid, or paid, is only
// marked: nothing is held or undone.
export function HeldNote({ held, disputed }: { held?: boolean; disputed?: boolean }) {
  if (!held && !disputed) return null;
  return (
    <div className="payment-info">
      <span className="badge pending">{held ? 'Held' : 'Disputed'}</span>
      <span className="muted">
        The customer <Link to="/disputes">disputed the ticket</Link>.{held ? '' : ' The payment is not held.'}
      </span>
    </div>
  );
}
