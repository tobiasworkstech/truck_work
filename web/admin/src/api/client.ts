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
  // Bearer override — preserves dev-login (`truckwork-dev-admin`) and
  // hand-pasted Keycloak JWTs. Gateway's SessionMiddleware gives an
  // explicit Authorization header precedence over the cookie.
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
    // Send the HttpOnly tw_session cookie cross-origin (same-site).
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
  post: <T>(path: string, body?: unknown, headers?: Record<string, string>) =>
    request<T>('/api/dispatch', path, {
      method: 'POST',
      headers,
      body: body == null ? undefined : JSON.stringify(body),
    }),
  put: <T>(path: string, body?: unknown) =>
    request<T>('/api/dispatch', path, {
      method: 'PUT',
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
  postForm: <T>(path: string, form: FormData) =>
    request<T>('/api/tickets', path, { method: 'POST', body: form }),
};

export const trackingApi = {
  get: <T>(path: string) => request<T>('/api/tracking', path),
  post: <T>(path: string, body?: unknown) =>
    request<T>('/api/tracking', path, {
      method: 'POST',
      body: body == null ? undefined : JSON.stringify(body),
    }),
};

export const trucksApi = {
  get: <T>(path: string) => request<T>('/api/trucks', path),
  put: <T>(path: string, body?: unknown) =>
    request<T>('/api/trucks', path, {
      method: 'PUT',
      body: body == null ? undefined : JSON.stringify(body),
    }),
  post: <T>(path: string, body?: unknown) =>
    request<T>('/api/trucks', path, {
      method: 'POST',
      body: body == null ? undefined : JSON.stringify(body),
    }),
};

export const invoicesApi = {
  get: <T>(path: string) => request<T>('/api/invoices', path),
  post: <T>(path: string, body?: unknown) =>
    request<T>('/api/invoices', path, {
      method: 'POST',
      body: body == null ? undefined : JSON.stringify(body),
    }),
  put: <T>(path: string, body?: unknown) =>
    request<T>('/api/invoices', path, {
      method: 'PUT',
      body: body == null ? undefined : JSON.stringify(body),
    }),
};

export const payoutsApi = {
  get: <T>(path: string) => request<T>('/api/payouts', path),
  post: <T>(path: string, body?: unknown, headers?: Record<string, string>) =>
    request<T>('/api/payouts', path, {
      method: 'POST',
      headers,
      body: body == null ? undefined : JSON.stringify(body),
    }),
  put: <T>(path: string, body?: unknown) =>
    request<T>('/api/payouts', path, {
      method: 'PUT',
      body: body == null ? undefined : JSON.stringify(body),
    }),
};
