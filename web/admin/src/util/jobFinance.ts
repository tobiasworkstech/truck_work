// Join helpers for showing invoice/payout state on the Jobs list.
// Both invoice-svc and payout-svc key their records by job_id, so the
// Jobs table joins client-side: one list fetch per service, indexed
// here by job_id.

export interface JobLinked {
  job_id: string | null;
  created_at: string;
}

// indexByJobId maps job_id → record. Records without a job_id (manual
// invoices/payouts) are skipped. If a job somehow has several records
// (e.g. a manual invoice next to the auto-draft), the newest created_at
// wins — that's the one an admin acted on last.
export function indexByJobId<T extends JobLinked>(items: T[]): Map<string, T> {
  const byJob = new Map<string, T>();
  for (const item of items) {
    if (!item.job_id) continue;
    const existing = byJob.get(item.job_id);
    if (!existing || item.created_at > existing.created_at) {
      byJob.set(item.job_id, item);
    }
  }
  return byJob;
}

// financeBadgeClass mirrors the Payouts page mapping so the same
// status renders the same color everywhere: paid=green, pending=amber,
// draft=blue, anything else (cancelled, …) red.
export function financeBadgeClass(status: string): string {
  switch (status) {
    case 'paid':
      return 'completed';
    case 'pending':
      return 'pending';
    case 'draft':
      return 'accepted';
    case 'processing':
    case 'payment_returned':
      return status;
    default:
      return 'rejected';
  }
}
