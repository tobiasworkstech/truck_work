import { Route, Routes } from 'react-router-dom';
import { Layout } from './components/Layout';
import { Dashboard } from './pages/Dashboard';
import { JobsList } from './pages/JobsList';
import { JobDetail } from './pages/JobDetail';
import { JobNew } from './pages/JobNew';
import { TicketsList } from './pages/TicketsList';
import { TicketDetail } from './pages/TicketDetail';
import { Trucks } from './pages/Trucks';
import { Invoices } from './pages/Invoices';
import { Customers } from './pages/Customers';
import { Drivers } from './pages/Drivers';
import { Payouts } from './pages/Payouts';
import { Appearance } from './pages/Appearance';

export function App() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<Dashboard />} />
        <Route path="jobs" element={<JobsList />} />
        <Route path="jobs/new" element={<JobNew />} />
        <Route path="jobs/:id" element={<JobDetail />} />
        <Route path="tickets" element={<TicketsList />} />
        <Route path="tickets/:id" element={<TicketDetail />} />
        <Route path="trucks" element={<Trucks />} />
        <Route path="invoices" element={<Invoices />} />
        <Route path="payouts" element={<Payouts />} />
        <Route path="customers" element={<Customers />} />
        <Route path="drivers" element={<Drivers />} />
        <Route path="appearance" element={<Appearance />} />
        <Route path="theme" element={<Appearance />} />
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
  );
}

function NotFound() {
  return (
    <div className="card">
      <h2>Not found</h2>
      <p className="muted">No route matches.</p>
    </div>
  );
}
