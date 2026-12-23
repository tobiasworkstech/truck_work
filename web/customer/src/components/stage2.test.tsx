import { QueryClient, QueryClientProvider, QueryKey } from '@tanstack/react-query';
import { ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import { JobDetail } from '../pages/JobDetail';
import { InvoiceDetail } from '../pages/InvoiceDetail';
import { MyOrders } from '../pages/MyOrders';
import { OrderDetail } from '../pages/OrderDetail';
import { ArrivalView } from './ArrivalLine';

vi.mock('../auth/session', () => ({
  useSession: () => ({ claims: { sub: 'c1' }, loading: false }),
  loginRedirect: () => {},
}));

function page(el: ReactElement, path: string, route: string, data: [QueryKey, unknown][] = []) {
  const qc = new QueryClient();
  for (const [key, value] of data) qc.setQueryData(key, value);
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path={route} element={el} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const now = Date.parse('2026-12-22T14:00:00Z');

describe('ArrivalView', () => {
  const view = (props: Partial<Parameters<typeof ArrivalView>[0]>) =>
    renderToStaticMarkup(<ArrivalView eta={undefined} error={null} loading={false} now={now} {...props} />);
  const eta = { job_id: 'j', eta_at: '2026-12-22T14:20:00Z' };

  it('shows loading, arrival and stale states', () => {
    expect(view({ loading: true })).toContain('Checking arrival time');
    expect(view({ eta })).toContain('Arriving about');
    const stale = view({ eta: { ...eta, stale: true, position_at: '2026-12-22T13:53:00Z' } });
    expect(stale).toContain('Last position 7 min ago');
    expect(stale).not.toContain('Arriving');
  });

  it('is hidden on 404, even with an earlier answer', () => {
    expect(view({ error: new ApiError(404, 'not found') })).toBe('');
    expect(view({ eta, error: new ApiError(404, 'not found') })).toBe('');
  });

  it('reports other failures and keeps the last answer', () => {
    expect(view({ error: new ApiError(500, 'x') })).toContain('unavailable');
    expect(view({ eta, error: new ApiError(500, 'x') })).toContain('Arriving about');
  });
});

describe('customer pages', () => {
  const order = {
    id: 'order123-x',
    pickup: 'Quarry',
    dropoff: 'Site',
    status: 'open',
    loads_ordered: 10,
    loads_completed: 3,
    created_at: '2026-12-22T10:00:00Z',
    jobs: [{ id: 'job-1', load_number: 1, status: 'completed' }],
  };

  it('lists orders with progress', () => {
    const html = page(<MyOrders />, '/orders', '/orders', [
      [['customer-orders', 'c1'], { pages: [{ orders: [order] }], pageParams: [''] }],
    ]);
    expect(html).toContain('3 of 10 loads delivered');
  });

  it('has loading and empty states', () => {
    expect(page(<MyOrders />, '/orders', '/orders')).toContain('Loading orders');
    expect(
      page(<MyOrders />, '/orders', '/orders', [
        [['customer-orders', 'c1'], { pages: [{ orders: [] }], pageParams: [''] }],
      ]),
    ).toContain('No orders yet');
  });

  it('shows one order and its loads', () => {
    const html = page(<OrderDetail />, '/orders/o', '/orders/:id', [[['customer-order', 'o'], order]]);
    expect(html).toContain('3 of 10 loads delivered');
    expect(html).toContain('href="/jobs/job-1"');
  });

  it('never shows incidents on a job', () => {
    const job = {
      id: 'j',
      customer_id: 'c1',
      status: 'en_route',
      pickup: 'A',
      dropoff: 'B',
      order_id: 'order123-x',
      load_number: 2,
      open_incidents: 4,
      scheduled_at: '2026-12-22T10:00:00Z',
      created_at: '2026-12-22T10:00:00Z',
      updated_at: '2026-12-22T10:00:00Z',
    };
    const html = page(<JobDetail />, '/jobs/j', '/jobs/:id', [[['customer-job', 'j'], job]]);
    expect(html).toContain('Load 2 of order');
    expect(html).toContain('Checking arrival time');
    expect(html.toLowerCase()).not.toContain('incident');
    expect(html.toLowerCase()).not.toContain('problem');
  });

  it('never shows a suggested charge on an invoice', () => {
    const html = page(<InvoiceDetail />, '/invoices/i', '/invoices/:id', [
      [
        ['customer-invoice', 'i'],
        {
          id: 'i',
          customer_id: 'c1',
          job_id: null,
          amount: 100,
          status: 'pending',
          created_at: '2026-12-22T10:00:00Z',
          updated_at: '2026-12-22T10:00:00Z',
          detention_minutes: 90,
          detention_suggested_cents: 9900,
        },
      ],
    ]);
    expect(html).toContain('100.00');
    expect(html).not.toContain('99.00');
    expect(html.toLowerCase()).not.toContain('waiting');
  });
});
