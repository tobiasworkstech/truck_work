import { useEffect, useState } from 'react';
import { NavLink, Outlet, useLocation } from 'react-router-dom';
import { Logo } from './Logo';
import { SessionEnded } from './SessionEnded';
import { AuthButton } from './AuthButton';
import { useSession } from '../auth/session';
import { useOpenDisputes } from '../hooks/useOpenDisputes';
import { useOpenProblems } from '../hooks/useOpenProblems';
import { usePendingBookings } from '../hooks/usePendingBookings';
import { usePendingExpenses } from '../hooks/usePendingExpenses';

interface Item {
  to: string;
  label: string;
  count?: string | null;
  countWord?: string;
}

function NavItem({ to, label, count, countWord }: Item) {
  return (
    <NavLink to={to} end={to === '/'}>
      {label}
      {count && (
        <span className="nav-count" aria-label={`${count} ${countWord}`}>
          {count}
        </span>
      )}
    </NavLink>
  );
}

export function Layout() {
  const pending = usePendingBookings();
  const problems = useOpenProblems();
  const disputes = useOpenDisputes();
  const expenses = usePendingExpenses();
  const { ended } = useSession();
  // Phones only: the whole menu folds away, the counts stay in the bar.
  const [open, setOpen] = useState(false);
  const { pathname } = useLocation();
  useEffect(() => setOpen(false), [pathname]);

  const groups: { title: string; items: Item[] }[] = [
    {
      title: 'Work',
      items: [
        { to: '/', label: 'Dashboard' },
        { to: '/bookings', label: 'Requests', count: pending, countWord: 'pending' },
        { to: '/board', label: 'Dispatch' },
        { to: '/problems', label: 'Problems', count: problems, countWord: 'open' },
        { to: '/orders', label: 'Orders' },
        { to: '/jobs', label: 'Jobs' },
        { to: '/jobs/new', label: 'New job' },
        { to: '/tickets', label: 'Tickets' },
        { to: '/disputes', label: 'Disputes', count: disputes, countWord: 'open' },
      ],
    },
    {
      title: 'Money',
      items: [
        { to: '/invoices', label: 'Invoices' },
        { to: '/payouts', label: 'Payouts' },
        { to: '/expenses', label: 'Expenses', count: expenses, countWord: 'waiting' },
        { to: '/settlements', label: 'Settlements' },
      ],
    },
    {
      title: 'Fleet and people',
      items: [
        { to: '/trucks', label: 'Trucks' },
        { to: '/customers', label: 'Customers' },
        { to: '/drivers', label: 'Drivers' },
      ],
    },
  ];
  const counted = groups.flatMap((g) => g.items).filter((i) => i.count);

  return (
    <div className="layout">
      <header className="header">
        <Logo height={36} />
        <span className="muted" style={{ fontSize: 12 }}>
          Admin · v0.2.0
        </span>
        <span className="grow" />
        <AuthButton />
      </header>
      <aside
        className={`side${open ? ' open' : ''}`}
        onKeyDown={(e) => {
          if (e.key === 'Escape') setOpen(false);
        }}
      >
        <div className="nav-bar">
          <button
            type="button"
            className="secondary nav-toggle"
            aria-expanded={open}
            aria-controls="main-nav"
            onClick={() => setOpen(!open)}
          >
            <span aria-hidden>☰</span> Menu
          </button>
          {!open && counted.map((i) => <NavItem key={i.to} {...i} />)}
        </div>
        <nav id="main-nav" aria-label="Main">
          {groups.map((g) => (
            <div key={g.title} className="nav-group" role="group" aria-label={g.title}>
              <div className="nav-title" aria-hidden>
                {g.title}
              </div>
              {g.items.map((i) => (
                <NavItem key={i.to} {...i} />
              ))}
            </div>
          ))}
          <NavLink className="settings-link" to="/theme" title="Theme" aria-label="Theme settings">
            <span aria-hidden>⚙</span>
          </NavLink>
        </nav>
      </aside>
      <main className="main">
        {ended ? <SessionEnded /> : <Outlet />}
      </main>
    </div>
  );
}
