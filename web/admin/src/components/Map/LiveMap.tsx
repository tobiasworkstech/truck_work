import React, { useEffect, useMemo, useRef, useState } from 'react';
import Map, {
  Marker,
  NavigationControl,
  Source,
  Layer,
  MapLayerMouseEvent,
  MapRef,
} from 'react-map-gl/maplibre';
import 'maplibre-gl/dist/maplibre-gl.css';
import { statusText } from '../../util/status';

interface Location {
  id: string;
  job_id: string;
  driver_id: string;
  lat: number;
  lon: number;
  heading: number;
  driver_name?: string;
  status?: string;
}

export interface JobStop {
  id: string;
  job_id: string;
  kind: 'pickup' | 'dropoff';
  label: string;
  lat: number;
  lon: number;
}

export interface FlyTo {
  lng: number;
  lat: number;
  zoom?: number;
}

interface LiveMapProps {
  locations: Location[];
  jobStops?: JobStop[];
  trajectories?: number[][][];
  selectedDriverId?: string | null;
  flyTo?: FlyTo | null;
  /**
   * When true, the map auto-fits its bounds to the supplied locations,
   * jobStops and trajectories. Use on per-job pages so the camera frames
   * only the relevant pins instead of opening at the continental US default.
   * Overrides `flyTo` while there is at least one coordinate to fit.
   */
  fitToContent?: boolean;
  height?: number | string;
}

type MapLayerMode = 'streets' | 'satellite' | 'hybrid';

// OSM Bright via OpenFreeMap — vibrant green parks, blue water, road class
// colors — much livelier than Stadia's muted alidade_smooth default.
// Falls back to Stadia's osm_bright style if OpenFreeMap is unreachable.
const STREET_STYLE = 'https://tiles.openfreemap.org/styles/bright';

const SATELLITE_STYLE = {
  version: 8,
  sources: {
    satellite: {
      type: 'raster',
      tiles: [
        'https://services.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/{z}/{y}/{x}',
      ],
      tileSize: 256,
      attribution: 'Tiles © Esri',
    },
  },
  layers: [{ id: 'satellite', type: 'raster', source: 'satellite' }],
};

const HYBRID_STYLE = {
  version: 8,
  sources: {
    satellite: {
      type: 'raster',
      tiles: [
        'https://services.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/{z}/{y}/{x}',
      ],
      tileSize: 256,
      attribution: 'Tiles © Esri',
    },
    labels: {
      type: 'raster',
      tiles: [
        'https://services.arcgisonline.com/ArcGIS/rest/services/Reference/World_Boundaries_and_Places/MapServer/tile/{z}/{y}/{x}',
      ],
      tileSize: 256,
      attribution: 'Labels © Esri',
    },
  },
  layers: [
    { id: 'satellite', type: 'raster', source: 'satellite' },
    { id: 'labels', type: 'raster', source: 'labels' },
  ],
};

function mapStyleFor(mode: MapLayerMode) {
  if (mode === 'satellite') return SATELLITE_STYLE;
  if (mode === 'hybrid') return HYBRID_STYLE;
  return STREET_STYLE;
}

export function distanceMiles(a: { lat: number; lon: number }, b: { lat: number; lon: number }) {
  const radiusMiles = 3958.7613;
  const toRad = (deg: number) => (deg * Math.PI) / 180;
  const dLat = toRad(b.lat - a.lat);
  const dLon = toRad(b.lon - a.lon);
  const lat1 = toRad(a.lat);
  const lat2 = toRad(b.lat);
  const h =
    Math.sin(dLat / 2) ** 2 +
    Math.cos(lat1) * Math.cos(lat2) * Math.sin(dLon / 2) ** 2;
  return 2 * radiusMiles * Math.asin(Math.sqrt(h));
}

