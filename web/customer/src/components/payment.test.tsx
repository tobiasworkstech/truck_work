import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { Invoice } from '../api/invoices';
import { PayDialog } from './PayDialog';
import { PaymentCard } from './PaymentCard';

const render = (el: ReactElement) =>
  renderToStaticMarkup(<QueryClientProvider client={new QueryClient()}>{el}</QueryClientProvider>);

const at = '2026-12-22T10:00:00Z';
const invoice: Invoice = {
  id: 'inv12345-x',
  customer_id: 'c1',
  job_id: null,
  amount: 1234.5,
  status: 'pending',
  created_at: at,
  updated_at: at,
};
const payment = { simulated: true, created_at: at, updated_at: at };
const card = (extra: Partial<Invoice>) => render(<PaymentCard invoice={{ ...invoice, ...extra }} />);

describe('PaymentCard', () => {
  it('is hidden without the new fields', () => {
    expect(card({})).toBe('');
    expect(card({ status: 'paid', payable: false, payment: null })).toBe('');
  });

  it('offers to pay the exact amount, with the note', () => {
    const html = card({ payable: true });
    expect(html).toContain('Pay $1,234.50');
    expect(html).toContain('Simulated payment, no real money');
    expect(html).not.toContain('<input');
  });

  it('shows processing and paid without a button', () => {
    const processing = card({ status: 'processing', payable: false, payment: { ...payment, state: 'processing' } });
    expect(processing).toContain('Payment processing');
    expect(processing).not.toContain('<button');
    const paid = card({ status: 'paid', payable: false, payment: { ...payment, state: 'settled' } });
    expect(paid).toContain('>Paid<');
    expect(paid).toContain('Simulated payment');
    expect(paid).not.toContain('<button');
  });

  it('gives the reason and Try again after a failure or return', () => {
    const failed = card({ payable: true, payment: { ...payment, state: 'failed', failure_code: 'insufficient_funds' } });
    expect(failed).toContain('does not have enough money');
    expect(failed).toContain('Try again');
    const returned = card({ status: 'payment_returned', payable: true, payment: { ...payment, state: 'returned' } });
    expect(returned).toContain('Payment returned');
    expect(returned).toContain('Try again');
  });
});

describe('PayDialog', () => {
  it('names the amount and has Cancel and Pay buttons', () => {
    const html = render(
      <PayDialog amount={0.1 + 0.2} subject="invoice x" sending={false} onConfirm={() => {}} onClose={() => {}} />,
    );
    expect(html).toContain('aria-labelledby="pay-title"');
    expect(html).toContain('Pay $0.30');
    expect(html).toContain('Cancel');
  });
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
