import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ticketsApi } from '../api/client';
import { Ticket, ticketReviewApi } from '../api/tickets';
import { InvoiceDetail } from '../pages/InvoiceDetail';
import { ReviewView } from './TicketReview';

vi.mock('../auth/session', () => ({ useSession: () => ({ claims: { sub: 'c1' }, loading: false }) }));

const at = '2026-12-22T10:00:00Z';
const ticket: Ticket = { id: 't1', job_id: 'j1', status: 'completed', review_status: 'none' };
const view = (extra: Partial<Ticket>) =>
  renderToStaticMarkup(<ReviewView ticket={{ ...ticket, ...extra }} busy={false} onConfirm={() => {}} onDispute={() => {}} />);

describe('ticket review', () => {
  it('asks to confirm or report', () => {
    expect(view({})).toContain('Confirm');
    expect(view({})).toContain('Report a problem');
  });

  it('shows the state and the answer, without buttons', () => {
    expect(view({ review_status: 'confirmed' })).toContain('You confirmed this delivery');
    const disputed = view({ review_status: 'disputed', dispute_reason: '<b>short</b>' });
    expect(disputed).toContain('&lt;b&gt;short&lt;/b&gt;');
    expect(disputed).toContain('not answered yet');
    const resolved = view({ review_status: 'resolved', resolved_note: 'We lowered the price.' });
    expect(resolved).toContain('We lowered the price.');
    for (const html of [disputed, resolved]) expect(html).not.toContain('<button');
  });

  it('says the outcome in plain words with the note', () => {
    for (const [resolved_outcome, words] of [
      ['upheld', 'We agreed with you.'],
      ['adjusted', 'We made a change.'],
      ['declined', 'We checked, and nothing changes.'],
    ]) {
      const html = view({ review_status: 'resolved', resolved_outcome, resolved_note: 'see note' });
      expect(html).toContain(words);
      expect(html).toContain('see note');
      expect(html).not.toContain(`>${resolved_outcome}<`);
    }
  });

  it('asks for the ticket of the job in one request', async () => {
    const get = vi.spyOn(ticketsApi, 'get').mockResolvedValue({ tickets: [ticket] });
    expect((await ticketReviewApi.forJob('j1'))?.id).toBe('t1');
    expect(get).toHaveBeenCalledTimes(1);
    expect(get).toHaveBeenCalledWith('/tickets?job_id=j1');
    get.mockResolvedValue({ tickets: [] });
    expect(await ticketReviewApi.forJob('j1')).toBeNull();
    vi.restoreAllMocks();
  });
});

describe('held invoice', () => {
  const invoice = { id: 'inv12345-x', customer_id: 'c1', job_id: 'j1', amount: 450, status: 'pending', created_at: at, updated_at: at };
  const page = (extra: object) => {
    const qc = new QueryClient();
    qc.setQueryData(['customer-invoice', invoice.id], { ...invoice, ...extra });
    return renderToStaticMarkup(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={[`/invoices/${invoice.id}`]}>
          <Routes>
            <Route path="invoices/:id" element={<InvoiceDetail />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
  };

  it('is explained and cannot be paid, even if marked payable', () => {
    const html = page({ on_hold: true, payable: true });
    expect(html).toContain('Nothing to pay right now');
    expect(html).toContain('href="/jobs/j1"');
    expect(html).not.toContain('Pay $450.00');
  });

  it('pays as before when not held', () => {
    const html = page({ on_hold: false, payable: true });
    expect(html).toContain('Pay $450.00');
    expect(html).not.toContain('On hold');
  });
});
