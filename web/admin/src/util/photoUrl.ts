// ticket-svc photo URLs arrive in one of two forms: absolute
// (http://ticket-svc/tickets/…) or relative (/tickets/… or
// /api/tickets/tickets/…). All of them are served through the gateway, so the
// cookie session (or bearer) applies and CORS stays clean.
export function photoUrl(url: string, gateway: string): string {
  const path = url.replace(/^(https?:)?\/\/[^/]+/i, '').replace(/^(?!\/)/, '/');
  if (path.startsWith('/api/')) return `${gateway}${path}`;
  if (path.startsWith('/tickets/')) return `${gateway}/api/tickets${path}`;
  return url;
}
