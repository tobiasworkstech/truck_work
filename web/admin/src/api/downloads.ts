// Authenticated file downloads.
//
// <a href> and <img> tags can't send custom request headers, so any bearer-
// protected endpoint hit through them returns 401 ("missing bearer token").
// These helpers fetch() the file with the bearer token attached, then either
// trigger a Save-As prompt (downloadAuthed) or open the bytes in a new tab
// (openAuthed) via a same-origin blob: URL. The blob URL is revoked after
// the dialog/window has had a chance to read it.

import { gatewayUrl } from '../env';
import { tokenStore } from '../auth/token';

function bearerHeaders(): Record<string, string> {
  const raw = tokenStore.get();
  const token = raw ? raw.replace(/\s+/g, '') : null;
  return token ? { Authorization: `Bearer ${token}` } : {};
}

function resolve(url: string): string {
  if (/^https?:\/\//i.test(url)) return url;
  // Callers pass paths like "/api/invoices/.../pdf" — prefix gateway.
  return `${gatewayUrl}${url}`;
}

async function fetchAsBlob(url: string): Promise<{ blob: Blob; contentType: string | null }> {
  const res = await fetch(resolve(url), {
    headers: bearerHeaders(),
    credentials: 'include',
  });
  if (!res.ok) {
    const body = await res.text().catch(() => '');
    throw new Error(`${res.status} ${res.statusText}${body ? ` — ${body.trim()}` : ''}`);
  }
  return { blob: await res.blob(), contentType: res.headers.get('content-type') };
}

/** Trigger a Save-As dialog for the given authed URL. */
export async function downloadAuthed(url: string, suggestedName: string): Promise<void> {
  const { blob } = await fetchAsBlob(url);
  const objUrl = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = objUrl;
  a.download = suggestedName;
  document.body.appendChild(a);
  a.click();
  a.remove();
  // Revoke after a tick — Chrome / Safari read the blob synchronously on click,
  // but Firefox is happier with a slight delay.
  setTimeout(() => URL.revokeObjectURL(objUrl), 1_000);
}

/** Open the authed URL in a new tab (or new window) without triggering a download. */
export async function openAuthed(url: string): Promise<void> {
  const { blob } = await fetchAsBlob(url);
  const objUrl = URL.createObjectURL(blob);
  window.open(objUrl, '_blank', 'noopener,noreferrer');
  setTimeout(() => URL.revokeObjectURL(objUrl), 30_000);
}
