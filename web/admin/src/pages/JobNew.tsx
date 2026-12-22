import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from 'react-router-dom';
import { jobsApi, customersApi } from '../api/dispatch';
import { ErrorBox } from '../components/ErrorBox';
import { LocationPicker } from '../components/Map/LocationPicker';
import { MapsLinkInput } from '../components/MapsLinkInput';
import { SearchableSelect } from '../components/SearchableSelect';

function defaultScheduledAt(): string {
  const d = new Date();
  d.setMinutes(d.getMinutes() - d.getTimezoneOffset());
  d.setSeconds(0, 0);
  d.setHours(d.getHours() + 1);
  return d.toISOString().slice(0, 16);
}

interface Geo {
  lat: number;
  lng: number;
}

export function JobNew() {
  const nav = useNavigate();
  const qc = useQueryClient();

  const { data: customers } = useQuery({
    queryKey: ['customers'],
    queryFn: () => customersApi.list(),
  });

  const [customerId, setCustomerId] = useState('');
  const [pickup, setPickup] = useState('');
  const [pickupGeo, setPickupGeo] = useState<Geo | null>(null);
  const [dropoff, setDropoff] = useState('');
  const [dropoffGeo, setDropoffGeo] = useState<Geo | null>(null);
  const [scheduledAt, setScheduledAt] = useState(defaultScheduledAt());
  const [pickerFor, setPickerFor] = useState<'pickup' | 'dropoff' | null>(null);
  const [linkFor, setLinkFor] = useState<'pickup' | 'dropoff' | null>(null);

  const create = useMutation({
    mutationFn: () =>
      jobsApi.create({
        customer_id: customerId.trim(),
        pickup: pickup.trim(),
        pickup_lat: pickupGeo?.lat ?? null,
        pickup_lng: pickupGeo?.lng ?? null,
        dropoff: dropoff.trim(),
        dropoff_lat: dropoffGeo?.lat ?? null,
        dropoff_lng: dropoffGeo?.lng ?? null,
        scheduled_at: new Date(scheduledAt).toISOString(),
      }),
    onSuccess: (j) => {
      qc.invalidateQueries({ queryKey: ['jobs'] });
      nav(`/jobs/${j.id}`);
    },
  });

  const valid =
    customerId.trim().length > 0 &&
    pickup.trim().length > 0 &&
    dropoff.trim().length > 0 &&
    scheduledAt.length > 0;

  const pickerInitial =
    pickerFor === 'pickup'
      ? pickupGeo
        ? { ...pickupGeo, address: pickup }
        : null
      : pickerFor === 'dropoff'
        ? dropoffGeo
          ? { ...dropoffGeo, address: dropoff }
          : null
        : null;

  return (
    <>
      <div className="card" style={{ maxWidth: 640 }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline', marginBottom: 4 }}>
          <h2 style={{ margin: 0 }}>New job</h2>
          <span className="muted" style={{ fontSize: 12 }}>Fill in route + schedule</span>
        </div>
        <ErrorBox error={create.error} />

        <h3 style={{ marginTop: 18 }}>Customer</h3>
        <div className="field">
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

        <h3 style={{ marginTop: 8 }}>Route</h3>
        <div className="field">
          <label>Pickup address</label>
          <div className="row" style={{ gap: 8 }}>
            <input
              value={pickup}
              onChange={(e) => {
                setPickup(e.target.value);
                setPickupGeo(null);
              }}
              placeholder="123 Market St, San Francisco"
              style={{ flex: 1 }}
            />
            <button
              type="button"
              className="secondary"
              onClick={() => setPickerFor('pickup')}
            >
              📍 Pick on map
            </button>
            <button
              type="button"
              className="secondary"
              onClick={() => setLinkFor('pickup')}
              title="Paste a Google Maps or Apple Maps share URL"
            >
              🔗 Paste link
            </button>
          </div>
          {pickupGeo && (
            <span className="muted" style={{ fontSize: 11 }}>
              ✓ {pickupGeo.lat.toFixed(5)}, {pickupGeo.lng.toFixed(5)}
            </span>
          )}
        </div>

        <div className="field">
          <label>Dropoff address</label>
          <div className="row" style={{ gap: 8 }}>
            <input
              value={dropoff}
              onChange={(e) => {
                setDropoff(e.target.value);
                setDropoffGeo(null);
              }}
              placeholder="SFO Airport, San Francisco"
              style={{ flex: 1 }}
            />
            <button
              type="button"
              className="secondary"
              onClick={() => setPickerFor('dropoff')}
            >
              📍 Pick on map
            </button>
            <button
              type="button"
              className="secondary"
              onClick={() => setLinkFor('dropoff')}
              title="Paste a Google Maps or Apple Maps share URL"
            >
              🔗 Paste link
            </button>
          </div>
          {dropoffGeo && (
            <span className="muted" style={{ fontSize: 11 }}>
              ✓ {dropoffGeo.lat.toFixed(5)}, {dropoffGeo.lng.toFixed(5)}
            </span>
          )}
        </div>

        <h3 style={{ marginTop: 8 }}>Schedule</h3>
        <div className="field">
          <label>Pickup time</label>
          <input
            type="datetime-local"
            value={scheduledAt}
            onChange={(e) => setScheduledAt(e.target.value)}
            style={{ maxWidth: 240 }}
          />
        </div>

        <div className="row" style={{ marginTop: 18, paddingTop: 16, borderTop: '1px solid var(--border)' }}>
          <button
            disabled={!valid || create.isPending}
            onClick={() => create.mutate()}
          >
            {create.isPending ? 'Creating…' : 'Create job'}
          </button>
          <button className="secondary" onClick={() => nav(-1)}>
            Cancel
          </button>
        </div>
      </div>

      <LocationPicker
        open={pickerFor !== null}
        title={pickerFor === 'pickup' ? 'Pickup location' : 'Dropoff location'}
        initial={pickerInitial}
        onCancel={() => setPickerFor(null)}
        onConfirm={(loc) => {
          if (pickerFor === 'pickup') {
            setPickup(loc.address);
            setPickupGeo({ lat: loc.lat, lng: loc.lng });
          } else if (pickerFor === 'dropoff') {
            setDropoff(loc.address);
            setDropoffGeo({ lat: loc.lat, lng: loc.lng });
          }
          setPickerFor(null);
        }}
      />

      <MapsLinkInput
        open={linkFor !== null}
        title={linkFor === 'pickup' ? 'Pickup — paste Maps link' : 'Dropoff — paste Maps link'}
        onCancel={() => setLinkFor(null)}
        onConfirm={(loc) => {
          if (linkFor === 'pickup') {
            setPickup(loc.address);
            setPickupGeo({ lat: loc.lat, lng: loc.lng });
          } else if (linkFor === 'dropoff') {
            setDropoff(loc.address);
            setDropoffGeo({ lat: loc.lat, lng: loc.lng });
          }
          setLinkFor(null);
        }}
      />
    </>
  );
}
