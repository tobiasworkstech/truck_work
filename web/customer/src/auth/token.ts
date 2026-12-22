const KEY = 'truckwork.customer.token';

type Listener = (token: string | null) => void;
const listeners = new Set<Listener>();

export interface DecodedClaims {
  sub: string;
  preferred_username?: string;
  name?: string;
  email?: string;
  realm_access?: { roles?: string[] };
}

function decodeJwt(token: string): DecodedClaims | null {
  try {
    const parts = token.split('.');
    if (parts.length !== 3) return null;
    const payload = parts[1].replace(/-/g, '+').replace(/_/g, '/');
    const padded = payload + '='.repeat((4 - (payload.length % 4)) % 4);
    return JSON.parse(atob(padded));
  } catch {
    return null;
  }
}

function devClaims(token: string | null): DecodedClaims | null {
  if (token === 'truckwork-dev-customer') {
    return {
      sub: '11111111-1111-1111-1111-111111111111',
      preferred_username: 'Dev Customer',
      name: 'Dev Customer',
      email: 'customer@truckwork.local',
      realm_access: { roles: ['customer'] },
    };
  }
  return null;
}

export const tokenStore = {
  get(): string | null {
    return localStorage.getItem(KEY);
  },
  set(token: string | null) {
    const cleaned = token ? token.replace(/\s+/g, '') : null;
    if (cleaned) localStorage.setItem(KEY, cleaned);
    else localStorage.removeItem(KEY);
    listeners.forEach((l) => l(cleaned));
  },
  claims(): DecodedClaims | null {
    const t = localStorage.getItem(KEY);
    const dev = devClaims(t);
    if (dev) return dev;
    if (!t) {
      return {
        sub: '11111111-1111-1111-1111-111111111111',
        preferred_username: 'Dev Customer',
        name: 'Dev Customer',
      };
    }
    const decoded = decodeJwt(t);
    if (decoded) return decoded;
    
    // Fallback for dev mode: if the token is just a UUID string, treat it as the customer ID!
    if (t.length === 36 && t.includes('-')) {
      return { sub: t, preferred_username: 'Dev Customer', name: 'Dev Customer' };
    }
    
    return {
      sub: '11111111-1111-1111-1111-111111111111',
      preferred_username: 'Dev Customer',
      name: 'Dev Customer',
    };
  },
  subscribe(l: Listener): () => void {
    listeners.add(l);
    return () => listeners.delete(l);
  },
};
