// Extract a coordinate (and optional label) from any of the common
// public URL shapes that Google Maps and Apple Maps emit when you tap
// "Share" or copy from the address bar. We're intentionally permissive:
// a successful parse means "we found two finite numbers that look like
// lat/lng in WGS84"; the caller decides whether to trust it.

export interface ParsedMapsLocation {
  lat: number;
  lng: number;
  label?: string;
  source: 'google' | 'apple' | 'plain';
}

const LAT_RANGE = (n: number) => Number.isFinite(n) && n >= -90  && n <= 90;
const LNG_RANGE = (n: number) => Number.isFinite(n) && n >= -180 && n <= 180;

function decodePlus(s: string): string {
  // Both providers replace spaces with '+' in some place-name slots; we
  // want plain text back for the address field.
  try {
    return decodeURIComponent(s.replace(/\+/g, ' '));
  } catch {
    return s;
  }
}

export function parseMapsUrl(input: string): ParsedMapsLocation | null {
  const raw = input.trim();
  if (!raw) return null;

  // Plain "lat,lng" — useful for pasting copied coords directly.
  const plain = raw.match(/^\s*(-?\d+(?:\.\d+)?)\s*,\s*(-?\d+(?:\.\d+)?)\s*$/);
  if (plain) {
    const lat = parseFloat(plain[1]);
    const lng = parseFloat(plain[2]);
    if (LAT_RANGE(lat) && LNG_RANGE(lng)) {
      return { lat, lng, source: 'plain' };
    }
  }

  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return null;
  }

  const host = url.hostname.toLowerCase();
  const isGoogle = host.includes('google.') || host === 'goo.gl' || host === 'maps.app.goo.gl';
  const isApple = host.includes('maps.apple.com');

  // ── Google Maps ────────────────────────────────────────────────────────
  if (isGoogle) {
    // /maps/place/<label>/@lat,lng,zoom — the "@…" segment is the most
    // reliable signal of a viewport center, so prefer it over ?q=.
    const at = url.pathname.match(/@(-?\d+(?:\.\d+)?),(-?\d+(?:\.\d+)?)/);
    if (at) {
      const lat = parseFloat(at[1]);
      const lng = parseFloat(at[2]);
      if (LAT_RANGE(lat) && LNG_RANGE(lng)) {
        // Pull a label from /maps/place/<label>/ if present.
        const place = url.pathname.match(/\/maps\/place\/([^/]+)/);
        return {
          lat, lng,
          label: place ? decodePlus(place[1]) : undefined,
          source: 'google',
        };
      }
    }
    // ?q=lat,lng | ?query=lat,lng | ?ll=lat,lng
    for (const key of ['q', 'query', 'll', 'center']) {
      const v = url.searchParams.get(key);
      if (!v) continue;
      const m = v.match(/^(-?\d+(?:\.\d+)?),(-?\d+(?:\.\d+)?)/);
      if (m) {
        const lat = parseFloat(m[1]);
        const lng = parseFloat(m[2]);
        if (LAT_RANGE(lat) && LNG_RANGE(lng)) {
          return { lat, lng, source: 'google' };
        }
      }
    }
    // Short URLs (maps.app.goo.gl, goo.gl/maps) can't be resolved
    // client-side — they 302 to the canonical URL. Surface that explicitly.
    if (host === 'maps.app.goo.gl' || host === 'goo.gl') {
      return null;
    }
  }

  // ── Apple Maps ─────────────────────────────────────────────────────────
  if (isApple) {
    // ?ll=lat,lng is the canonical share format; ?sll= is the secondary
    // (used when the link points at a search result rather than a pin).
    for (const key of ['ll', 'sll', 'spn-ll']) {
      const v = url.searchParams.get(key);
      if (!v) continue;
      const m = v.match(/^(-?\d+(?:\.\d+)?),(-?\d+(?:\.\d+)?)/);
      if (m) {
        const lat = parseFloat(m[1]);
        const lng = parseFloat(m[2]);
        if (LAT_RANGE(lat) && LNG_RANGE(lng)) {
          const label = url.searchParams.get('q') || url.searchParams.get('address') || undefined;
          return { lat, lng, label: label ? decodePlus(label) : undefined, source: 'apple' };
        }
      }
    }
  }

  // ── Fallback: any "@lat,lng" or "?lat=&lon=" anywhere in the URL ──────
  const anyAt = url.href.match(/[@?](-?\d{1,3}\.\d+),(-?\d{1,3}\.\d+)/);
  if (anyAt) {
    const lat = parseFloat(anyAt[1]);
    const lng = parseFloat(anyAt[2]);
    if (LAT_RANGE(lat) && LNG_RANGE(lng)) {
      return { lat, lng, source: isApple ? 'apple' : isGoogle ? 'google' : 'plain' };
    }
  }

  return null;
}
