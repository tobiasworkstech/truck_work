import { gatewayUrl } from '../env';
import { tokenStore } from '../auth/token';

export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

async function request<T>(
  base: string,
  path: string,
  init: RequestInit = {},
): Promise<T> {
  const headers = new Headers(init.headers);
  const rawToken = tokenStore.get();
  const token = rawToken ? rawToken.replace(/\s+/g, '') : null;
  if (token) headers.set('Authorization', `Bearer ${token}`);
  if (
    init.body &&
    !(init.body instanceof FormData) &&
    !headers.has('Content-Type')
  ) {
    headers.set('Content-Type', 'application/json');
  }

  const res = await fetch(`${gatewayUrl}${base}${path}`, {
    ...init,
    headers,
    credentials: 'include',
  });
  if (!res.ok) {
    const text = await res.text().catch(() => '');
    throw new ApiError(res.status, text || `${res.status} ${res.statusText}`);
  }
  if (res.status === 204) return undefined as T;
  const ct = res.headers.get('content-type') ?? '';
  if (ct.includes('application/json')) return (await res.json()) as T;
  return (await res.text()) as unknown as T;
}

export const dispatchApi = {
  get: <T>(path: string) => request<T>('/api/dispatch', path),
};

export const invoiceApi = {
  get: <T>(path: string) => request<T>('/api/invoices', path),
};

export async function downloadInvoicePdf(id: string): Promise<void> {
  const headers = new Headers();
  const rawToken = tokenStore.get();
  const token = rawToken ? rawToken.replace(/\s+/g, '') : null;
  if (token) headers.set('Authorization', `Bearer ${token}`);

  const res = await fetch(`${gatewayUrl}/api/invoices/invoices/${id}/pdf`, {
    headers,
    credentials: 'include',
  });
  if (!res.ok) {
    const text = await res.text().catch(() => '');
    throw new ApiError(res.status, text || `${res.status} ${res.statusText}`);
  }
  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = `invoice_${id.slice(0, 8)}.pdf`;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}
