import { useId, useState } from 'react';
import { createPortal } from 'react-dom';
import { LocationPicker } from './Map/LocationPicker';
import { MapsLinkInput } from './MapsLinkInput';

export interface Geo {
  lat: number;
  lng: number;
}

// An address with an optional map pin, placed on the map or from a share link.
export function LocationField({
  label,
  address,
  geo,
  onChange,
}: {
  label: string;
  address: string;
  geo: Geo | null;
  onChange: (address: string, geo: Geo | null) => void;
}) {
  const id = useId();
  const [modal, setModal] = useState<'map' | 'link' | null>(null);
  const confirm = (loc: { address: string; lat: number; lng: number }) => {
    onChange(loc.address, { lat: loc.lat, lng: loc.lng });
    setModal(null);
  };
  return (
    <div className="field">
      <label htmlFor={id}>{label} address</label>
      <div className="row">
        {/* Typing a new address drops the pin: it no longer matches. */}
        <input id={id} className="address" value={address} onChange={(e) => onChange(e.target.value, null)} />
        <button type="button" className="secondary" onClick={() => setModal('map')}>
          Pick on map
        </button>
        <button type="button" className="secondary" onClick={() => setModal('link')}>
          Paste link
        </button>
      </div>
      {geo && (
        <span className="muted pin-note">
          Pin at {geo.lat.toFixed(5)}, {geo.lng.toFixed(5)}
        </span>
      )}
      <LocationPicker
        open={modal === 'map'}
        title={`${label} location`}
        initial={geo ? { ...geo, address } : null}
        onCancel={() => setModal(null)}
        onConfirm={confirm}
      />
      {/* In the body: a card's transform would trap a fixed overlay. */}
      {modal === 'link' &&
        createPortal(
          <MapsLinkInput
            open
            title={`${label}: paste a maps link`}
            onCancel={() => setModal(null)}
            onConfirm={confirm}
          />,
          document.body,
        )}
    </div>
  );
}
