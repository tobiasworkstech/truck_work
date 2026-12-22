// Session state for the admin SPA. Two sources of truth, in priority
// order:
//
//   1. tokenStore bearer (if set)  — preserves the dev-login workflow
//      (`truckwork-dev-admin`, hand-pasted Keycloak JWTs). Claims are
//      decoded client-side so we don't need a server round-trip.
//   2. Gateway cookie session     — populated by /oauth/callback. We
//      learn about it by GET /oauth/me.
//
// `useSession()` snapshots whichever path resolves first; `refresh()`
// re-reads it after a login or logout.

import { useEffect, useState } from 'react';
import { gatewayUrl } from '../env';
import { tokenStore } from './token';

export interface SessionClaims {
  sub: string;
  name?: string;
  preferred_username?: string;
  email?: string;
  roles?: string[];
}

// Module-level cache + tiny pub-sub so multiple consumers share one
// /oauth/me fetch and re-render together after refresh().
let cached: { claims: SessionClaims | null; loading: boolean } = {
  claims: null,
  loading: true,
};
const listeners = new Set<(s: typeof cached) => void>();

function publish() {
  listeners.forEach((l) => l(cached));
}

function decodeJwt(token: string): SessionClaims | null {
  try {
    const parts = token.split('.');
    if (parts.length !== 3) return null;
    const payload = parts[1].replace(/-/g, '+').replace(/_/g, '/');
    const padded = payload + '='.repeat((4 - (payload.length % 4)) % 4);
    const c = JSON.parse(atob(padded));
    return {
      sub: c.sub,
      name: c.name,
      preferred_username: c.preferred_username,
      email: c.email,
      roles: c.realm_access?.roles ?? [],
    };
  } catch {
    return null;
  }
}

function devTokenClaims(token: string): SessionClaims | null {
  if (token === 'truckwork-dev-admin') {
    return {
      sub: '00000000-0000-0000-0000-000000000001',
      name: 'Dev Admin',
      preferred_username: 'Dev Admin',
      roles: ['admin', 'dispatcher'],
    };
  }
  return null;
}

async function fetchMe(): Promise<SessionClaims | null> {
  try {
    const res = await fetch(`${gatewayUrl}/oauth/me`, {
      credentials: 'include',
    });
    if (!res.ok) return null;
    const body = (await res.json()) as {
      sub?: string;
      name?: string;
      email?: string;
      roles?: string[];
    };
    if (!body.sub) return null;
    return {
      sub: body.sub,
      name: body.name,
      preferred_username: body.name,
      email: body.email,
      roles: body.roles ?? [],
    };
  } catch {
    return null;
  }
}

export async function refresh(): Promise<void> {
  cached = { claims: cached.claims, loading: true };
  publish();
  const bearer = tokenStore.get();
  let claims: SessionClaims | null = null;
  if (bearer) {
    claims = devTokenClaims(bearer) ?? decodeJwt(bearer);
  }
  if (!claims) {
    claims = await fetchMe();
  }
  cached = { claims, loading: false };
  publish();
}

// Kick off the first resolve as soon as this module is imported.
refresh();
// React to manual bearer changes (e.g. dev-token shortcut).
tokenStore.subscribe(() => {
  void refresh();
});

export function useSession(): { claims: SessionClaims | null; loading: boolean } {
  const [snap, setSnap] = useState(cached);
  useEffect(() => {
    setSnap(cached);
    const l = (s: typeof cached) => setSnap(s);
    listeners.add(l);
    return () => {
      listeners.delete(l);
    };
  }, []);
  return snap;
}

export function loginRedirect(returnTo?: string): void {
  const back = returnTo ?? window.location.origin + window.location.pathname + window.location.search;
  const url = `${gatewayUrl}/oauth/login?return_to=${encodeURIComponent(back)}`;
  window.location.assign(url);
}

export function logoutRedirect(returnTo?: string): void {
  // Drop the local bearer too so dev-login users don't get reseeded
  // by the next /oauth/me cycle.
  tokenStore.set(null);
  const back = returnTo ?? window.location.origin + '/';
  // Logout changes state, so the gateway accepts only a POST. A form
  // submission also follows the redirect to the sign-in server.
  const form = document.createElement('form');
  form.method = 'post';
  form.action = `${gatewayUrl}/oauth/logout?return_to=${encodeURIComponent(back)}`;
  document.body.appendChild(form);
  form.submit();
}
