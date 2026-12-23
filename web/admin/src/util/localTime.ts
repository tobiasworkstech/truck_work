// Value for <input type="datetime-local">, in the browser's time zone.
export function toLocalInput(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const local = new Date(d.getTime() - d.getTimezoneOffset() * 60_000);
  return local.toISOString().slice(0, 16);
}

// The time to send on approve: undefined keeps the requested time.
export function changedTime(input: string, requestedFor: string): string | undefined {
  if (!input || input === toLocalInput(requestedFor)) return undefined;
  const d = new Date(input);
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
}
