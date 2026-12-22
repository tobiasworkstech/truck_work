import { describe, expect, it } from 'vitest';
import { financeBadgeClass, indexByJobId } from './jobFinance';

describe('indexByJobId', () => {
  it('maps records by job_id and skips null job_ids', () => {
    const m = indexByJobId([
      { job_id: 'a', created_at: '2026-06-01T00:00:00Z', status: 'draft' },
      { job_id: null, created_at: '2026-06-02T00:00:00Z', status: 'paid' },
      { job_id: 'b', created_at: '2026-06-03T00:00:00Z', status: 'pending' },
    ]);
    expect(m.size).toBe(2);
    expect(m.get('a')?.status).toBe('draft');
    expect(m.get('b')?.status).toBe('pending');
  });

  it('keeps the newest record when a job has several', () => {
    const m = indexByJobId([
      { job_id: 'a', created_at: '2026-06-01T00:00:00Z', status: 'draft' },
      { job_id: 'a', created_at: '2026-06-05T00:00:00Z', status: 'paid' },
      { job_id: 'a', created_at: '2026-06-03T00:00:00Z', status: 'pending' },
    ]);
    expect(m.get('a')?.status).toBe('paid');
  });

  it('returns an empty map for no input', () => {
    expect(indexByJobId([]).size).toBe(0);
  });
});

describe('financeBadgeClass', () => {
  it.each([
    ['paid', 'completed'],
    ['pending', 'pending'],
    ['draft', 'accepted'],
    ['cancelled', 'rejected'],
    ['anything-else', 'rejected'],
  ])('%s → %s', (status, cls) => {
    expect(financeBadgeClass(status)).toBe(cls);
  });
});
