// Money is handled as integer cents. Floats from older fields are rounded to
// cents once, on the way in.
export function toCents(amount: number): number {
  return Math.round(amount * 100);
}

export function formatCents(cents: number | null | undefined): string {
  if (cents == null || !Number.isFinite(cents)) return '—';
  const abs = Math.abs(Math.round(cents));
  const rest = abs % 100;
  return `${cents < 0 ? '−' : ''}$${(abs - rest) / 100}.${String(rest).padStart(2, '0')}`;
}

// Typed dollars to cents without going through a float; null if not an amount.
export function parseCents(text: string): number | null {
  const m = /^\s*([+-])?(\d{1,9})(?:\.(\d{1,2}))?\s*$/.exec(text);
  if (!m) return null;
  const cents = Number(m[2]) * 100 + Number((m[3] ?? '').padEnd(2, '0'));
  return m[1] === '-' ? -cents : cents;
}

// What a payout actually pays: the amount plus approved expenses.
export function payoutTotalCents(p: { amount: number; total_cents?: number | null; expenses_cents?: number | null }): number {
  return p.total_cents ?? toCents(p.amount) + (p.expenses_cents ?? 0);
}
