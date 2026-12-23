import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import Map, {
  Marker,
  NavigationControl,
  MapLayerMouseEvent,
  MapRef,
} from 'react-map-gl/maplibre';
import 'maplibre-gl/dist/maplibre-gl.css';

export interface PickedLocation {
  address: string;
  lat: number;
  lng: number;
}

interface LocationPickerProps {
  open: boolean;
  title: string;
  initial?: { lat: number; lng: number; address?: string } | null;
  onCancel: () => void;
  onConfirm: (loc: PickedLocation) => void;
}

interface NominatimSearchHit {
  display_name: string;
  lat: string;
  lon: string;
}

const MAP_STYLE =
  'https://tiles.openfreemap.org/styles/bright';

// Nominatim usage policy: max 1 req/sec, identify the app via Referer/UA
// (browsers attach Referer automatically), and accept the result as best-effort.
const NOMINATIM = 'https://nominatim.openstreetmap.org';

async function reverseGeocode(
  lat: number,
  lng: number,
  signal: AbortSignal,
): Promise<string> {
  const url = `${NOMINATIM}/reverse?format=jsonv2&lat=${lat}&lon=${lng}&zoom=18&addressdetails=0`;
  const res = await fetch(url, {
    signal,
    headers: { 'Accept-Language': navigator.language || 'en' },
  });
  if (!res.ok) throw new Error(`reverse geocode ${res.status}`);
  const data = (await res.json()) as { display_name?: string };
  return data.display_name ?? `${lat.toFixed(5)}, ${lng.toFixed(5)}`;
}

async function forwardGeocode(
  q: string,
  signal: AbortSignal,
): Promise<NominatimSearchHit[]> {
  const url = `${NOMINATIM}/search?format=jsonv2&q=${encodeURIComponent(q)}&limit=5`;
  const res = await fetch(url, {
    signal,
    headers: { 'Accept-Language': navigator.language || 'en' },
  });
  if (!res.ok) throw new Error(`search ${res.status}`);
  return (await res.json()) as NominatimSearchHit[];
}

