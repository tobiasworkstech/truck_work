import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import React, { useState } from 'react';
import { invoiceResource } from '../api/invoices';
import { customersApi } from '../api/dispatch';
import { downloadAuthed } from '../api/downloads';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { LoadMore } from '../components/LoadMore';
import { SearchableSelect } from '../components/SearchableSelect';
import { canSetInvoiceAmount, isValidAmount } from '../util/amount';

const REFRESH_MS = 15000;
const PAGE_SIZE = 50;

export function Invoices() {
  const qc = useQueryClient();
  const [customerId, setCustomerId] = useState('');
  const [jobId, setJobId] = useState('');
  const [amount, setAmount] = useState<number | ''>('');
  const [status, setStatus] = useState('pending');
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editAmount, setEditAmount] = useState<number | ''>('');

  const q = useInfiniteQuery({
    queryKey: ['invoices', customerId],
    queryFn: ({ pageParam }) =>
      invoiceResource.list({ customerId: customerId || undefined, cursor: pageParam, limit: PAGE_SIZE }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    refetchInterval: REFRESH_MS,
  });
  const { error, isLoading, dataUpdatedAt } = q;
  const items = q.data?.pages.flatMap((p) => p.items) ?? [];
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
            <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={dataUpdatedAt} />
            {q.data && (
              <span className="muted" style={{ fontSize: 12 }}>
                {items.length}{q.hasNextPage ? '+' : ''} shown
              </span>
            )}
          </div>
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
        {isLoading ? (
          <p className="muted" style={{ padding: 24, textAlign: 'center' }}>Loading…</p>
        ) : items.length === 0 ? (
          <div style={{ padding: 48, textAlign: 'center' }}>
            <div style={{ fontSize: 48, opacity: 0.4 }}>📄</div>
            <div style={{ marginTop: 12 }}>No invoices yet.</div>
            <div className="muted" style={{ fontSize: 13, marginTop: 4 }}>Generate one with the form above.</div>
          </div>
        ) : (
          <table>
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
                  item.status === 'draft' ? 'accepted' : 'rejected';
                const isEditing = editingId === item.id;
                return (
                  <tr key={item.id}>
                    <td><code>{item.id.slice(0, 8)}…</code></td>
                    <td>
                      {item.customer_id
                        ? (customers?.find((c) => c.id === item.customer_id)?.name || <code className="muted">{item.customer_id.slice(0, 8)}…</code>)
                        : <span className="muted">—</span>}
                    </td>
                    <td style={{ textAlign: 'right', fontWeight: 600 }}>
                      {isEditing ? (
                        <input
                          type="number"
                          step="0.01"
                          min="0.01"
                          aria-label="Invoice amount"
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
                            onClick={() => setAmountMut.mutate({ id: item.id, amount: Number(editAmount) })}
                            disabled={setAmountMut.isPending || !isValidAmount(editAmount)}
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
                          {canSetInvoiceAmount(item.status) && (
                            <button
                              type="button"
                              className="secondary"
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
