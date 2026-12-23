import { InfiniteData, QueryClient, QueryClientProvider, QueryKey } from '@tanstack/react-query';
import { ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { Invoices } from '../pages/Invoices';
import { Payouts } from '../pages/Payouts';
import { Statement } from '../pages/Settlements';
import { InspectionEntry } from '../pages/TruckDetail';
import { ExpenseItem } from './ExpenseItem';
import { Layout } from './Layout';
import { MessageList, MessagesPanel } from './MessagesPanel';
import { PayDialog } from './PayDialog';
import { ResolveDialog } from './ResolveDialog';
import { TicketReview } from './TicketReview';
import { TruckDriver } from './TruckDriver';

vi.mock('./Logo', () => ({ Logo: () => null }));
vi.mock('./SessionEnded', () => ({ SessionEnded: () => null }));
vi.mock('../auth/session', () => ({ useSession: () => ({ ended: false }) }));
vi.mock('./AuthButton', () => ({ AuthButton: () => null }));

const at = '2026-12-22T10:00:00Z';

function render(el: ReactElement, data: [QueryKey, unknown][] = []) {
  const qc = new QueryClient();
  for (const [key, value] of data) qc.setQueryData(key, value);
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <MemoryRouter>{el}</MemoryRouter>
    </QueryClientProvider>,
  );
}
const paged = (item: object): InfiniteData<object> => ({ pages: [{ items: [item] }], pageParams: [''] });
const record = { id: 'rec12345-x', driver_id: 'd1', customer_id: 'c1', job_id: 'j1', amount: 300, status: 'pending', created_at: at, updated_at: at };

describe('messages', () => {
  const message = { id: 'm1', sender: 'driver' as const, sender_name: 'Bob', text: '<img src=x onerror=alert(1)>', created_at: at };

  it('renders message text as text, never as markup', () => {
    const html = render(<MessageList messages={[message]} newSince={null} />);
    expect(html).toContain('&lt;img src=x onerror=alert(1)&gt;');
    expect(html).not.toContain('<img');
    expect(html).toContain('New');
  });

  it('shows the unread count, loading and empty states', () => {
    expect(render(<MessagesPanel jobId="j1" unread={2} />)).toContain('2 unread');
    expect(render(<MessagesPanel jobId="j1" />)).toContain('Loading messages');
    const empty: InfiniteData<object> = { pages: [{ messages: [], last_read_at: null }], pageParams: [''] };
    const html = render(<MessagesPanel jobId="j1" />, [[['job', 'j1', 'messages'], empty]]);
    expect(html).toContain('No messages yet.');
    expect(html).not.toContain('unread');
  });
});

describe('menu', () => {
  it('groups the pages and shows every count, also in the phone bar', () => {
    const html = render(<Layout />, [
      [['tickets', 'disputed', 'count'], { tickets: [{ id: 't1' }] }],
      [['expenses', 'submitted-count'], { expenses: [{ id: 'e1' }, { id: 'e2' }], next_cursor: 'x' }],
    ]);
    for (const title of ['Work', 'Money', 'Fleet and people']) expect(html).toContain(`aria-label="${title}"`);
    expect(html.match(/aria-label="1 open"/g)).toHaveLength(2);
    expect(html.match(/aria-label="2\+ waiting"/g)).toHaveLength(2);
    expect(html).toContain('aria-expanded="false"');
  });
});

