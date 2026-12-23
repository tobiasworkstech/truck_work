// Reason codes accepted by dispatch-svc, and the labels shown for them.
export const CANCEL_REASONS = [
  { value: 'customer_request', label: 'Customer request' },
  { value: 'weather', label: 'Weather' },
  { value: 'site_closed', label: 'Site closed' },
  { value: 'no_driver', label: 'No driver' },
  { value: 'duplicate', label: 'Duplicate' },
  { value: 'other', label: 'Other' },
];

const OTHER_LABELS: Record<string, string> = {
  too_far: 'Too far',
  schedule_conflict: 'Schedule conflict',
  vehicle_issue: 'Vehicle issue',
  hours: 'Working hours',
  offer_expired: 'Offer expired',
  reassigned: 'Reassigned to another driver',
};

export const MAX_REASON_LENGTH = 500;

export function reasonLabel(code: string): string {
  return CANCEL_REASONS.find((r) => r.value === code)?.label ?? OTHER_LABELS[code] ?? code;
}

// A decline reason is free text and required.
export function declineReasonError(text: string): string | null {
  const t = text.trim();
  if (!t) return 'Give a reason; the customer sees it.';
  if (t.length > MAX_REASON_LENGTH) return `Keep the reason under ${MAX_REASON_LENGTH} characters.`;
  return null;
}
