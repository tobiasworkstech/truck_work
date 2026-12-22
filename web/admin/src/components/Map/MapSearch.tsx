import { useMemo } from 'react';
import { Driver } from '../../api/dispatch';
import { SearchableSelect } from '../SearchableSelect';

export interface MapSearchSelection {
  key: string;
  driverId: string | null;
  label: string;
  hasLiveSignal: boolean;
}

interface MapSearchProps {
  drivers: Driver[];
  liveDriverIds: Set<string>;
  selection: MapSearchSelection | null;
  onSelect: (sel: MapSearchSelection | null) => void;
}

/**
 * Driver-only filter for the live map. Trucks used to be in this dropdown
 * but the per-truck signal is just a proxy for "is the assigned driver
 * pinging?" — duplicating it pollutes the list. Filter by driver instead.
 */
export function MapSearch({
  drivers,
  liveDriverIds,
  selection,
  onSelect,
}: MapSearchProps) {
  const options: MapSearchSelection[] = useMemo(
    () =>
      drivers.map((d) => ({
        key: `driver:${d.id}`,
        driverId: d.id,
        label: d.name,
        hasLiveSignal: liveDriverIds.has(d.id),
      })),
    [drivers, liveDriverIds],
  );

  const selectedValue = selection ? selection.key : '';

  function handleChange(val: string) {
    if (!val) {
      onSelect(null);
      return;
    }
    const found = options.find((o) => o.key === val);
    if (found) onSelect(found);
  }

  return (
    <div style={{ maxWidth: 360 }}>
      <SearchableSelect
        value={selectedValue}
        onChange={handleChange}
        style={{ width: '100%' }}
        options={[
          { value: '', label: 'All drivers' },
          ...options.map((o) => ({
            value: o.key,
            label: `${o.label} ${o.hasLiveSignal ? '(Live)' : '(Offline)'}`,
          })),
        ]}
      />

      {selection && !selection.hasLiveSignal && (
        <div className="muted" style={{ marginTop: 6, fontSize: 12 }}>
          No live signal for this driver yet.
        </div>
      )}
    </div>
  );
}
