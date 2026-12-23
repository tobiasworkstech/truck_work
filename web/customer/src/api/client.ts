import { gatewayUrl } from '../env';
import { reportSessionRejected } from '../auth/rejected';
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
    if (res.status === 401 && !token) reportSessionRejected();
    throw new ApiError(res.status, text || `${res.status} ${res.statusText}`);
  }
  if (res.status === 204) return undefined as T;
  const ct = res.headers.get('content-type') ?? '';
  if (ct.includes('application/json')) return (await res.json()) as T;
  return (await res.text()) as unknown as T;
}

export const dispatchApi = {
  get: <T>(path: string) => request<T>('/api/dispatch', path),
  post: <T>(path: string, body?: unknown) =>
    request<T>('/api/dispatch', path, {
      method: 'POST',
      body: body == null ? undefined : JSON.stringify(body),
    }),
};

export const ticketsApi = {
  get: <T>(path: string) => request<T>('/api/tickets', path),
  post: <T>(path: string, body?: unknown) =>
    request<T>('/api/tickets', path, {
      method: 'POST',
      body: body == null ? undefined : JSON.stringify(body),
    }),
};

export const trackingApi = {
  get: <T>(path: string) => request<T>('/api/tracking', path),
};

export const invoiceApi = {
  get: <T>(path: string) => request<T>('/api/invoices', path),
  post: <T>(path: string, body: unknown, headers: Record<string, string>) =>
    request<T>('/api/invoices', path, { method: 'POST', body: JSON.stringify(body), headers }),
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
