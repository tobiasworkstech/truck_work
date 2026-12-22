import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { tokenStore } from './token';

const CAROL = '11111111-1111-1111-1111-111111111111';

// Minimal in-memory localStorage so these tests run under the default
// node environment without pulling in jsdom (same setup as web/admin).
function installLocalStorage() {
  const map = new Map<string, string>();
  const ls: Storage = {
    get length() {
      return map.size;
    },
    clear: () => map.clear(),
    getItem: (k) => (map.has(k) ? map.get(k)! : null),
    key: (i) => Array.from(map.keys())[i] ?? null,
    removeItem: (k) => void map.delete(k),
    setItem: (k, v) => void map.set(k, String(v)),
  };
  vi.stubGlobal('localStorage', ls);
}

// Build a syntactically valid JWT with the given payload — base64url,
// no padding, like Keycloak emits.
function fakeJwt(payload: object): string {
  const enc = (o: object) =>
    btoa(JSON.stringify(o)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  return `${enc({ alg: 'RS256' })}.${enc(payload)}.sig`;
}

describe('tokenStore', () => {
  beforeEach(() => {
    installLocalStorage();
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('persists and reads back a token', () => {
    tokenStore.set('abc.def.ghi');
    expect(tokenStore.get()).toBe('abc.def.ghi');
  });

  it('strips all whitespace from pasted tokens', () => {
    tokenStore.set('abc\n .def\t\rghi ');
    expect(tokenStore.get()).toBe('abc.defghi');
  });

  it('clears the token on set(null)', () => {
    tokenStore.set('abc.def.ghi');
    tokenStore.set(null);
    expect(tokenStore.get()).toBeNull();
  });

  it('notifies subscribers on change and stops after unsubscribe', () => {
    const seen: Array<string | null> = [];
    const unsub = tokenStore.subscribe((t) => seen.push(t));
    tokenStore.set('abc.def.ghi');
    unsub();
    tokenStore.set(null);
    expect(seen).toEqual(['abc.def.ghi']);
  });
});

describe('tokenStore.claims', () => {
  beforeEach(() => {
    installLocalStorage();
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('maps the dev-login token to Carol with the customer role', () => {
    // Contract with pkg/auth/jwt.go devClaims — keep in lockstep.
    tokenStore.set('truckwork-dev-customer');
    const c = tokenStore.claims();
    expect(c?.sub).toBe(CAROL);
    expect(c?.realm_access?.roles).toContain('customer');
  });

  it('decodes a real JWT payload (base64url, unpadded)', () => {
    const sub = 'aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee';
    tokenStore.set(fakeJwt({ sub, email: 'x@y.z', realm_access: { roles: ['customer'] } }));
    const c = tokenStore.claims();
    expect(c?.sub).toBe(sub);
    expect(c?.email).toBe('x@y.z');
  });

  it('treats a bare UUID token as the customer id (dev affordance)', () => {
    const uuid = '99999999-9999-9999-9999-999999999999';
    tokenStore.set(uuid);
    expect(tokenStore.claims()?.sub).toBe(uuid);
  });

  it('falls back to Carol for missing or undecodable tokens', () => {
    expect(tokenStore.claims()?.sub).toBe(CAROL); // no token at all
    tokenStore.set('garbage-that-is-not-a-jwt');
    expect(tokenStore.claims()?.sub).toBe(CAROL);
  });
});