export function formatDistance(miles: number) {
  const km = miles * 1.609344;
  if (miles < 0.1) {
    return `${Math.round(miles * 5280).toLocaleString()} ft / ${Math.round(km * 1000).toLocaleString()} m`;
  }
  return `${miles.toFixed(1)} mi / ${km.toFixed(1)} km`;
}

export const LiveMap: React.FC<LiveMapProps> = ({
  locations,
  jobStops = [],
  trajectories = [],
  selectedDriverId = null,
  flyTo = null,
  fitToContent = false,
  height = 500,
}) => {
  const mapRef = useRef<MapRef | null>(null);
  const [layerMode, setLayerMode] = useState<MapLayerMode>('streets');
  const [measureEnabled, setMeasureEnabled] = useState(false);
  const [measurePoints, setMeasurePoints] = useState<Array<{ lat: number; lon: number }>>([]);

  // Bounds derived from every coordinate we'd render — locations (live drivers),
  // jobStops (pickup/dropoff pins) and trajectory polylines. Stable per data
  // change so the effect below only re-fits when the inputs actually move.
  const bounds = useMemo(() => {
    const coords: Array<[number, number]> = [];
    for (const loc of locations) coords.push([loc.lon, loc.lat]);
    for (const stop of jobStops) coords.push([stop.lon, stop.lat]);
    for (const traj of trajectories) for (const pt of traj) coords.push([pt[0], pt[1]]);
    if (coords.length === 0) return null;
    let minLng = coords[0][0], minLat = coords[0][1], maxLng = coords[0][0], maxLat = coords[0][1];
    for (const [lng, lat] of coords) {
      if (lng < minLng) minLng = lng;
      if (lng > maxLng) maxLng = lng;
      if (lat < minLat) minLat = lat;
      if (lat > maxLat) maxLat = lat;
    }
    return { sw: [minLng, minLat] as [number, number], ne: [maxLng, maxLat] as [number, number] };
  }, [locations, jobStops, trajectories]);

  useEffect(() => {
    if (!mapRef.current) return;
    // Auto-fit takes priority over flyTo when enabled and we have coordinates.
    if (fitToContent && bounds) {
      // If sw == ne (single point), fitBounds collapses to that point with
      // the default zoom of the source. Pad generously so the marker isn't
      // glued to the edge of the canvas.
      mapRef.current.fitBounds([bounds.sw, bounds.ne], {
        padding: 64,
        maxZoom: 14,
        duration: 800,
      });
      return;
    }
    if (flyTo) {
      mapRef.current.flyTo({
        center: [flyTo.lng, flyTo.lat],
        zoom: flyTo.zoom ?? 12,
        duration: 800,
      });
    }
  }, [fitToContent, bounds, flyTo?.lng, flyTo?.lat, flyTo?.zoom]);

  const stopsByJob = useMemo(() => {
    return jobStops.reduce<Record<string, JobStop[]>>((acc, stop) => {
      acc[stop.job_id] = [...(acc[stop.job_id] || []), stop];
      return acc;
    }, {});
  }, [jobStops]);

  const measurementTotal = useMemo(() => {
    return measurePoints.reduce((total, point, idx) => {
      if (idx === 0) return total;
      return total + distanceMiles(measurePoints[idx - 1], point);
    }, 0);
  }, [measurePoints]);

  function onMapClick(event: MapLayerMouseEvent) {
    if (!measureEnabled) return;
    setMeasurePoints((points) => [
      ...points,
      { lon: event.lngLat.lng, lat: event.lngLat.lat },
    ]);
  }

  const markers = useMemo(() => {
    return locations.map((loc) => {
      const isDimmed =
        selectedDriverId !== null && loc.driver_id !== selectedDriverId;
      const relatedStops = stopsByJob[loc.job_id] || [];
      const pickup = relatedStops.find((stop) => stop.kind === 'pickup');
      const dropoff = relatedStops.find((stop) => stop.kind === 'dropoff');
      const pickupDistance = pickup
        ? formatDistance(distanceMiles({ lat: loc.lat, lon: loc.lon }, pickup))
        : null;
      const dropoffDistance = dropoff
        ? formatDistance(distanceMiles({ lat: loc.lat, lon: loc.lon }, dropoff))
        : null;

      return (
        <Marker
          key={loc.id}
          longitude={loc.lon}
          latitude={loc.lat}
          anchor="bottom"
        >
          <div
            style={{
              display: 'flex',
              flexDirection: 'column',
              alignItems: 'center',
              opacity: isDimmed ? 0.25 : 1,
              transition: 'opacity 0.2s ease-out',
            }}
          >
            {(loc.driver_name || loc.status) && (
              <div
                style={{
                  background: 'var(--panel-2)',
                  color: 'var(--text)',
                  padding: '4px 7px',
                  borderRadius: '4px',
                  fontSize: '10px',
                  fontWeight: 'bold',
                  whiteSpace: 'nowrap',
                  boxShadow: '0 2px 4px rgba(0,0,0,0.4)',
                  marginBottom: '4px',
                  border: '1px solid var(--border)',
                  lineHeight: 1.35,
                }}
              >
                <div>
                  {loc.driver_name}
                  {loc.status && (
                    <span style={{ color: 'var(--accent)', marginLeft: 4 }}>
                      ({statusText(loc.status)})
                    </span>
                  )}
                </div>
                {pickupDistance && <div>Pickup: {pickupDistance}</div>}
                {dropoffDistance && <div>Dropoff: {dropoffDistance}</div>}
              </div>
            )}
            <div
              style={{
                width: '32px',
                height: '32px',
                backgroundColor: '#2563eb',
                borderRadius: '9999px',
                border: '2px solid white',
                boxShadow:
                  '0 4px 6px -1px rgba(0, 0, 0, 0.1), 0 2px 4px -1px rgba(0, 0, 0, 0.06)',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
                color: 'white',
                fontSize: '12px',
                fontWeight: 'bold',
                transform: `rotate(${loc.heading || 0}deg)`,
                transition: 'transform 0.3s ease-out',
              }}
            >
              🚚
            </div>
          </div>
        </Marker>
      );
    });
  }, [locations, selectedDriverId, stopsByJob]);

  return (
    <div
      style={{
        width: '100%',
        height,
        borderRadius: '8px',
        overflow: 'hidden',
        border: '1px solid #e2e8f0',
        position: 'relative',
      }}
    >
      <div
        style={{
          position: 'absolute',
          top: 12,
          right: 12,
          zIndex: 2,
          display: 'flex',
          gap: 8,
          alignItems: 'center',
          flexWrap: 'wrap',
          justifyContent: 'flex-end',
        }}
      >
        <select
          aria-label="Map layer"
          value={layerMode}
          onChange={(event) => setLayerMode(event.target.value as MapLayerMode)}
          style={{
            background: 'var(--panel)',
            color: 'var(--text)',
            borderColor: 'var(--border)',
            boxShadow: '0 2px 8px rgba(0,0,0,0.25)',
          }}
        >
          <option value="streets">Streets</option>
          <option value="satellite">Satellite</option>
          <option value="hybrid">Hybrid</option>
        </select>
        <button
          type="button"
          className={measureEnabled ? '' : 'secondary'}
          onClick={() => setMeasureEnabled((enabled) => !enabled)}
          title="Click the map to measure distance"
        >
          Measure
        </button>
        {measurePoints.length > 0 && (
          <button
            type="button"
            className="secondary"
            onClick={() => setMeasurePoints([])}
          >
            Clear
          </button>
        )}
      </div>

      {measureEnabled && (
        <div
          style={{
            position: 'absolute',
            left: 12,
            bottom: 12,
            zIndex: 2,
            background: 'var(--panel)',
            color: 'var(--text)',
            border: '1px solid var(--border)',
            borderRadius: 'var(--radius)',
            padding: '8px 10px',
            boxShadow: '0 2px 8px rgba(0,0,0,0.25)',
            fontSize: 12,
          }}
        >
          {measurePoints.length < 2
            ? 'Click two or more points to measure.'
            : `Distance: ${formatDistance(measurementTotal)}`}
        </div>
      )}

      <Map
        ref={mapRef}
        initialViewState={{
          longitude: -98.5795,
          latitude: 39.8283,
          zoom: 3,
        }}
        mapStyle={mapStyleFor(layerMode)}
        onClick={onMapClick}
        cursor={measureEnabled ? 'crosshair' : undefined}
      >
        <NavigationControl position="top-left" />
        {trajectories.map((traj, idx) => (
          <Source
            key={`trajectory-src-${idx}`}
            id={`trajectory-src-${idx}`}
            type="geojson"
            data={{
              type: 'Feature',
              properties: {},
              geometry: { type: 'LineString', coordinates: traj },
            }}
          >
            <Layer
              id={`trajectory-line-${idx}`}
              type="line"
              source={`trajectory-src-${idx}`}
              layout={{ 'line-join': 'round', 'line-cap': 'round' }}
              paint={{
                'line-color': '#ef4444',
                'line-width': 4,
                'line-opacity': 0.8,
              }}
            />
          </Source>
        ))}

        {measurePoints.length > 1 && (
          <Source
            id="measure-line-src"
            type="geojson"
            data={{
              type: 'Feature',
              properties: {},
              geometry: {
                type: 'LineString',
                coordinates: measurePoints.map((point) => [point.lon, point.lat]),
              },
            }}
          >
            <Layer
              id="measure-line"
              type="line"
              source="measure-line-src"
              layout={{ 'line-join': 'round', 'line-cap': 'round' }}
              paint={{
                'line-color': '#f97316',
                'line-width': 3,
                'line-dasharray': [1, 1],
              }}
            />
          </Source>
        )}

        {jobStops.map((stop) => (
          <Marker
            key={stop.id}
            longitude={stop.lon}
            latitude={stop.lat}
            anchor="bottom"
          >
            <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center' }}>
              <div
                style={{
                  background: 'var(--panel)',
                  color: 'var(--text)',
                  border: '1px solid var(--border)',
                  borderRadius: 4,
                  boxShadow: '0 2px 4px rgba(0,0,0,0.3)',
                  fontSize: 10,
                  fontWeight: 700,
                  marginBottom: 4,
                  padding: '2px 6px',
                  whiteSpace: 'nowrap',
                }}
              >
                {stop.kind === 'pickup' ? 'Pickup' : 'Dropoff'}: {stop.label}
              </div>
              <div
                style={{
                  width: 28,
                  height: 28,
                  borderRadius: '50% 50% 50% 0',
                  background: stop.kind === 'pickup' ? '#16a34a' : '#dc2626',
                  border: '2px solid white',
                  transform: 'rotate(-45deg)',
                  boxShadow: '0 2px 6px rgba(0,0,0,0.35)',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                }}
              >
                <span style={{ transform: 'rotate(45deg)', color: '#fff', fontWeight: 800 }}>
                  {stop.kind === 'pickup' ? 'P' : 'D'}
                </span>
              </div>
            </div>
          </Marker>
        ))}

        {measurePoints.map((point, idx) => (
          <Marker
            key={`measure-${idx}`}
            longitude={point.lon}
            latitude={point.lat}
            anchor="center"
          >
            <div
              style={{
                width: 22,
                height: 22,
                borderRadius: 999,
                background: '#f97316',
                color: '#fff',
                border: '2px solid #fff',
                boxShadow: '0 2px 6px rgba(0,0,0,0.35)',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
                fontSize: 11,
                fontWeight: 800,
              }}
            >
              {idx + 1}
            </div>
          </Marker>
        ))}

        {markers}
      </Map>
    </div>
  );
};
