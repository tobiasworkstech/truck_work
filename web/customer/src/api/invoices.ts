import { downloadInvoicePdf, invoiceApi } from './client';

export type InvoiceStatus = 'pending' | 'paid' | 'overdue' | 'cancelled';

export interface Invoice {
  id: string;
  customer_id: string | null;
  job_id: string | null;
  amount: number;
  status: string;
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
  downloadPdf: (id: string) => downloadInvoicePdf(id),
};
