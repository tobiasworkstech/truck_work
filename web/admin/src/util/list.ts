// The rows of a list answer: either a bare array or an envelope under one of
// the given keys. Anything else is an empty list.
export function listOf<T>(raw: unknown, ...keys: string[]): T[] {
  if (Array.isArray(raw)) return raw as T[];
  if (raw && typeof raw === 'object') {
    for (const key of keys) {
      const v = (raw as Record<string, unknown>)[key];
      if (Array.isArray(v)) return v as T[];
    }
  }
  return [];
}

export function cursorOf(raw: unknown): string | undefined {
  const c = (raw as { next_cursor?: unknown } | null)?.next_cursor;
  return typeof c === 'string' && c ? c : undefined;
}
