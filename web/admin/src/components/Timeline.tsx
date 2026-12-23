import type { TimelineEvent } from '../api/dispatch';
import { reasonLabel } from '../util/reasons';
import { StatusBadge } from './StatusBadge';

export function Timeline({
  events,
  driverName,
}: {
  events: TimelineEvent[];
  driverName: (id: string) => string;
}) {
  if (events.length === 0) return <p className="muted">No history recorded for this job.</p>;
  return (
    <ol className="timeline">
      {events.map((e, i) => (
        <li key={`${e.at}-${i}`}>
          <div className="row">
            <StatusBadge status={e.to} />
            <span className="muted">{new Date(e.at).toLocaleString()}</span>
            <span className="muted">
              {e.actor_role}
              {e.driver_id ? ` · ${driverName(e.driver_id)}` : ''}
            </span>
          </div>
          {e.reason && <div className="wrap">Reason: {reasonLabel(e.reason)}</div>}
          {e.note && <div className="muted">{e.note}</div>}
        </li>
      ))}
    </ol>
  );
}