export function LocationPicker({
  open,
  title,
  initial,
  onCancel,
  onConfirm,
}: LocationPickerProps) {
  const [pin, setPin] = useState<{ lat: number; lng: number } | null>(null);
  const [address, setAddress] = useState('');
  const [reverseLoading, setReverseLoading] = useState(false);
  const [search, setSearch] = useState('');
  const [hits, setHits] = useState<NominatimSearchHit[]>([]);
  const [searchLoading, setSearchLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const mapRef = useRef<MapRef | null>(null);

  // Reset state every time the modal opens, and only then: a caller that
  // re-renders (a polling list) passes a new `initial` object each time.
  useEffect(() => {
    if (!open) return;
    if (initial) {
      setPin({ lat: initial.lat, lng: initial.lng });
      setAddress(initial.address ?? '');
    } else {
      setPin(null);
      setAddress('');
    }
    setSearch('');
    setHits([]);
    setError(null);
  }, [open]);

  // Reverse-geocode after every pin move.
  useEffect(() => {
    if (!pin) return;
    const ctrl = new AbortController();
    setReverseLoading(true);
    setError(null);
    reverseGeocode(pin.lat, pin.lng, ctrl.signal)
      .then((name) => setAddress(name))
      .catch((e: unknown) => {
        if ((e as Error).name !== 'AbortError') {
          setError((e as Error).message);
        }
      })
      .finally(() => setReverseLoading(false));
    return () => ctrl.abort();
  }, [pin?.lat, pin?.lng]);

  // Forward-geocode when search query is non-empty.
  useEffect(() => {
    const q = search.trim();
    if (q.length < 3) {
      setHits([]);
      return;
    }
    const ctrl = new AbortController();
    const t = setTimeout(() => {
      setSearchLoading(true);
      forwardGeocode(q, ctrl.signal)
        .then(setHits)
        .catch((e: unknown) => {
          if ((e as Error).name !== 'AbortError') setError((e as Error).message);
        })
        .finally(() => setSearchLoading(false));
    }, 350);
    return () => {
      clearTimeout(t);
      ctrl.abort();
    };
  }, [search]);

  function onMapClick(e: MapLayerMouseEvent) {
    setPin({ lat: e.lngLat.lat, lng: e.lngLat.lng });
  }

  function pickHit(hit: NominatimSearchHit) {
    const lat = parseFloat(hit.lat);
    const lng = parseFloat(hit.lon);
    setPin({ lat, lng });
    setAddress(hit.display_name);
    setHits([]);
    setSearch('');
    mapRef.current?.flyTo({ center: [lng, lat], zoom: 15, duration: 600 });
  }

  if (!open) return null;

  const initialView = initial
    ? { longitude: initial.lng, latitude: initial.lat, zoom: 13 }
    : { longitude: -98.5795, latitude: 39.8283, zoom: 3 };

  // Rendered into <body>: a card keeps a transform from its entry animation,
  // which would trap this fixed overlay inside the card that opened it.
  return createPortal(
    <div
      role="dialog"
      aria-modal="true"
      style={{
        position: 'fixed',
        inset: 0,
        background: 'rgba(0,0,0,0.6)',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        zIndex: 2000,
        padding: 16,
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget) onCancel();
      }}
    >
      <div
        className="card"
        style={{
          width: 'min(900px, 100%)',
          maxHeight: '90vh',
          display: 'flex',
          flexDirection: 'column',
          gap: 12,
        }}
      >
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
          }}
        >
          <h2 style={{ margin: 0 }}>{title}</h2>
          <button className="secondary" type="button" onClick={onCancel}>
            ✕
          </button>
        </div>

        <div style={{ position: 'relative' }}>
          <input
            placeholder="Search address (street, city)…"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            style={{ width: '100%' }}
          />
          {hits.length > 0 && (
            <div
              style={{
                position: 'absolute',
                top: '100%',
                left: 0,
                right: 0,
                marginTop: 4,
                background: 'var(--panel)',
                border: '1px solid var(--border)',
                borderRadius: 'var(--radius)',
                boxShadow: '0 10px 24px rgba(0,0,0,0.4)',
                zIndex: 10,
                maxHeight: 240,
                overflowY: 'auto',
              }}
            >
              {hits.map((h, i) => (
                <div
                  key={`${h.lat},${h.lon},${i}`}
                  role="button"
                  onMouseDown={(e) => {
                    e.preventDefault();
                    pickHit(h);
                  }}
                  style={{
                    padding: '8px 12px',
                    cursor: 'pointer',
                    borderBottom: '1px solid var(--border)',
                    fontSize: 13,
                  }}
                >
                  {h.display_name}
                </div>
              ))}
            </div>
          )}
          {searchLoading && (
            <div className="muted" style={{ fontSize: 11, marginTop: 4 }}>
              Searching…
            </div>
          )}
        </div>

        <div
          style={{
            height: '50vh',
            minHeight: 320,
            borderRadius: 'var(--radius)',
            overflow: 'hidden',
            border: '1px solid var(--border)',
          }}
        >
          <Map
            ref={mapRef}
            initialViewState={initialView}
            mapStyle={MAP_STYLE}
            onClick={onMapClick}
          >
            <NavigationControl position="top-left" />
            {pin && (
              <Marker longitude={pin.lng} latitude={pin.lat} anchor="bottom">
                <div style={{ fontSize: 28, lineHeight: 1 }}>📍</div>
              </Marker>
            )}
          </Map>
        </div>

        <div className="form-row" style={{ margin: 0 }}>
          <label>Selected address</label>
          <input
            value={reverseLoading ? 'Loading…' : address}
            onChange={(e) => setAddress(e.target.value)}
            placeholder="Click on the map to drop a pin"
          />
          {pin && (
            <span className="muted" style={{ fontSize: 11, marginTop: 4 }}>
              {pin.lat.toFixed(5)}, {pin.lng.toFixed(5)}
            </span>
          )}
        </div>

        {error && <div className="error">{error}</div>}

        <div className="row" style={{ justifyContent: 'space-between', alignItems: 'center' }}>
          {/* Cross-check the pin in real maps before saving the job. Opens in
              a new tab so the picker dialog stays open behind. */}
          {pin && (
            <div style={{ display: 'flex', gap: 8 }}>
              <a
                href={`https://www.google.com/maps/search/?api=1&query=${pin.lat},${pin.lng}`}
                target="_blank"
                rel="noopener noreferrer"
                style={{ fontSize: 12 }}
              >
                Verify in Google Maps ↗
              </a>
              <a
                href={`https://maps.apple.com/?ll=${pin.lat},${pin.lng}&q=${encodeURIComponent(address || 'Pin')}`}
                target="_blank"
                rel="noopener noreferrer"
                style={{ fontSize: 12 }}
              >
                Verify in Apple Maps ↗
              </a>
            </div>
          )}
          <div style={{ display: 'flex', gap: 8, marginLeft: 'auto' }}>
            <button className="secondary" type="button" onClick={onCancel}>
              Cancel
            </button>
            <button
              type="button"
              disabled={!pin || !address}
              onClick={() => {
                if (!pin) return;
                onConfirm({ address, lat: pin.lat, lng: pin.lng });
              }}
            >
              Use this location
            </button>
          </div>
        </div>
      </div>
    </div>,
    document.body,
  );
}
