import { afterEach, describe, expect, it, vi } from 'vitest';

// The session module resolves on import, so each test loads it afresh.
async function load(statuses: number[]) {
  vi.resetModules();
  vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => {}, removeItem: () => {} });
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => {
      const status = statuses.length > 1 ? statuses.shift()! : statuses[0];
      return new Response(status === 200 ? JSON.stringify({ sub: 'u1', roles: [] }) : 'no', { status });
    }),
  );
  const mod = await import('./session');
  await vi.waitFor(() => expect(fetch).toHaveBeenCalled());
  await new Promise((r) => setTimeout(r, 0));
  return mod;
}

// What a component would see.
async function snapshot(mod: typeof import('./session')) {
  const { renderToStaticMarkup } = await import('react-dom/server');
  const { createElement } = await import('react');
  function Probe() {
    const { claims, ended } = mod.useSession();
    return createElement('i', null, `${claims?.sub ?? 'none'} ${ended}`);
  }
  return renderToStaticMarkup(createElement(Probe));
}

describe('session', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('says the session ended when the server refuses a signed-in user', async () => {
    const mod = await load([200, 401]);
    await mod.refresh();
    expect(await snapshot(mod)).toBe('<i>none true</i>');
  });

  it('keeps the user signed in when the server cannot say', async () => {
    const mod = await load([200, 503]);
    await mod.refresh();
    expect(await snapshot(mod)).toBe('<i>u1 false</i>');
  });

  it('does not call a visitor who never signed in expired', async () => {
    const mod = await load([401]);
    await mod.refresh();
    expect(await snapshot(mod)).toBe('<i>none false</i>');
  });
});