describe('money pages', () => {
  const payouts = (item: object) => render(<Payouts />, [[['payouts', ''], paged({ ...record, ...item })]]);

  it('shows expenses and the total, also for an expenses-only payout', () => {
    const html = payouts({ expenses_cents: 4210, total_cents: 34210 });
    expect(html).toContain('Expenses $42.10');
    expect(html).toContain('Total $342.10');
    const only = payouts({ amount: 0, kind: 'expenses', expenses_cents: 4210, total_cents: 4210 });
    expect(only).toContain('Expenses only');
    expect(only).toContain('Mark paid');
    expect(only).not.toContain('Set amount');
  });

  it('is as before for a payout without the new fields', () => {
    const html = payouts({});
    expect(html).not.toContain('Total');
    expect(html).not.toContain('Expenses');
  });

  it('confirms the total with its parts', () => {
    const html = renderToStaticMarkup(
      <PayDialog amount={342.1} expensesCents={4210} subject="x" sending={false} onConfirm={() => {}} onClose={() => {}} />,
    );
    expect(html).toContain('Pay $342.10');
    expect(html).toContain('Amount $300.00 plus expenses $42.10.');
  });

  it('marks a held invoice and locks its amount', () => {
    const invoices = (item: object) => render(<Invoices />, [[['invoices', ''], paged({ ...record, ...item })]]);
    const held = invoices({ on_hold: true, disputed: true });
    expect(held).toContain('Held');
    expect(held).toMatch(/<button[^>]*disabled=""[^>]*>Set amount/);
    const paid = invoices({ status: 'paid', on_hold: false, disputed: true });
    expect(paid).toContain('The payment is not held.');
    expect(invoices({})).not.toContain('disputed');
  });

  it('labels adjustments as not paid automatically', () => {
    const html = render(
      <Statement
        data={{
          driver_id: 'd1',
          from: '2026-12-01',
          to: '2026-12-22',
          lines: [],
          adjustments: [{ id: 'a1', amount_cents: -2500, reason: 'advance', date: '2026-12-02' }],
          totals: { amount_cents: 0, expenses_cents: 0, adjustments_cents: -2500, total_cents: -2500 },
        }}
      />,
    );
    expect(html).toContain('recorded, not paid automatically');
    expect(html).toContain('−$25.00');
    expect(html).toContain('Nothing was paid in this period.');
  });

  it('offers a decision only on a submitted expense', () => {
    const expense = { id: 'e1', job_id: 'j1', driver_id: 'd1', kind: 'fuel', amount_cents: 5005, status: 'submitted' as const, created_at: at };
    const open = render(<ExpenseItem expense={{ ...expense, has_receipt: true }} driver="Bob" />);
    expect(open).toContain('$50.05');
    expect(open).toContain('View receipt');
    expect(open).toContain('Approve');
    const decided = render(<ExpenseItem expense={{ ...expense, status: 'rejected', decision_note: 'no receipt' }} driver="Bob" />);
    expect(decided).toContain('No receipt');
    expect(decided).toContain('no receipt');
    expect(decided).not.toContain('Approve');
  });
});

describe('disputes and inspections', () => {
  const ticket = { id: 't1', job_id: 'j1', driver_id: 'd1', status: 'completed' as const, notes: '', photo_keys: [], created_at: at, updated_at: at };

  it('shows a dispute with a resolve button, and nothing without one', () => {
    expect(render(<TicketReview ticket={ticket} />)).toBe('');
    expect(render(<TicketReview ticket={{ ...ticket, review_status: 'none' }} />)).toBe('');
    const html = render(<TicketReview ticket={{ ...ticket, review_status: 'disputed', dispute_reason: 'short load' }} />);
    expect(html).toContain('short load');
    expect(html).toContain('Resolve');
    const done = render(
      <TicketReview ticket={{ ...ticket, review_status: 'resolved', resolved_note: 'fixed', resolved_outcome: 'adjusted' }} />,
    );
    expect(done).toContain('adjusted');
    expect(done).not.toContain('<button');
  });

  it('offers the three outcomes in plain words', () => {
    const html = render(<ResolveDialog ticket={ticket} onClose={() => {}} />);
    for (const value of ['upheld', 'adjusted', 'declined']) expect(html).toContain(`value="${value}"`);
    expect(html).toContain('Nothing changes.');
  });

  it('shows the truck driver and saves only a change', () => {
    const truck = { id: 't1', name: 'Truck 12', type: 'truck', status: 'available', driver_id: 'd1', created_at: at, updated_at: at };
    const html = render(<TruckDriver truck={truck} drivers={[{ id: 'd1', name: 'Bob' }, { id: 'd2', name: 'Joe' }]} />);
    expect(html).toContain('<option value="d1" selected="">Bob</option>');
    expect(html).toContain('No driver');
    expect(html).toMatch(/<button[^>]*disabled=""[^>]*>Save driver/);
  });

  it('lists the defects of an inspection', () => {
    const html = render(
      <InspectionEntry
        driver="Bob"
        inspection={{ id: 'i1', kind: 'pre', unsafe: true, items: [{ code: 'load_securement', ok: false, note: 'strap torn' }, { code: 'horn', ok: true }] }}
      />,
    );
    expect(html).toContain('Unsafe');
    expect(html).toContain('Load securement');
    expect(html).toContain('strap torn');
    expect(html).toContain('1 of 2 passed');
    expect(html).not.toContain('Horn');
  });
});
