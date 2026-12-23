import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import React, { useRef, useState } from 'react';
import { payoutResource, Payout } from '../api/payouts';
import { driversApi } from '../api/dispatch';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { LoadMore } from '../components/LoadMore';
import { PayDialog } from '../components/PayDialog';
import { PaymentInfo } from '../components/PaymentInfo';
import { PayoutExpenses } from '../components/PayoutExpenses';
import { SearchableSelect } from '../components/SearchableSelect';
import { SuggestedCharge } from '../components/SuggestedCharge';
import {
  amountLocked,
  canReopen,
  cents,
  isProcessing,
  newIdempotencyKey,
  paymentView,
  PROCESSING_REFRESH_MS,
  showSimulatedNote,
  SIMULATED_NOTE,
  singleFlight,
  statusLabel,
  submitPayment,
} from '../util/payment';
import { formatCents, payoutTotalCents } from '../util/money';

const REFRESH_MS = 15000;
const PAGE_SIZE = 50;
const STATUS_FILTERS = ['draft', 'pending', 'processing', 'paid', 'payment_returned'];

export function Payouts() {
  const qc = useQueryClient();
  const [driverId, setDriverId] = useState('');
  const [jobId, setJobId] = useState('');
  const [amount, setAmount] = useState<number | ''>('');
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editAmount, setEditAmount] = useState<number | ''>('');
  const [statusFilter, setStatusFilter] = useState('');
  const once = useRef(singleFlight());
  // The open confirm step: the amount it shows and its key.
  const [confirm, setConfirm] = useState<{ id: string; amount: number; key: string; changed: boolean } | null>(null);
  const [payMessage, setPayMessage] = useState<string | null>(null);

  const q = useInfiniteQuery({
    queryKey: ['payouts', driverId, ...(statusFilter ? [statusFilter] : [])],
    queryFn: ({ pageParam }) =>
      payoutResource.list({
        driverId: driverId || undefined,
        status: statusFilter || undefined,
        cursor: pageParam,
        limit: PAGE_SIZE,
      }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    refetchInterval: (query) =>
      query.state.data?.pages.some((p) => p.items.some(isProcessing)) ? PROCESSING_REFRESH_MS : REFRESH_MS,
  });
  const { error, isLoading, dataUpdatedAt } = q;
  const loaded = q.data?.pages.flatMap((p) => p.items) ?? [];
  // Also filtered here, in case the list endpoint does not filter by status.
  const items = statusFilter ? loaded.filter((i) => i.status === statusFilter) : loaded;
  const hasPayments = loaded.some(showSimulatedNote);
  const refreshMs = loaded.some(isProcessing) ? PROCESSING_REFRESH_MS : REFRESH_MS;
  const confirming = loaded.find((p) => p.id === confirm?.id && p.payable && !isProcessing(p));
  // Paid or started elsewhere: drop the open confirm step for good.
  if (confirm && !confirming && q.data) setConfirm(null);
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
  const payMut = useMutation({
    mutationFn: ({ id, expected }: { id: string; expected: number }) => payoutResource.markPaid(id, expected),
    // Also after a refusal, so a changed total is on screen.
    onSettled: invalidate,
  });

  const reopenMut = useMutation({ mutationFn: payoutResource.reopen, onSettled: invalidate });
  const sendMut = useMutation({
    // Never queue a payment to be sent later.
    networkMode: 'always',
    mutationFn: ({ item, amount, key }: { item: Payout; amount: number; key: string }) =>
      submitPayment(
        item,
        () => payoutResource.pay(item.id, cents(amount), key),
        () => payoutResource.get(item.id),
      ),
    onSuccess: ({ record, message, amountChanged }) => {
      // Ask again with the new amount; only another click sends it.
      setConfirm(
        amountChanged && record
          ? { id: record.id, amount: payoutTotalCents(record) / 100, key: newIdempotencyKey(), changed: true }
          : null,
      );
      setPayMessage(message);
      // Stays pending until the list is fresh, so Pay is not offered twice.
      return invalidate();
    },
  });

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

  const handlePay = (p: Payout) => {
    const expected = payoutTotalCents(p);
    if (window.confirm(`Mark this settlement of ${formatCents(expected)} as Paid?`)) {
      payMut.mutate({ id: p.id, expected });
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
          <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
            {(hasPayments || statusFilter) && (
              <label className="inline-field">
                Show status
                <select value={statusFilter} onChange={(e) => setStatusFilter(e.target.value)}>
                  <option value="">All</option>
                  {STATUS_FILTERS.map((s) => (
                    <option key={s} value={s}>
                      {statusLabel(s)}
                    </option>
                  ))}
                </select>
              </label>
            )}
            <AutoRefresh intervalMs={refreshMs} lastUpdatedAt={dataUpdatedAt} />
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
        <ErrorBox error={reopenMut.error} />
        {payMessage && <div className="banner" role="alert">{payMessage}</div>}
        {isLoading ? (
          <p className="muted" style={{ padding: 24, textAlign: 'center' }}>Loading…</p>
        ) : items.length === 0 ? (
          <div style={{ padding: 48, textAlign: 'center' }}>
            <div style={{ fontSize: 48, opacity: 0.4 }}>💵</div>
            <div style={{ marginTop: 12 }}>{statusFilter ? 'No settlements with this status.' : 'No settlements yet.'}</div>
          </div>
        ) : (
          <table className="stack-table">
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
                const editable = (item.status === 'draft' || item.status === 'pending') && item.kind !== 'expenses';
                const locked = Boolean(item.payment) && amountLocked(item.status);
                const view = paymentView(item);
                const badgeClass =
                  item.status === 'paid' ? 'completed' :
                  item.status === 'pending' ? 'pending' :
                  item.status === 'draft' ? 'accepted' :
                  item.status === 'processing' || item.status === 'payment_returned' ? item.status : 'rejected';
                return (
                  <tr key={item.id}>
                    <td data-label="Payout"><code>{item.id.slice(0, 8)}…</code></td>
                    <td data-label="Driver"><code>{item.driver_id.slice(0, 8)}…</code></td>
                    <td data-label="Job">{item.job_id ? <code>{item.job_id.slice(0, 8)}…</code> : <span className="muted">—</span>}</td>
                    <td data-label="Amount" style={{ textAlign: 'right', fontWeight: 600 }}>
                      {isEditing ? (
                        <input
                          type="number"
                          step="0.01"
                          min="0"
                          aria-label="Payout amount"
                          value={editAmount}
                          disabled={locked}
                          onChange={(e) =>
                            setEditAmount(e.target.value ? Number(e.target.value) : '')
                          }
                          style={{ width: 100, textAlign: 'right' }}
                          autoFocus
                        />
                      ) : (
                        `$${item.amount.toFixed(2)}`
                      )}
                      {item.kind === 'expenses' && <div className="muted expense-only">Expenses only</div>}
                      <PayoutExpenses payout={item} />
                      <SuggestedCharge
                        cents={item.detention_suggested_cents}
                        minutes={item.detention_minutes}
                        amount={item.amount}
                        editable={editable}
                        locked={locked}
                        onFill={(value) => {
                          setEditingId(item.id);
                          setEditAmount(value);
                        }}
                      />
                    </td>
                    <td data-label="Status">
                      <span className={`badge ${badgeClass}`}>{statusLabel(item.status)}</span>
                      <PaymentInfo resource="payouts" record={item} />
                    </td>
                    <td style={{ textAlign: 'right' }}>
                      {isEditing ? (
                        <>
                          <button
                            type="button"
                            style={{ padding: '4px 10px', fontSize: 12, marginRight: 6 }}
                            onClick={() => submitEdit(item.id)}
                            disabled={setAmountMut.isPending || locked}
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
                          {canReopen(item) && (
                            <button
                              type="button"
                              className="secondary"
                              style={{ padding: '4px 10px', fontSize: 12, marginRight: 6 }}
                              disabled={reopenMut.isPending}
                              onClick={() => {
                                if (window.confirm('Reopen this payout so it can be edited?')) reopenMut.mutate(item.id);
                              }}
                            >
                              Reopen
                            </button>
                          )}
                          {(editable || locked) && (
                            <button
                              type="button"
                              className="secondary"
                              disabled={locked}
                              style={{ padding: '4px 10px', fontSize: 12, marginRight: 6 }}
                              onClick={() => startEdit(item)}
                            >
                              Set amount
                            </button>
                          )}
                          {item.payable && view !== 'processing' && (
                            <button
                              type="button"
                              style={{ padding: '4px 10px', fontSize: 12 }}
                              disabled={sendMut.isPending}
                              onClick={() => {
                                setPayMessage(null);
                                setConfirm({ id: item.id, amount: payoutTotalCents(item) / 100, key: newIdempotencyKey(), changed: false });
                              }}
                            >
                              {view === 'failed' || view === 'returned' ? 'Try again' : 'Pay'}
                            </button>
                          )}
                          {item.awaiting_completion && item.status === 'pending' && (
                            <span className="muted" style={{ fontSize: 12 }}>
                              Payable after the job is completed
                            </span>
                          )}
                          {/* Without simulated payments staff record the payment by hand. */}
                          {!item.payable && !item.payment && !item.awaiting_completion &&
                            item.status === 'pending' && payoutTotalCents(item) > 0 && (
                            <button
                              type="button"
                              style={{ padding: '4px 10px', fontSize: 12 }}
                              onClick={() => handlePay(item)}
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
        {hasPayments && <p className="muted sim-note">{SIMULATED_NOTE}</p>}
        <LoadMore
          shown={items.length || (q.hasNextPage ? loaded.length : 0)}
          hasMore={Boolean(q.hasNextPage)}
          isLoading={q.isFetchingNextPage}
          onMore={() => q.fetchNextPage()}
        />
      </div>
      {confirm && confirming && (
        <PayDialog
          key={confirm.key}
          amount={confirm.amount}
          changed={confirm.changed}
          expensesCents={confirming.expenses_cents}
          subject={`to the driver for payout ${confirming.id.slice(0, 8)}`}
          sending={sendMut.isPending}
          onConfirm={() => once.current(() => sendMut.mutateAsync({ item: confirming, amount: confirm.amount, key: confirm.key }))}
          onClose={() => setConfirm(null)}
        />
      )}
    </>
  );
}
