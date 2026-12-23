import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import React, { useState } from 'react';
import { invoiceResource } from '../api/invoices';
import { customersApi } from '../api/dispatch';
import { downloadAuthed } from '../api/downloads';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { HeldNote } from '../components/HeldNote';
import { LoadMore } from '../components/LoadMore';
import { PaymentInfo } from '../components/PaymentInfo';
import { SearchableSelect } from '../components/SearchableSelect';
import { SuggestedCharge } from '../components/SuggestedCharge';
import { canSetInvoiceAmount, isValidAmount } from '../util/amount';
import {
  amountLocked,
  canReopen,
  isProcessing,
  PROCESSING_REFRESH_MS,
  showSimulatedNote,
  SIMULATED_NOTE,
  statusLabel,
} from '../util/payment';

const REFRESH_MS = 15000;
const PAGE_SIZE = 50;
const STATUS_FILTERS = ['draft', 'pending', 'processing', 'paid', 'payment_returned', 'overdue', 'cancelled'];

export function Invoices() {
  const qc = useQueryClient();
  const [customerId, setCustomerId] = useState('');
  const [jobId, setJobId] = useState('');
  const [amount, setAmount] = useState<number | ''>('');
  const [status, setStatus] = useState('pending');
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editAmount, setEditAmount] = useState<number | ''>('');
  const [statusFilter, setStatusFilter] = useState('');

  const q = useInfiniteQuery({
    queryKey: ['invoices', customerId, ...(statusFilter ? [statusFilter] : [])],
    queryFn: ({ pageParam }) =>
      invoiceResource.list({
        customerId: customerId || undefined,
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
  const { data: customers } = useQuery({
    queryKey: ['customers'],
    queryFn: () => customersApi.list(),
  });

  const createMut = useMutation({
    mutationFn: invoiceResource.create,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['invoices'] });
    },
  });

  const stopEdit = () => {
    setEditingId(null);
    setEditAmount('');
  };
  const setAmountMut = useMutation({
    mutationFn: ({ id, amount }: { id: string; amount: number }) =>
      invoiceResource.setAmount(id, amount),
    onSuccess: () => {
      stopEdit();
      qc.invalidateQueries({ queryKey: ['invoices'] });
    },
  });

  const reopenMut = useMutation({
    mutationFn: invoiceResource.reopen,
    onSettled: () => qc.invalidateQueries({ queryKey: ['invoices'] }),
  });

  const handleCreate = (e: React.FormEvent) => {
    e.preventDefault();
    if (amount === '') return;
    createMut.mutate({
      customer_id: customerId || undefined,
      job_id: jobId || undefined,
      amount: Number(amount),
      status,
    });
    setJobId('');
    setAmount('');
    // Intentionally keep customerId to continue viewing their invoices!
  };

  return (
    <>
      <div className="card">
        <h2>Generate Invoice</h2>
        <ErrorBox error={createMut.error} />
        <form onSubmit={handleCreate}>
          <div className="field">
            <label>Customer</label>
            <SearchableSelect
              value={customerId}
              onChange={setCustomerId}
              placeholder="Select a customer"
              required
              options={(customers || []).map((c) => ({
                value: c.id,
                label: `${c.name} (${c.id.slice(0, 8)})`,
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
          <div className="field">
            <label>Status</label>
            <SearchableSelect
              value={status}
              onChange={setStatus}
              options={[
                { value: 'pending', label: 'Pending' },
                { value: 'paid', label: 'Paid' },
                { value: 'overdue', label: 'Overdue' },
              ]}
            />
          </div>
          <button type="submit" disabled={createMut.isPending || amount === ''}>
            Generate Invoice
          </button>
        </form>
      </div>

      <div className="card">
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 16, gap: 10, flexWrap: 'wrap' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <h2 style={{ margin: 0 }}>Invoices</h2>
            <AutoRefresh intervalMs={refreshMs} lastUpdatedAt={dataUpdatedAt} />
            {q.data && (
              <span className="muted" style={{ fontSize: 12 }}>
                {items.length}{q.hasNextPage ? '+' : ''} shown
              </span>
            )}
          </div>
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
          <button
            className="secondary"
            style={{ padding: '6px 14px', fontSize: 12 }}
            onClick={() => downloadAuthed('/api/invoices/invoices/export/csv', 'invoices.csv').catch(alert)}
          >
            Export CSV
          </button>
        </div>

        <ErrorBox error={error} />
        <ErrorBox error={setAmountMut.error} />
        <ErrorBox error={reopenMut.error} />
        {isLoading ? (
          <p className="muted" style={{ padding: 24, textAlign: 'center' }}>Loading…</p>
        ) : items.length === 0 ? (
          <div style={{ padding: 48, textAlign: 'center' }}>
            <div style={{ fontSize: 48, opacity: 0.4 }}>📄</div>
            <div style={{ marginTop: 12 }}>{statusFilter ? 'No invoices with this status.' : 'No invoices yet.'}</div>
            {!statusFilter && <div className="muted" style={{ fontSize: 13, marginTop: 4 }}>Generate one with the form above.</div>}
          </div>
        ) : (
          <table className="stack-table">
            <thead>
              <tr>
                <th>Invoice ID</th>
                <th>Customer</th>
                <th style={{ textAlign: 'right' }}>Amount</th>
                <th>Status</th>
                <th style={{ textAlign: 'right', width: 180 }}></th>
              </tr>
            </thead>
            <tbody>
              {items.map((item) => {
                const badgeClass =
                  item.status === 'paid' ? 'completed' :
                  item.status === 'pending' ? 'pending' :
                  item.status === 'draft' ? 'accepted' :
                  item.status === 'processing' || item.status === 'payment_returned' ? item.status : 'rejected';
                const isEditing = editingId === item.id;
                const held = Boolean(item.on_hold);
                const locked = held || (Boolean(item.payment) && amountLocked(item.status));
                return (
                  <tr key={item.id}>
                    <td data-label="Invoice"><code>{item.id.slice(0, 8)}…</code></td>
                    <td data-label="Customer">
                      {item.customer_id
                        ? (customers?.find((c) => c.id === item.customer_id)?.name || <code className="muted">{item.customer_id.slice(0, 8)}…</code>)
                        : <span className="muted">—</span>}
                    </td>
                    <td data-label="Amount" style={{ textAlign: 'right', fontWeight: 600 }}>
                      {isEditing ? (
                        <input
                          type="number"
                          step="0.01"
                          min="0.01"
                          aria-label="Invoice amount"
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
                      <SuggestedCharge
                        cents={item.detention_suggested_cents}
                        minutes={item.detention_minutes}
                        amount={item.amount}
                        editable={canSetInvoiceAmount(item.status)}
                        locked={locked}
                        onFill={(value) => {
                          setEditingId(item.id);
                          setEditAmount(value);
                        }}
                      />
                    </td>
                    <td data-label="Status">
                      <span className={`badge ${badgeClass}`}>{statusLabel(item.status)}</span>
                      <HeldNote held={held} disputed={item.disputed} />
                      <PaymentInfo resource="invoices" record={item} />
                    </td>
                    <td style={{ textAlign: 'right' }}>
                      {isEditing ? (
                        <>
                          <button
                            type="button"
                            style={{ padding: '4px 10px', fontSize: 12, marginRight: 6 }}
                            onClick={() => setAmountMut.mutate({ id: item.id, amount: Number(editAmount) })}
                            disabled={setAmountMut.isPending || locked || !isValidAmount(editAmount)}
                          >
                            Save
                          </button>
                          <button
                            type="button"
                            className="secondary"
                            style={{ padding: '4px 10px', fontSize: 12 }}
                            onClick={stopEdit}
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
                                if (window.confirm('Reopen this invoice so it can be edited?')) reopenMut.mutate(item.id);
                              }}
                            >
                              Reopen
                            </button>
                          )}
                          {(canSetInvoiceAmount(item.status) || locked) && (
                            <button
                              type="button"
                              className="secondary"
                              disabled={locked}
                              style={{ padding: '4px 10px', fontSize: 12, marginRight: 6 }}
                              onClick={() => {
                                setEditingId(item.id);
                                setEditAmount(item.amount || '');
                              }}
                            >
                              Set amount
                            </button>
                          )}
                          <button
                            className="secondary"
                            style={{ padding: '4px 10px', fontSize: 12 }}
                            onClick={() =>
                              downloadAuthed(
                                `/api/invoices/invoices/${item.id}/pdf`,
                                `invoice_${item.id.slice(0, 8)}.pdf`,
                              ).catch(alert)
                            }
                          >
                            PDF
                          </button>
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
    </>
  );
}
