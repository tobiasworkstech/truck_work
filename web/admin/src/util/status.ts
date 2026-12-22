// Status values are snake_case on the wire.
export function statusText(status: string): string {
  return status.replace(/_/g, ' ');
}

// Jobs a driver has taken on and not yet finished.
const IN_FLIGHT = ['accepted', 'en_route', 'on_site', 'en_route_dropoff'] as const;

export function jobsInFlight(countByStatus: Partial<Record<string, number>>): number {
  return IN_FLIGHT.reduce((sum, s) => sum + (countByStatus[s] ?? 0), 0);
}
