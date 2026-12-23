// Session state for the customer SPA. See web/admin/src/auth/session.ts
// for the design notes — the two modules are intentionally parallel.

import { useEffect, useState } from 'react';
import { gatewayUrl } from '../env';
import { onSessionRejected } from './rejected';
import { tokenStore } from './token';

export interface SessionClaims {
  sub: string;
  name?: string;
  preferred_username?: string;
  email?: string;
  roles?: string[];
}

// `ended`: the user was signed in and the server has since ended the session.
let cached: { claims: SessionClaims | null; loading: boolean; ended: boolean } = {
  claims: null,
  loading: true,
  ended: false,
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
  if (token === 'truckwork-dev-customer') {
    return {
      sub: '11111111-1111-1111-1111-111111111111',
      name: 'Dev Customer',
      preferred_username: 'Dev Customer',
      email: 'customer@truckwork.local',
      roles: ['customer'],
    };
  }
  // A bare UUID was the legacy "pretend this is a customer" affordance.
  if (token.length === 36 && /^[0-9a-f-]+$/.test(token)) {
    return { sub: token, name: 'Dev Customer', preferred_username: 'Dev Customer' };
  }
  return null;
}

// 'unknown': the server could not say, which is not the same as signed out.
async function fetchMe(): Promise<SessionClaims | null | 'unknown'> {
  try {
    const res = await fetch(`${gatewayUrl}/oauth/me`, {
      credentials: 'include',
    });
    if (res.status === 401) return null;
    if (!res.ok) return 'unknown';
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
    return 'unknown';
  }
}

export async function refresh(): Promise<void> {
  cached = { ...cached, loading: true };
  publish();
  const bearer = tokenStore.get();
  let claims: SessionClaims | null = null;
  if (bearer) {
    claims = devTokenClaims(bearer) ?? decodeJwt(bearer);
  }
  let ended = false;
  if (!claims) {
    const me = await fetchMe();
    claims = me === 'unknown' ? cached.claims : me;
    ended = me === null ? cached.ended || cached.claims !== null : me === 'unknown' && cached.ended;
  }
  cached = { claims, loading: false, ended };
  publish();
}

let checking: Promise<void> | null = null;

// An API call was refused: ask once whether the session is over.
function sessionRejected(): void {
  if (!cached.claims || checking) return;
  checking = refresh().finally(() => {
    checking = null;
  });
}
onSessionRejected(sessionRejected);

refresh();
tokenStore.subscribe(() => {
  void refresh();
});

export function useSession(): typeof cached {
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
  // Signing out is not a session that ended on its own.
  cached = { claims: null, loading: true, ended: false };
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
