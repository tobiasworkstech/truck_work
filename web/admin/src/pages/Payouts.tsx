import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import React, { useState } from 'react';
import { payoutResource, Payout } from '../api/payouts';
import { driversApi } from '../api/dispatch';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { LoadMore } from '../components/LoadMore';
import { SearchableSelect } from '../components/SearchableSelect';

const REFRESH_MS = 15000;
const PAGE_SIZE = 50;

export function Payouts() {
  const qc = useQueryClient();
  const [driverId, setDriverId] = useState('');
  const [jobId, setJobId] = useState('');
  const [amount, setAmount] = useState<number | ''>('');
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editAmount, setEditAmount] = useState<number | ''>('');

  const q = useInfiniteQuery({
    queryKey: ['payouts', driverId],
    queryFn: ({ pageParam }) =>
      payoutResource.list({ driverId: driverId || undefined, cursor: pageParam, limit: PAGE_SIZE }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    refetchInterval: REFRESH_MS,
  });
  const { error, isLoading, dataUpdatedAt } = q;
  const items = q.data?.pages.flatMap((p) => p.items) ?? [];
  const { data: drivers } = useQuery({
    queryKey: ['drivers'],
    queryFn: () => driversApi.list(),
  });

  const invalidate = () => qc.invalidateQueries({ queryKey: ['payouts'] });

  const createMut = useMutation({ mutationFn: payoutResource.create, onSuccess: invalidate });
  const setAmountMut = useMutation({
    mutationFn: ({ id, amount }: { id: string; amount: number }) =>
      payoutResource.setAmount(id, amount),
    onSuccess: () => {
      setEditingId(null);
      setEditAmount('');
      invalidate();
    },
  });
  const payMut = useMutation({ mutationFn: payoutResource.markPaid, onSuccess: invalidate });

  const handleCreate = (e: React.FormEvent) => {
    e.preventDefault();
    if (amount === '' || !driverId) return;
    createMut.mutate({
      driver_id: driverId,
      job_id: jobId || undefined,
      amount: Number(amount),
    });
    setJobId('');
    setAmount('');
  };

  const handlePay = (id: string) => {
    if (window.confirm('Mark this settlement as Paid?')) {
      payMut.mutate(id);
    }
  };

  const startEdit = (p: Payout) => {
    setEditingId(p.id);
    setEditAmount(p.amount || '');
  };

  const submitEdit = (id: string) => {
    if (editAmount === '' || Number(editAmount) < 0) return;
    setAmountMut.mutate({ id, amount: Number(editAmount) });
  };

  return (
    <>
      <div className="card">
        <h2>Generate Driver Settlement (ad-hoc)</h2>
        <p className="muted" style={{ fontSize: 12, marginTop: 0 }}>
          Use this for one-off payouts not tied to a completed job. Job-based payouts
          are auto-drafted from <code>jobs.completed</code> and appear below as{' '}
          <strong>DRAFT</strong> — set the amount inline to move them to PENDING.
        </p>
        <ErrorBox error={createMut.error} />
        <form onSubmit={handleCreate}>
          <div className="field">
            <label>Driver</label>
            <SearchableSelect
              value={driverId}
              onChange={setDriverId}
              placeholder="Select a driver"
              required
              options={(drivers || []).map((d) => ({
                value: d.id,
                label: `${d.name} (${d.id.slice(0, 8)})`,
              }))}
            />
          </div>
          <div className="field">
            <label>Job ID (Optional)</label>
            <input
              value={jobId}
              onChange={(e) => setJobId(e.target.value)}
              placeholder="Job UUID"
            />
          </div>
          <div className="field">
            <label>Amount ($)</label>
            <input
              type="number"
              step="0.01"
              value={amount}
              onChange={(e) => setAmount(e.target.value ? Number(e.target.value) : '')}
              required
            />
          </div>
          <button type="submit" disabled={createMut.isPending || amount === '' || !driverId}>
            Generate Payout
          </button>
        </form>
      </div>

      <div className="card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 16, gap: 10, flexWrap: 'wrap' }}>
          <h2 style={{ margin: 0 }}>Settlements</h2>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={dataUpdatedAt} />
            {q.data && (
              <span className="muted" style={{ fontSize: 12 }}>
                {items.length}{q.hasNextPage ? '+' : ''} shown
              </span>
            )}
          </div>
        </div>
        <ErrorBox error={error} />
        <ErrorBox error={payMut.error} />
        <ErrorBox error={setAmountMut.error} />
        {isLoading ? (
          <p className="muted" style={{ padding: 24, textAlign: 'center' }}>Loading…</p>
        ) : items.length === 0 ? (
          <div style={{ padding: 48, textAlign: 'center' }}>
            <div style={{ fontSize: 48, opacity: 0.4 }}>💵</div>
            <div style={{ marginTop: 12 }}>No settlements yet.</div>
          </div>
        ) : (
          <table>
            <thead>
              <tr>
                <th>Payout ID</th>
                <th>Driver</th>
                <th>Job</th>
                <th style={{ textAlign: 'right' }}>Amount</th>
                <th>Status</th>
                <th style={{ textAlign: 'right', width: 180 }}></th>
              </tr>
            </thead>
            <tbody>
              {items.map((item) => {
                const isEditing = editingId === item.id;
                const editable = item.status === 'draft' || item.status === 'pending';
                const badgeClass =
                  item.status === 'paid' ? 'completed' :
                  item.status === 'pending' ? 'pending' :
                  item.status === 'draft' ? 'accepted' : 'rejected';
                return (
                  <tr key={item.id}>
                    <td><code>{item.id.slice(0, 8)}…</code></td>
                    <td><code>{item.driver_id.slice(0, 8)}…</code></td>
                    <td>{item.job_id ? <code>{item.job_id.slice(0, 8)}…</code> : <span className="muted">—</span>}</td>
                    <td style={{ textAlign: 'right', fontWeight: 600 }}>
                      {isEditing ? (
                        <input
                          type="number"
                          step="0.01"
                          min="0"
                          value={editAmount}
                          onChange={(e) =>
                            setEditAmount(e.target.value ? Number(e.target.value) : '')
                          }
                          style={{ width: 100, textAlign: 'right' }}
                          autoFocus
                        />
                      ) : (
                        `$${item.amount.toFixed(2)}`
                      )}
                    </td>
                    <td><span className={`badge ${badgeClass}`}>{item.status}</span></td>
                    <td style={{ textAlign: 'right' }}>
                      {isEditing ? (
                        <>
                          <button
                            type="button"
                            style={{ padding: '4px 10px', fontSize: 12, marginRight: 6 }}
                            onClick={() => submitEdit(item.id)}
                            disabled={setAmountMut.isPending}
                          >
                            Save
                          </button>
                          <button
                            type="button"
                            className="secondary"
                            style={{ padding: '4px 10px', fontSize: 12 }}
                            onClick={() => {
                              setEditingId(null);
                              setEditAmount('');
                            }}
                          >
                            Cancel
                          </button>
                        </>
                      ) : (
                        <>
                          {editable && (
                            <button
                              type="button"
                              className="secondary"
                              style={{ padding: '4px 10px', fontSize: 12, marginRight: 6 }}
                              onClick={() => startEdit(item)}
                            >
                              Set amount
                            </button>
                          )}
                          {item.status === 'pending' && item.amount > 0 && (
                            <button
                              type="button"
                              style={{ padding: '4px 10px', fontSize: 12 }}
                              onClick={() => handlePay(item.id)}
                              disabled={payMut.isPending}
                            >
                              Mark paid
                            </button>
                          )}
                        </>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
        <LoadMore
          shown={items.length}
          hasMore={Boolean(q.hasNextPage)}
          isLoading={q.isFetchingNextPage}
          onMore={() => q.fetchNextPage()}
        />
      </div>
    </>
  );
}
