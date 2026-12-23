import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import React, { useState } from 'react';
import { Link } from 'react-router-dom';
import { truckBadge } from './TruckDetail';
import { truckResource } from '../api/trucks';
import { driversApi } from '../api/dispatch';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { SearchableSelect } from '../components/SearchableSelect';
import { statusText } from '../util/status';

const REFRESH_MS = 10000;

export function Trucks() {
  const qc = useQueryClient();
  const { data, error, isLoading, dataUpdatedAt } = useQuery({
    queryKey: ['trucks'],
    queryFn: () => truckResource.list(),
    refetchInterval: REFRESH_MS,
  });
  const { data: drivers } = useQuery({
    queryKey: ['drivers'],
    queryFn: () => driversApi.list(),
  });

  const createMut = useMutation({
    mutationFn: truckResource.create,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['trucks'] });
    },
  });

  const [name, setName] = useState('');
  const [type, setType] = useState('truck');
  const [status] = useState('available');
  const [driverId, setDriverId] = useState('');

  const handleCreate = (e: React.FormEvent) => {
    e.preventDefault();
    createMut.mutate({ name, type, status, driver_id: driverId || undefined });
    setName('');
    setDriverId('');
  };

  return (
    <>
      <div className="card">
        <h2>Add Truck</h2>
        <ErrorBox error={createMut.error} />
        <form onSubmit={handleCreate}>
          <div className="field">
            <label>Name (e.g. Truck #123)</label>
            <input
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Asset Name"
            />
          </div>
          <div className="field">
            <label>Type</label>
            <SearchableSelect
              value={type}
              onChange={setType}
              options={[
                { value: 'truck', label: 'Truck' },
                { value: 'trailer', label: 'Trailer' },
                { value: 'equipment', label: 'Heavy Equipment' },
              ]}
            />
          </div>
          <div className="field">
            <label>Driver (Optional)</label>
            <SearchableSelect
              value={driverId}
              onChange={setDriverId}
              placeholder="None"
              options={[
                { value: '', label: 'None' },
                ...(drivers || []).map((d) => ({
                  value: d.id,
                  label: `${d.name} (${d.id.slice(0, 8)})`,
                })),
              ]}
            />
          </div>
          <button type="submit" disabled={createMut.isPending}>
            Add Item
          </button>
        </form>
      </div>

      <div className="card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 16, gap: 10, flexWrap: 'wrap' }}>
          <h2 style={{ margin: 0 }}>Fleet List</h2>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <AutoRefresh intervalMs={REFRESH_MS} lastUpdatedAt={dataUpdatedAt} />
            {data?.items && <span className="muted" style={{ fontSize: 12 }}>{data.items.length} total</span>}
          </div>
        </div>
        <ErrorBox error={error} />
        {isLoading ? (
          <p className="muted" style={{ padding: 24, textAlign: 'center' }}>Loading…</p>
        ) : !data?.items || data.items.length === 0 ? (
          <div style={{ padding: 48, textAlign: 'center' }}>
            <div style={{ fontSize: 48, opacity: 0.4 }}>🚛</div>
            <div style={{ marginTop: 12 }}>No trucks in your fleet yet.</div>
          </div>
        ) : (
          <table className="stack-table">
            <thead>
              <tr>
                <th>Name</th>
                <th>Type</th>
                <th>Driver</th>
                <th>Status</th>
              </tr>
            </thead>
            <tbody>
              {data.items.map((item) => {
                const badgeClass = truckBadge(item.status);
                return (
                  <tr key={item.id}>
                    <td data-label="Name" style={{ fontWeight: 600 }}>
                      <Link to={`/trucks/${item.id}`}>{item.name}</Link>
                    </td>
                    <td data-label="Type" style={{ textTransform: 'capitalize' }} className="muted">{item.type}</td>
                    <td data-label="Driver">
                      {item.driver_id
                        ? (drivers?.find(d => d.id === item.driver_id)?.name || <code>{item.driver_id.slice(0, 8)}…</code>)
                        : <span className="muted">unassigned</span>}
                    </td>
                    <td data-label="Status">
                      <span className={`badge ${badgeClass}`}>{statusText(item.status)}</span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </div>
    </>
  );
}
