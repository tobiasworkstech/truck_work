import { NavLink, Outlet } from 'react-router-dom';
import { Logo } from './Logo';
import { AuthButton } from './AuthButton';

export function Layout() {
  return (
    <div className="layout">
      <header className="header">
        <Logo height={36} />
        <span className="muted" style={{ fontSize: 12 }}>
          Admin · v0.1.0
        </span>
        <span className="grow" />
        <AuthButton />
      </header>
      <aside className="side">
        <nav>
          <NavLink to="/" end>
            Dashboard
          </NavLink>
          <NavLink to="/jobs">Jobs</NavLink>
          <NavLink to="/jobs/new">New job</NavLink>
          <NavLink to="/tickets">Tickets</NavLink>
          <NavLink to="/trucks">Trucks</NavLink>
          <NavLink to="/invoices">Invoices</NavLink>
          <NavLink to="/payouts">Payouts</NavLink>
          <NavLink to="/customers">Customers</NavLink>
          <NavLink to="/drivers">Drivers</NavLink>
        </nav>
        <NavLink className="settings-link" to="/theme" title="Theme" aria-label="Theme settings">
          <span aria-hidden>⚙</span>
        </NavLink>
      </aside>
      <main className="main">
        <Outlet />
      </main>
    </div>
  );
}
