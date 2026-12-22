import { tokenStore } from '../auth/token';
import { useSession, loginRedirect } from '../auth/session';
import { devLoginEnabled } from '../env';

export function Login() {
  const { claims } = useSession();

  if (claims) {
    return (
      <div className="card" style={{ maxWidth: 400, margin: '40px auto' }}>
        <h2>Already signed in</h2>
        <p className="muted">
          Welcome back, <strong>{claims.preferred_username || claims.name || 'Customer'}</strong>.
        </p>
      </div>
    );
  }

  return (
    <div className="card" style={{ maxWidth: 400, margin: '40px auto' }}>
      <h2>Sign in to Customer Portal</h2>
      <p className="muted" style={{ marginTop: 0 }}>
        You will be redirected to the Truck Work identity service to sign
        in. Your access token never touches the browser — the session is
        kept in a secure HttpOnly cookie.
      </p>
      <button onClick={() => loginRedirect('/')} style={{ width: '100%' }}>
        Sign in with Truck Work
      </button>
      {devLoginEnabled && (
        <div style={{ marginTop: 16 }}>
          <p className="muted" style={{ fontSize: 12 }}>
            Dev shortcut: set the literal <code>truckwork-dev-customer</code> bearer.
          </p>
          <button
            className="secondary"
            onClick={() => tokenStore.set('truckwork-dev-customer')}
            style={{ width: '100%' }}
          >
            Use dev token
          </button>
        </div>
      )}
    </div>
  );
}
