import { useEffect, useRef, useState } from 'react';
import { parseMapsUrl } from '../util/parseMapsUrl';

interface MapsLinkInputProps {
  open: boolean;
  title: string;
  onCancel: () => void;
  onConfirm: (loc: { address: string; lat: number; lng: number }) => void;
}

/**
 * Small modal that accepts a Google Maps / Apple Maps share URL (or a
 * plain "lat,lng" copy-paste) and emits a location the parent form can
 * drop into the pickup/dropoff fields.
 *
 * For Google's short URLs (maps.app.goo.gl, goo.gl/maps), parsing is
 * impossible client-side without following the 302 — we surface that
 * with a clear "expand the link first" hint instead of failing silently.
 */
export function MapsLinkInput({ open, title, onCancel, onConfirm }: MapsLinkInputProps) {
  const [url, setUrl] = useState('');
  const [addr, setAddr] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [preview, setPreview] = useState<{ lat: number; lng: number; label?: string } | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    setUrl('');
    setAddr('');
    setError(null);
    setPreview(null);
    // Defer focus until after the modal paints.
    setTimeout(() => inputRef.current?.focus(), 30);
  }, [open]);

  useEffect(() => {
    if (!url.trim()) {
      setPreview(null);
      setError(null);
      return;
    }
    const parsed = parseMapsUrl(url);
    if (!parsed) {
      setPreview(null);
      // Distinguish "looks like a short URL" because that one has a
      // specific workaround (open in browser, copy the expanded URL).
      try {
        const host = new URL(url).hostname.toLowerCase();
        if (host === 'maps.app.goo.gl' || host === 'goo.gl') {
          setError('Short share URLs can’t be parsed in the browser. Open the link, then paste the expanded /maps/place/… URL.');
          return;
        }
      } catch {
        // not even a URL — keep error generic
      }
      setError('Couldn’t find a coordinate in that link. Try a Google Maps "Share" URL with /maps/place/ or @lat,lng.');
      return;
    }
    setError(null);
    setPreview(parsed);
    if (!addr && parsed.label) setAddr(parsed.label);
  }, [url, addr]);

  if (!open) return null;

  const canConfirm = !!preview && addr.trim().length > 0;

  return (
    <div
      role="dialog"
      aria-modal="true"
      style={{
        position: 'fixed', inset: 0,
        background: 'rgba(0,0,0,0.6)',
        display: 'flex', alignItems: 'center', justifyContent: 'center',
        zIndex: 2100, padding: 16,
      }}
      onClick={(e) => { if (e.target === e.currentTarget) onCancel(); }}
    >
      <div className="card" style={{ width: 'min(560px, 100%)', display: 'flex', flexDirection: 'column', gap: 12 }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
          <h2 style={{ margin: 0 }}>{title}</h2>
          <button className="secondary" type="button" onClick={onCancel}>✕</button>
        </div>

        <p className="muted" style={{ margin: 0, fontSize: 12 }}>
          Open Google Maps or Apple Maps, copy the share URL, and paste it here.
          We’ll pull lat/lng out and you can adjust the address text before saving.
        </p>

        <div className="field" style={{ margin: 0 }}>
          <label>Maps URL</label>
          <input
            ref={inputRef}
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            placeholder="https://www.google.com/maps/place/.../@37.77,-122.41,15z  or  https://maps.apple.com/?ll=37.77,-122.41"
            style={{ width: '100%' }}
          />
        </div>

        {preview && (
          <div
            style={{
              background: 'var(--panel-2)', border: '1px solid var(--border)',
              borderRadius: 'var(--radius)', padding: '8px 12px',
              fontSize: 12,
              display: 'flex', gap: 12, alignItems: 'center', flexWrap: 'wrap',
            }}
          >
            <span style={{ color: 'var(--ok)' }}>✓ parsed</span>
            <span>
              {preview.lat.toFixed(5)}, {preview.lng.toFixed(5)}
            </span>
            {preview.label && <span className="muted">{preview.label}</span>}
            <span className="grow" style={{ flex: 1 }} />
            <a
              href={`https://www.google.com/maps/search/?api=1&query=${preview.lat},${preview.lng}`}
              target="_blank"
              rel="noopener noreferrer"
              style={{ fontSize: 11 }}
            >
              verify ↗
            </a>
          </div>
        )}

        <div className="field" style={{ margin: 0 }}>
          <label>Address (editable)</label>
          <input
            value={addr}
            onChange={(e) => setAddr(e.target.value)}
            placeholder="Friendly description, e.g. 1 Market St, San Francisco"
            style={{ width: '100%' }}
          />
        </div>

        {error && <div className="error">{error}</div>}

        <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end', marginTop: 4 }}>
          <button className="secondary" type="button" onClick={onCancel}>Cancel</button>
          <button
            type="button"
            disabled={!canConfirm}
            onClick={() => {
              if (!preview) return;
              onConfirm({ address: addr.trim(), lat: preview.lat, lng: preview.lng });
            }}
          >
            Use this location
          </button>
        </div>
      </div>
    </div>
  );
}
