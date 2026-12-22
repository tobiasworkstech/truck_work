import { describe, expect, it } from 'vitest';
import { personLabel } from './person';

describe('personLabel', () => {
  it('prefers the name', () => {
    expect(personLabel('Bob', 'Driver', '22222222-2222')).toBe('Bob');
  });

  it('falls back to the role and short ID', () => {
    expect(personLabel(undefined, 'Driver', '22222222-2222')).toBe('Driver 22222222');
    expect(personLabel(' ', 'Customer', '11111111-1111')).toBe('Customer 11111111');
  });
});
