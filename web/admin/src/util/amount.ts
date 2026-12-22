// Mirrors the invoice-svc rule: above 0, at most two decimals.
export function isValidAmount(value: number | ''): boolean {
  return value !== '' && value > 0 && /^\d+(\.\d{1,2})?$/.test(String(value));
}

export function canSetInvoiceAmount(status: string): boolean {
  return status === 'draft' || status === 'pending';
}
