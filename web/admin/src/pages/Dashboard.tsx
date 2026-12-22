import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueries } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import {
  driversApi,
  jobsApi,
  JOB_STATUSES,
  JobStatus,
} from '../api/dispatch';
import { ticketsResource, TICKET_STATUSES, TicketStatus } from '../api/tickets';
import { trackingResource } from '../api/tracking';
import { AutoRefresh } from '../components/AutoRefresh';
import { ErrorBox } from '../components/ErrorBox';
import { FlyTo, JobStop, LiveMap } from '../components/Map/LiveMap';
import { MapSearch, MapSearchSelection } from '../components/Map/MapSearch';
import { jobsInFlight, statusText } from '../util/status';

const COLLAPSE_KEY = 'dashboard.livemap.collapsed';

export function Dashboard() {
  const [mapCollapsed, setMapCollapsed] = useState<boolean>(() => {
    return localStorage.getItem(COLLAPSE_KEY) === '1';
  });
  useEffect(() => {
    localStorage.setItem(COLLAPSE_KEY, mapCollapsed ? '1' : '0');
  }, [mapCollapsed]);

  const [selection, setSelection] = useState<MapSearchSelection | null>(null);
  const [flyTo, setFlyTo] = useState<FlyTo | null>(null);

  const jobs = useQuery({
    queryKey: ['jobs'],
    queryFn: () => jobsApi.list(),
    refetchInterval: 5000,
  });
  const tickets = useQuery({
    queryKey: ['tickets'],
    queryFn: () => ticketsResource.list(),
    refetchInterval: 8000,
  });
  const liveLocations = useQuery({
    queryKey: ['tracking', 'live'],
    queryFn: () => trackingResource.live(),
    refetchInterval: 5000,
  });
  const drivers = useQuery({
    queryKey: ['drivers'],
    queryFn: () => driversApi.list(),
  });

  const visibleLiveLocations = useMemo(() => {
    if (!selection?.driverId) {
      return liveLocations.data || [];
    }
    return (liveLocations.data || []).filter((loc) => loc.DriverID === selection.driverId);
  }, [liveLocations.data, selection?.driverId]);

  const activeJobIds = [...new Set(visibleLiveLocations.map((loc) => loc.JobID))];
  const trajectoriesQueries = useQueries({
    queries: activeJobIds.map((jobId) => ({
      queryKey: ['tracking', 'history', jobId],
      queryFn: () => trackingResource.history(jobId),
      refetchInterval: 5000,
    })),
  });

  const trajectories = trajectoriesQueries
    .map((q) => q.data || [])
    .filter((history) => history.length > 1)
    .map((history) => history.map((loc) => [loc.Longitude, loc.Latitude]));

  const liveDriverIds = useMemo(
    () => new Set((liveLocations.data || []).map((l) => l.DriverID)),
    [liveLocations.data],
  );

  const mapLocations = visibleLiveLocations.map((loc) => {
    const d = drivers.data?.find((x) => x.id === loc.DriverID);
    const j = jobs.data?.jobs.find((x) => x.id === loc.JobID);
    return {
      id: loc.ID,
      job_id: loc.JobID,
      driver_id: loc.DriverID,
      lat: loc.Latitude,
      lon: loc.Longitude,
      heading: loc.Heading,
      driver_name: d?.name || loc.DriverID.slice(0, 8),
      status: j?.status || 'Unknown',
    };
  });

  const mapJobStops = useMemo<JobStop[]>(() => {
    const activeJobs = new Set(visibleLiveLocations.map((loc) => loc.JobID));
    return (jobs.data?.jobs || []).flatMap((job) => {
      if (!activeJobs.has(job.id)) return [];
      const stops: JobStop[] = [];
      if (job.pickup_lat != null && job.pickup_lng != null) {
        stops.push({
          id: `${job.id}:pickup`,
          job_id: job.id,
          kind: 'pickup',
          label: job.pickup,
          lat: job.pickup_lat,
          lon: job.pickup_lng,
        });
      }
      if (job.dropoff_lat != null && job.dropoff_lng != null) {
        stops.push({
          id: `${job.id}:dropoff`,
          job_id: job.id,
          kind: 'dropoff',
          label: job.dropoff,
          lat: job.dropoff_lat,
          lon: job.dropoff_lng,
        });
      }
      return stops;
    });
  }, [jobs.data?.jobs, visibleLiveLocations]);

  // When the user picks a search result, fly to that driver's live ping if any.
  useEffect(() => {
    if (!selection || !selection.driverId) return;
    const live = (liveLocations.data || []).find(
      (l) => l.DriverID === selection.driverId,
    );
    if (live) {
      setFlyTo({ lng: live.Longitude, lat: live.Latitude, zoom: 13 });
    }
  }, [selection, liveLocations.data]);

  const jobStats = JOB_STATUSES.reduce<Record<JobStatus, number>>(
    (acc, s) => ({ ...acc, [s]: 0 }),
    {} as Record<JobStatus, number>,
  );
  jobs.data?.jobs.forEach((j) => {
    jobStats[j.status] = (jobStats[j.status] ?? 0) + 1;
  });

  const ticketStats = TICKET_STATUSES.reduce<Record<TicketStatus, number>>(
    (acc, s) => ({ ...acc, [s]: 0 }),
    {} as Record<TicketStatus, number>,
  );
  tickets.data?.tickets.forEach((t) => {
    ticketStats[t.status] = (ticketStats[t.status] ?? 0) + 1;
  });

  const activeDrivers = (liveLocations.data || []).length;
  const inFlightJobs = jobsInFlight(jobStats);
  const openTickets = (ticketStats.pending || 0) + (ticketStats.in_progress || 0);

  return (
    <>
      <div className="card">
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 12, gap: 10, flexWrap: 'wrap' }}>
          <h2 style={{ margin: 0 }}>At a glance</h2>
          <AutoRefresh
            intervalMs={5000}
            lastUpdatedAt={Math.min(
              jobs.dataUpdatedAt || 0,
              tickets.dataUpdatedAt || 0,
              liveLocations.dataUpdatedAt || 0,
            ) || undefined}
          />
        </div>
        <div className="grid-stats">
          <div className="stat" style={{ borderLeft: '3px solid var(--ok)' }}>
            <div className="v">{activeDrivers}</div>
            <div className="l">live drivers</div>
          </div>
          <div className="stat" style={{ borderLeft: '3px solid var(--accent)' }}>
            <div className="v">{inFlightJobs}</div>
            <div className="l">jobs in flight</div>
          </div>
          <div className="stat" style={{ borderLeft: '3px solid var(--warn)' }}>
            <div className="v">{openTickets}</div>
            <div className="l">open tickets</div>
          </div>
          <div className="stat" style={{ borderLeft: '3px solid var(--muted)' }}>
            <div className="v">{drivers.data?.length ?? 0}</div>
            <div className="l">total drivers</div>
          </div>
        </div>
      </div>

      <div className="card">
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 12,
            flexWrap: 'wrap',
          }}
        >
          <h2 style={{ margin: 0 }}>Live Driver Locations</h2>
          <button
            className="secondary"
            type="button"
            onClick={() => setMapCollapsed((c) => !c)}
            aria-expanded={!mapCollapsed}
          >
            {mapCollapsed ? 'Expand ▾' : 'Collapse ▴'}
          </button>
        </div>

        {!mapCollapsed && (
          <>
            <div style={{ marginTop: 12 }}>
              <MapSearch
                drivers={drivers.data || []}
                liveDriverIds={liveDriverIds}
                selection={selection}
                onSelect={(s) => {
                  setSelection(s);
                  if (!s) setFlyTo(null);
                }}
              />
            </div>
            <div style={{ marginTop: 12 }}>
              <LiveMap
                locations={mapLocations}
                jobStops={mapJobStops}
                trajectories={trajectories}
                selectedDriverId={selection?.driverId ?? null}
                flyTo={flyTo}
              />
            </div>
          </>
        )}
      </div>

      <div className="card">
        <h2>Jobs</h2>
        <ErrorBox error={jobs.error} />
        <div className="grid-stats">
          {JOB_STATUSES.map((s) => (
            <div className="stat" key={s}>
              <div className="v">{jobStats[s]}</div>
              <div className="l">{statusText(s)}</div>
            </div>
          ))}
        </div>
        <p style={{ marginTop: 12 }}>
          <Link to="/jobs">View all jobs →</Link>
        </p>
      </div>

      <div className="card">
        <h2>Tickets</h2>
        <ErrorBox error={tickets.error} />
        <div className="grid-stats">
          {TICKET_STATUSES.map((s) => (
            <div className="stat" key={s}>
              <div className="v">{ticketStats[s]}</div>
              <div className="l">{statusText(s)}</div>
            </div>
          ))}
        </div>
        <p style={{ marginTop: 12 }}>
          <Link to="/tickets">View all tickets →</Link>
        </p>
      </div>
    </>
  );
}
