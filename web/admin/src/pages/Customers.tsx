import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import React, { useState } from 'react';
import { customersApi } from '../api/dispatch';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { InviteBanner } from '../components/InviteBanner';
import { LoadMore } from '../components/LoadMore';

const REFRESH_MS = 15000;
const PAGE_SIZE = 50;

export function Customers() {
  const qc = useQueryClient();
  // Distinct query key from the array-returning ['customers'] used by
  // lookups/dropdowns elsewhere — this one holds the paginated envelope.
  const q = useInfiniteQuery({
    queryKey: ['customers', 'page'],
    queryFn: ({ pageParam }) => customersApi.listPage({ cursor: pageParam, limit: PAGE_SIZE }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    refetchInterval: REFRESH_MS,
  });
  const { error, isLoading, dataUpdatedAt } = q;
  const items = q.data?.pages.flatMap((p) => p.customers) ?? [];

  const createMut = useMutation({
    mutationFn: customersApi.onboard,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['customers'] });
    },
  });

  const [name, setName] = useState('');
  const [email, setEmail] = useState('');
  const [phone, setPhone] = useState('');

  const handleCreate = (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim() || !email.trim()) return;
    createMut.mutate(
      { name: name.trim(), email: email.trim(), phone: phone.trim() || undefined },
      {
        onSuccess: () => {
          setName('');
          setEmail('');
          setPhone('');
        },
      },
    );
  };

  return (
    <>
      <div className="card">
        <h2>Onboard Customer</h2>
        <p className="muted" style={{ margin: '0 0 12px' }}>
          Creates a sign-in account and the customer record together, so the
          customer can log into the portal and track their jobs.
        </p>
        <ErrorBox error={createMut.error} />
        <form onSubmit={handleCreate}>
          <div className="row">
            <div className="field">
              <label>Customer Name</label>
              <input
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. ACME Corp"
                required
              />
            </div>
            <div className="field">
              <label>Phone (optional, for SMS)</label>
              <input
                type="tel"
                value={phone}
                onChange={(e) => setPhone(e.target.value)}
                placeholder="e.g. +15551234567"
              />
            </div>
            <div className="field">
              <label>Email (sign-in username)</label>
              <input
                type="email"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                placeholder="e.g. ops@acme.com"
                required
              />
            </div>
          </div>
          <button type="submit" disabled={createMut.isPending || !name.trim() || !email.trim()}>
            {createMut.isPending ? 'Onboarding…' : 'Onboard Customer'}
          </button>
        </form>
        {createMut.data && <InviteBanner invite={createMut.data.invite} role="customer" />}
      </div>

      <div className="card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 16, gap: 10, flexWrap: 'wrap' }}>
          <h2 style={{ margin: 0 }}>Customer List</h2>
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
        {isLoading ? (
          <p className="muted" style={{ padding: 24, textAlign: 'center' }}>Loading…</p>
        ) : items.length === 0 ? (
          <div style={{ padding: 48, textAlign: 'center' }}>
            <div style={{ fontSize: 48, opacity: 0.4 }}>🏢</div>
            <div style={{ marginTop: 12 }}>No customers yet.</div>
          </div>
        ) : (
          <table>
            <thead>
              <tr>
                <th>Name</th>
                <th>Customer ID</th>
                <th style={{ textAlign: 'right' }}>Registered</th>
              </tr>
            </thead>
            <tbody>
              {items.map((customer) => (
                <tr key={customer.id}>
                  <td style={{ fontWeight: 600 }}>{customer.name}</td>
                  <td><code>{customer.id}</code></td>
                  <td style={{ textAlign: 'right' }} className="muted">
                    {new Date(customer.created_at).toLocaleDateString()}
                  </td>
                </tr>
              ))}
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
