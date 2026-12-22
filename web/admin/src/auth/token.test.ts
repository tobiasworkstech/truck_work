import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { tokenStore } from './token';

// Minimal in-memory localStorage so these tests run under the default
// node environment without pulling in jsdom.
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
    // JWTs pasted from editors arrive line-wrapped; Headers.set() rejects
    // any whitespace, so the store must scrub it.
    tokenStore.set('abc\n .def\t\rghi ');
    expect(tokenStore.get()).toBe('abc.defghi');
  });

  it('clears the token when set to null', () => {
    tokenStore.set('something');
    tokenStore.set(null);
    expect(tokenStore.get()).toBeNull();
  });

  it('notifies subscribers with the cleaned value', () => {
    const seen: (string | null)[] = [];
    const unsub = tokenStore.subscribe((t) => seen.push(t));

    tokenStore.set('  tok\nen  ');
    tokenStore.set(null);
    unsub();
    tokenStore.set('after-unsub'); // must not be observed

    expect(seen).toEqual(['token', null]);
  });
});
