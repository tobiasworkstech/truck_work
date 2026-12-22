import { describe, expect, it } from 'vitest';
import { canSetInvoiceAmount, isValidAmount } from './amount';

describe('invoice amount rules', () => {
  it('accepts positive amounts in whole cents', () => {
    for (const v of [0.01, 5, 19.99]) expect(isValidAmount(v)).toBe(true);
    for (const v of ['' as const, 0, -1, 1.005]) expect(isValidAmount(v)).toBe(false);
  });

  it('allows editing only draft and pending invoices', () => {
    expect(canSetInvoiceAmount('draft')).toBe(true);
    expect(canSetInvoiceAmount('pending')).toBe(true);
    expect(canSetInvoiceAmount('paid')).toBe(false);
  });
});
