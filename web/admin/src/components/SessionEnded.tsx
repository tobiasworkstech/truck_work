import { loginRedirect } from '../auth/session';

// Shown instead of the page once the server has ended the session, so nothing
// keeps polling and no stale data stays on screen.
export function SessionEnded() {
  return (
    <div className="card" role="alert" style={{ maxWidth: 400, margin: '40px auto' }}>
      <h2>Your session has ended</h2>
      <p className="muted" style={{ marginTop: 0 }}>
        Sign in again to carry on where you were.
      </p>
      <button onClick={() => loginRedirect()} style={{ width: '100%' }}>
        Sign in
      </button>
    </div>
  );
}
