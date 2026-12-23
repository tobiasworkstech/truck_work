import { Payable } from '../util/payment';
import { downloadInvoicePdf, invoiceApi } from './client';

export type InvoiceStatus = 'pending' | 'processing' | 'paid' | 'payment_returned' | 'overdue' | 'cancelled';

export interface Invoice extends Payable {
  id: string;
  customer_id: string | null;
  job_id: string | null;
  amount: number;
  status: string;
  // Paused while the customer's dispute is open.
  on_hold?: boolean;
  created_at: string;
  updated_at: string;
}

export const invoicesApi = {
  list: (params: { customer_id?: string } = {}) => {
    const q = new URLSearchParams();
    if (params.customer_id) q.set('customer_id', params.customer_id);
    const qs = q.toString();
    return invoiceApi.get<{ items: Invoice[] }>(`/invoices${qs ? `?${qs}` : ''}`);
  },
  get: (id: string) => invoiceApi.get<Invoice>(`/invoices/${id}`),
  // 202 with the invoice, or 200 for a payment that is already running.
  pay: (id: string, expectedCents: number, key: string) =>
    invoiceApi.post<Invoice>(
      `/invoices/${id}/pay`,
      { expected_amount_cents: expectedCents },
      { 'Idempotency-Key': key },
    ),
  downloadPdf: (id: string) => downloadInvoicePdf(id),
};
