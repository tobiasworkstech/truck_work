import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import React, { useMemo, useState } from 'react';
import { driversApi, jobsApi } from '../api/dispatch';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { InviteBanner } from '../components/InviteBanner';
import { LoadMore } from '../components/LoadMore';
import { SearchableSelect } from '../components/SearchableSelect';

type DriverAvailability = 'available' | 'busy';

const BUSY_JOB_STATUSES = new Set(['assigned', 'offered', 'accepted', 'en_route', 'on_site']);
const REFRESH_MS = 10000;
const PAGE_SIZE = 50;

export function Drivers() {
  const qc = useQueryClient();
  // Distinct key from the array-returning ['drivers'] used by lookups/dropdowns.
  const q = useInfiniteQuery({
    queryKey: ['drivers', 'page'],
    queryFn: ({ pageParam }) => driversApi.listPage({ cursor: pageParam, limit: PAGE_SIZE }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    refetchInterval: REFRESH_MS,
  });
  const { error, isLoading, dataUpdatedAt } = q;
  const data = q.data?.pages.flatMap((p) => p.drivers) ?? [];
  const {
    data: jobsData,
    error: jobsError,
    isLoading: jobsLoading,
  } = useQuery({
    queryKey: ['jobs', 'driver-availability'],
    queryFn: () => jobsApi.list(),
    refetchInterval: REFRESH_MS,
  });

  const createMut = useMutation({
    mutationFn: driversApi.onboard,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['drivers'] });
    },
  });

  const [name, setName] = useState('');
  const [email, setEmail] = useState('');
  const [phone, setPhone] = useState('');
  const [selectedDriverId, setSelectedDriverId] = useState('');
  const [selectedStatus, setSelectedStatus] = useState<DriverAvailability | ''>('');

  const busyDriverIds = useMemo(() => {
    const ids = new Set<string>();
    jobsData?.jobs.forEach((job) => {
      if (job.driver_id && BUSY_JOB_STATUSES.has(job.status)) {
        ids.add(job.driver_id);
      }
    });
    return ids;
  }, [jobsData]);

  const driversWithAvailability = useMemo(
    () =>
      (data || []).map((driver) => ({
        ...driver,
        availability: busyDriverIds.has(driver.id) ? 'busy' as const : 'available' as const,
      })),
    [busyDriverIds, data],
  );

  const filteredDrivers = useMemo(
    () =>
      driversWithAvailability.filter((driver) => {
        if (selectedDriverId && driver.id !== selectedDriverId) return false;
        if (selectedStatus && driver.availability !== selectedStatus) return false;
        return true;
      }),
    [driversWithAvailability, selectedDriverId, selectedStatus],
  );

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
        <h2>Onboard Driver</h2>
        <p className="muted" style={{ margin: '0 0 12px' }}>
          Creates a sign-in account and the driver record together, so the
          driver can log into the mobile app and see jobs assigned to them.
        </p>
        <ErrorBox error={createMut.error} />
        <form onSubmit={handleCreate}>
          <div className="row">
            <div className="field">
              <label>Driver Name</label>
              <input
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. John Doe"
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
                placeholder="e.g. john@example.com"
                required
              />
            </div>
          </div>
          <button type="submit" disabled={createMut.isPending || !name.trim() || !email.trim()}>
            {createMut.isPending ? 'Onboarding…' : 'Onboard Driver'}
          </button>
        </form>
        {createMut.data && <InviteBanner invite={createMut.data.invite} role="driver" />}
      </div>

      <div className="card" style={{ marginTop: 24 }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 8, gap: 10, flexWrap: 'wrap' }}>
          <h2 style={{ margin: 0 }}>Driver List</h2>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={dataUpdatedAt} />
            {q.data && (
              <span className="muted" style={{ fontSize: 12 }}>
                {data.length}{q.hasNextPage ? '+' : ''} shown
              </span>
            )}
          </div>
        </div>
        <ErrorBox error={error} />
        <ErrorBox error={jobsError} />

        <div className="row" style={{ marginBottom: 16 }}>
          <div className="field">
            <label>Driver Name</label>
            <SearchableSelect
              value={selectedDriverId}
              onChange={setSelectedDriverId}
              style={{ minWidth: 260 }}
              options={[
                { value: '', label: 'All drivers' },
                ...driversWithAvailability.map((driver) => ({
                  value: driver.id,
                  label: driver.name,
                })),
              ]}
            />
          </div>

          <div className="field">
            <label>Status</label>
            <SearchableSelect
              value={selectedStatus}
              onChange={(value) => setSelectedStatus(value as DriverAvailability | '')}
              style={{ minWidth: 180 }}
              options={[
                { value: '', label: 'All statuses' },
                { value: 'available', label: 'Available' },
                { value: 'busy', label: 'Busy' },
              ]}
            />
          </div>

          <button
            type="button"
            className="secondary"
            onClick={() => {
              setSelectedDriverId('');
              setSelectedStatus('');
            }}
            disabled={!selectedDriverId && !selectedStatus}
            style={{ alignSelf: 'flex-end' }}
          >
            Clear
          </button>
        </div>

        {isLoading || jobsLoading ? (
          <p className="muted" style={{ padding: 24, textAlign: 'center' }}>Loading…</p>
        ) : filteredDrivers.length === 0 ? (
          <div style={{ padding: 48, textAlign: 'center' }}>
            <div style={{ fontSize: 48, opacity: 0.4 }}>🚚</div>
            <div style={{ marginTop: 12 }}>No drivers found.</div>
          </div>
        ) : (
          <table>
            <thead>
              <tr>
                <th>Name</th>
                <th>Status</th>
                <th>Driver ID</th>
                <th style={{ textAlign: 'right' }}>Registered</th>
              </tr>
            </thead>
            <tbody>
              {filteredDrivers.map((driver) => (
                <tr key={driver.id}>
                  <td style={{ fontWeight: 600 }}>{driver.name}</td>
                  <td>
                    <span className={`badge ${driver.availability === 'available' ? 'completed' : 'en_route'}`}>
                      {driver.availability}
                    </span>
                  </td>
                  <td><code>{driver.id}</code></td>
                  <td style={{ textAlign: 'right' }} className="muted">
                    {new Date(driver.created_at).toLocaleDateString()}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <LoadMore
          shown={data.length}
          hasMore={Boolean(q.hasNextPage)}
          isLoading={q.isFetchingNextPage}
          onMore={() => q.fetchNextPage()}
        />
      </div>
    </>
  );
}
