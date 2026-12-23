import { NavLink, Outlet } from 'react-router-dom';
import { Logo } from './Logo';
import { SessionEnded } from './SessionEnded';
import { useSession, loginRedirect, logoutRedirect } from '../auth/session';

export function Layout() {
  const { claims, loading, ended } = useSession();

  return (
    <div className="app">
      <header className="topbar">
        <Logo variant="light" height={32} showWordmark={false} />
        <div>
          <strong style={{ display: 'block', fontSize: 14, fontWeight: 700 }}>
            Truck Work
          </strong>
          <span
            className="muted"
            style={{
              fontSize: 11,
              letterSpacing: '0.08em',
              textTransform: 'uppercase',
            }}
          >
            Customer
          </span>
        </div>

        <nav className="topnav">
          <NavLink to="/" end>
            Jobs
          </NavLink>
          <NavLink to="/request">Request a haul</NavLink>
          <NavLink to="/requests">Requests</NavLink>
          <NavLink to="/orders">Orders</NavLink>
          <NavLink to="/invoices">Invoices</NavLink>
        </nav>

        <span className="grow" />
        {claims ? (
          <div className="row" style={{ gap: 12 }}>
            <NavLink to="/me" className="who">
              <strong>{claims.preferred_username || claims.name || 'Customer'}</strong>
              <span>signed in</span>
            </NavLink>
            <button className="secondary" onClick={() => logoutRedirect()}>
              Sign out
            </button>
          </div>
        ) : loading ? (
          <span className="muted" style={{ fontSize: 12 }}>
            checking session…
          </span>
        ) : (
          <button onClick={() => loginRedirect()} style={{ fontSize: 14, fontWeight: 600 }}>
            Sign in
          </button>
        )}
      </header>

      <main className="main">
        {ended ? <SessionEnded /> : <Outlet />}
      </main>
      <NavLink className="settings-link" to="/theme" title="Theme" aria-label="Theme settings">
        <span aria-hidden>⚙</span>
      </NavLink>
    </div>
  );
}
