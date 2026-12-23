export const MAX_RANGE_DAYS = 92;

export function isoDay(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

// The default end of a statement. The server counts days in its own time zone
// (UTC unless configured), so a payment made this evening west of UTC is
// already on tomorrow there: take the later of the two days.
export function lastDay(now: Date): string {
  const local = isoDay(now);
  const utc = now.toISOString().slice(0, 10);
  return utc > local ? utc : local;
}

// Both ends are included, as on the statement.
export function rangeError(from: string, to: string): string | null {
  if (!from || !to) return 'Choose both dates.';
  const days = (Date.parse(to) - Date.parse(from)) / 86_400_000 + 1;
  if (Number.isNaN(days)) return 'Choose both dates.';
  if (days < 1) return 'The end date is before the start date.';
  if (days > MAX_RANGE_DAYS) return `A statement covers at most ${MAX_RANGE_DAYS} days.`;
  return null;
}
