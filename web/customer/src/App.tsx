import { Route, Routes } from 'react-router-dom';
import { Layout } from './components/Layout';
import { MyJobs } from './pages/MyJobs';
import { JobDetail } from './pages/JobDetail';
import { MyInvoices } from './pages/MyInvoices';
import { InvoiceDetail } from './pages/InvoiceDetail';
import { Me } from './pages/Me';
import { Login } from './pages/Login';
import { Appearance } from './pages/Appearance';
import { RequestHaul } from './pages/RequestHaul';
import { MyRequests } from './pages/MyRequests';
import { MyOrders } from './pages/MyOrders';
import { OrderDetail } from './pages/OrderDetail';

export function App() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<MyJobs />} />
        <Route path="jobs/:id" element={<JobDetail />} />
        <Route path="request" element={<RequestHaul />} />
        <Route path="requests" element={<MyRequests />} />
        <Route path="orders" element={<MyOrders />} />
        <Route path="orders/:id" element={<OrderDetail />} />
        <Route path="invoices" element={<MyInvoices />} />
        <Route path="invoices/:id" element={<InvoiceDetail />} />
        <Route path="me" element={<Me />} />
        <Route path="appearance" element={<Appearance />} />
        <Route path="theme" element={<Appearance />} />
        <Route path="login" element={<Login />} />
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
