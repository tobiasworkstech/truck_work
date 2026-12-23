import type { IncidentKind } from '../api/incidents';

const KIND_LABELS: Record<IncidentKind, string> = {
  delay: 'Delay',
  breakdown: 'Breakdown',
  site_closed: 'Site closed',
  load_refused: 'Load refused',
  other: 'Other',
};

export function incidentKindLabel(kind: string): string {
  return KIND_LABELS[kind as IncidentKind] ?? kind.replace(/_/g, ' ');
}

// Text for the menu badge; null hides it.
export function countBadge(n: number, more: boolean): string | null {
  if (n === 0) return null;
  return more ? `${n}+` : String(n);
}
