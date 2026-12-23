import type { Inspection, InspectionItem } from '../api/trucks';

const ITEM_LABELS: Record<string, string> = {
  brakes: 'Brakes',
  tires: 'Tires',
  lights: 'Lights',
  steering: 'Steering',
  mirrors: 'Mirrors',
  horn: 'Horn',
  fluids: 'Fluids',
  load_securement: 'Load securement',
  coupling: 'Coupling',
  emergency_equipment: 'Emergency equipment',
};

export function itemLabel(code: string): string {
  return ITEM_LABELS[code] ?? code.replace(/_/g, ' ');
}

export function failedItems(i: Inspection): InspectionItem[] {
  return (i.items ?? []).filter((item) => item.ok === false);
}

export function hasDefects(i: Inspection): boolean {
  return Boolean(i.unsafe) || failedItems(i).length > 0;
}

export function inspectionTime(i: Inspection): string {
  const at = i.created_at ?? i.at;
  return at ? new Date(at).toLocaleString() : 'Time not recorded';
}
