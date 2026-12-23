import { InfiniteData, QueryClient, QueryClientProvider, QueryKey } from '@tanstack/react-query';
import { ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { Invoices } from '../pages/Invoices';
import { Payouts } from '../pages/Payouts';
import { AttemptList } from './AttemptsDialog';
import { PayDialog } from './PayDialog';
import { SuggestedCharge } from './SuggestedCharge';

const at = '2026-12-22T10:00:00Z';
const payment = { simulated: true, created_at: at, updated_at: at };
const record = { id: 'rec12345-x', driver_id: 'd1', customer_id: 'c1', job_id: null, amount: 300, status: 'pending', created_at: at, updated_at: at };

function page(el: ReactElement, key: QueryKey, item: object) {
  const qc = new QueryClient();
  const data: InfiniteData<object> = { pages: [{ items: [{ ...record, ...item }] }], pageParams: [''] };
  qc.setQueryData(key, data);
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <MemoryRouter>{el}</MemoryRouter>
    </QueryClientProvider>,
  );
}
const payouts = (item: object) => page(<Payouts />, ['payouts', ''], item);
const invoices = (item: object) => page(<Invoices />, ['invoices', ''], item);

describe('payouts page', () => {
  it('is as before without the new fields', () => {
    const html = payouts({});
    expect(html).toContain('Mark paid');
    expect(html).not.toContain('Simulated');
    expect(html).not.toContain('Show status');
    expect(html).not.toContain('Attempts');
  });

  it('offers Pay instead of Mark paid when payable', () => {
    const html = payouts({ payable: true });
    expect(html).toMatch(/>Pay<\/button>/);
    expect(html).not.toContain('Mark paid');
    expect(html).toContain('Simulated payment, no real money');
    expect(html).toContain('Show status');
  });

  it('offers no payment at all until the job is completed', () => {
    const html = payouts({ payable: false, awaiting_completion: true });
    expect(html).toContain('Payable after the job is completed');
    expect(html).not.toContain('Mark paid');
    expect(html).not.toMatch(/>Pay<\/button>/);
  });

  it('disables the amount while processing, paid or returned', () => {
    for (const [status, state] of [['processing', 'processing'], ['paid', 'settled'], ['payment_returned', 'returned']]) {
      const html = payouts({ status, payable: false, payment: { ...payment, state } });
      expect(html).toMatch(/<button[^>]*disabled=""[^>]*>Set amount/);
      expect(html).not.toContain('Mark paid');
    }
  });

  it('shows the reason, Try again and Reopen', () => {
    const failed = payouts({ payable: true, payment: { ...payment, state: 'failed', failure_code: 'account_frozen' } });
    expect(failed).toContain('Payment failed: Account frozen');
    expect(failed).toContain('Try again');
    expect(failed).not.toContain('Reopen');
    const returned = payouts({ status: 'payment_returned', payable: true, payment: { ...payment, state: 'returned' } });
    expect(returned).toContain('Reopen');
    expect(returned).toContain('payment returned');
  });
});

describe('invoices page', () => {
  it('is as before without the new fields', () => {
    const html = invoices({ status: 'paid' });
    expect(html).not.toContain('Set amount');
    expect(html).not.toContain('Simulated');
    expect(html).not.toContain('Show status');
  });

  it('shows state, attempts and no Pay button', () => {
    const html = invoices({ status: 'processing', payable: false, payment: { ...payment, state: 'processing' } });
    expect(html).toContain('Payment processing');
    expect(html).toContain('Attempts');
    expect(html).toMatch(/<button[^>]*disabled=""[^>]*>Set amount/);
    expect(html).not.toMatch(/>Pay<\/button>/);
  });
});

it('disables the waiting charge button when the amount is fixed', () => {
  const html = renderToStaticMarkup(<SuggestedCharge cents={4500} amount={0} editable={false} locked onFill={() => {}} />);
  expect(html).toMatch(/<button[^>]*disabled=""[^>]*>Fill/);
});

it('lists attempts in the order sent', () => {
  const html = renderToStaticMarkup(
    <AttemptList
      attempts={[
        { ...payment, state: 'settled', created_at: '2026-12-22T11:00:00Z' },
        { ...payment, state: 'failed', failure_code: 'insufficient_funds' },
      ]}
    />,
  );
  expect(html.indexOf('Paid')).toBeLessThan(html.indexOf('Payment failed'));
  expect(html).toContain('Insufficient funds');
});

it('says that the amount changed and shows the new one', () => {
  const dialog = (changed: boolean) =>
    renderToStaticMarkup(
      <PayDialog amount={500} subject="x" sending={false} changed={changed} onConfirm={() => {}} onClose={() => {}} />,
    );
  expect(dialog(true)).toContain('The amount changed. Nothing was paid.');
  expect(dialog(true)).toContain('Pay $500.00');
  expect(dialog(false)).not.toContain('amount changed');
});
