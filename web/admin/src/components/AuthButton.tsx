import { tokenStore } from '../auth/token';
import { useSession, loginRedirect, logoutRedirect } from '../auth/session';
import { devLoginEnabled } from '../env';

// Drives the /oauth/login → cookie session flow; keeps a small
// "Dev token" affordance so the literal-string dev bearers still work
// without a Keycloak round-trip.
export function AuthButton() {
  const { claims, loading } = useSession();

  if (loading && !claims) {
    return (
      <span className="muted" style={{ fontSize: 12 }}>
        checking session…
      </span>
    );
  }

  if (claims) {
    const name = claims.name || claims.preferred_username || claims.sub.slice(0, 8);
    return (
      <div className="row" style={{ gap: 12 }}>
        <span className="muted" style={{ fontSize: 12 }}>
          signed in as <strong style={{ color: 'inherit' }}>{name}</strong>
        </span>
        <button className="secondary" onClick={() => logoutRedirect()}>
          Sign out
        </button>
      </div>
    );
  }

  return (
    <div className="row" style={{ gap: 8 }}>
      <span className="muted" style={{ fontSize: 12 }}>
        not signed in
      </span>
      <button onClick={() => loginRedirect()}>Sign in</button>
      {devLoginEnabled && (
        <button
          className="secondary"
          onClick={() => tokenStore.set('truckwork-dev-admin')}
          title="Set the literal dev-login bearer token (no Keycloak round-trip)"
        >
          Dev token
        </button>
      )}
    </div>
  );
}
