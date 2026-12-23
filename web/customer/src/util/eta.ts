export interface Eta {
  job_id: string;
  target?: 'pickup' | 'dropoff';
  eta_at?: string;
  remaining_meters?: number;
  remaining_seconds?: number;
  source?: 'osrm' | 'estimate';
  position_at?: string;
  stale?: boolean;
}

// The only statuses in which the truck is on the road, so worth asking about.
export function isEnRoute(status: string | undefined): boolean {
  return status === 'en_route' || status === 'en_route_dropoff';
}

export function agoText(iso: string, now: number): string {
  const minutes = Math.max(0, Math.floor((now - Date.parse(iso)) / 60_000));
  if (minutes < 1) return 'less than a minute ago';
  if (minutes < 60) return `${minutes} min ago`;
  const h = Math.floor(minutes / 60);
  return `${h} h ${minutes % 60} min ago`;
}

export interface ArrivalText {
  stale: boolean;
  text: string;
}

// An old position gives no arrival time, only how old it is.
export function arrivalText(
  eta: Eta,
  now: number,
  time: (d: Date) => string = (d) => d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }),
): ArrivalText | null {
  if (eta.stale) {
    const at = eta.position_at;
    return {
      stale: true,
      text: at && !Number.isNaN(Date.parse(at)) ? `Last position ${agoText(at, now)}` : 'No recent position',
    };
  }
  const arrives = eta.eta_at ? new Date(eta.eta_at) : null;
  if (!arrives || Number.isNaN(arrives.getTime())) return null;
  const where = eta.target ? ` at ${eta.target}` : '';
  return { stale: false, text: `Arriving${where} about ${time(arrives)}` };
}
