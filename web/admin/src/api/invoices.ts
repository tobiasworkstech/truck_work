import { listOf } from '../util/list';
import { Payable, Payment } from '../util/payment';
import { invoicesApi } from './client';

export interface Invoice extends Payable {
  // Waiting charge worked out from the time on site. Never applied by the server.
  detention_minutes?: number | null;
  detention_suggested_cents?: number | null;
  id: string;
  customer_id: string | null;
  job_id: string | null;
  amount: number;
  status: string;
  // Held while the customer's dispute is open.
  on_hold?: boolean;
  // Staff only: a dispute is open, also where it could not hold the invoice.
  disputed?: boolean;
  created_at: string;
  updated_at: string;
}

export interface InvoiceListResponse {
  items: Invoice[];
  next_cursor?: string;
}

export interface CreateInvoiceInput {
  customer_id?: string;
  job_id?: string;
  amount: number;
  status?: string;
}

// Paths include the `/invoices` resource segment: the gateway proxies
// `/api/invoices/*` to invoice-svc and strips the `/api/invoices` prefix,
// so the SPA must send `/api/invoices/invoices` for it to land on the
// service's `GET /invoices` route (same convention as tickets/tracking).
export const invoiceResource = {
  list: (params: { customerId?: string; status?: string; cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.customerId) q.set('customer_id', params.customerId);
    if (params.status) q.set('status', params.status);
    if (params.cursor) q.set('cursor', params.cursor);
    if (params.limit) q.set('limit', String(params.limit));
    const qs = q.toString();
    return invoicesApi.get<InvoiceListResponse>(`/invoices${qs ? `?${qs}` : ''}`);
  },
  get: (id: string) => invoicesApi.get<Invoice>(`/invoices/${id}`),
  create: (data: CreateInvoiceInput) => invoicesApi.post<Invoice>('/invoices', data),
  setAmount: (id: string, amount: number) =>
    invoicesApi.put<Invoice>(`/invoices/${id}`, { amount }),
  reopen: (id: string) => invoicesApi.post<Invoice>(`/invoices/${id}/reopen`),
  attempts: async (id: string) =>
    listOf<Payment>(await invoicesApi.get<unknown>(`/invoices/${id}/payments`), 'items', 'payments'),
};
