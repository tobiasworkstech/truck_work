const KEY = 'truckwork.admin.token';

type Listener = (token: string | null) => void;
const listeners = new Set<Listener>();

export const tokenStore = {
  get(): string | null {
    return localStorage.getItem(KEY);
  },
  set(token: string | null) {
    // Strip ALL whitespace — pasted JWTs often arrive line-wrapped from
    // editors, and Headers.set() rejects \n / \r / \t / spaces.
    const cleaned = token ? token.replace(/\s+/g, '') : null;
    if (cleaned) localStorage.setItem(KEY, cleaned);
    else localStorage.removeItem(KEY);
    listeners.forEach((l) => l(cleaned));
  },
  subscribe(l: Listener): () => void {
    listeners.add(l);
    return () => listeners.delete(l);
  },
};
