import { useEffect, useState } from 'react';

/**
 * Visible signal that a page is polling the backend.
 *
 * The chip pulses the small green dot every second so the user can see
 * the page is "alive" even when nothing on the screen actually changed,
 * and reads back the cadence + relative time since the last fetch.
 *
 * Pass `lastUpdatedAt` from react-query (`q.dataUpdatedAt`) to surface
 * "5s ago", otherwise the chip just advertises the cadence.
 */
export function AutoRefresh({
  intervalMs,
  lastUpdatedAt,
  label = 'Live',
  paused = false,
}: {
  intervalMs: number;
  lastUpdatedAt?: number;
  label?: string;
  /**
   * When true the chip stops ticking and renders a static, non-live state
   * (no pulse, no cadence/ago readout). Use it for terminal records — e.g. a
   * completed job — where the parent has also stopped its refetch interval,
   * so a climbing "Xs ago" counter would falsely imply data is still flowing.
   */
  paused?: boolean;
}) {
  // Forces a re-render every second so the relative timestamp keeps
  // ticking — react-query only fires data updates at intervalMs. Skip the
  // ticker entirely when paused: the record is terminal.
  const [, setTick] = useState(0);
  useEffect(() => {
    if (paused) return;
    const t = setInterval(() => setTick((n) => n + 1), 1000);
    return () => clearInterval(t);
  }, [paused]);

  const ago = lastUpdatedAt ? Math.max(0, Math.round((Date.now() - lastUpdatedAt) / 1000)) : null;
  const cadence = intervalMs >= 1000 ? `${Math.round(intervalMs / 1000)}s` : `${intervalMs}ms`;

  if (paused) {
    return (
      <span
        title="Not auto-refreshing — this record is complete"
        style={{
          display: 'inline-flex',
          alignItems: 'center',
          gap: 6,
          fontSize: 11,
          textTransform: 'uppercase',
          letterSpacing: '0.06em',
          color: 'var(--muted)',
          border: '1px solid var(--border)',
          borderRadius: 999,
          padding: '2px 8px',
          background: 'var(--panel-2)',
        }}
      >
        <span
          aria-hidden="true"
          style={{
            width: 6,
            height: 6,
            borderRadius: '50%',
            background: 'var(--muted, #94a3b8)',
          }}
        />
        <span>{label}</span>
      </span>
    );
  }

  return (
    <span
      title={`Auto-refreshing every ${cadence}`}
      style={{
        display: 'inline-flex',
        alignItems: 'center',
        gap: 6,
        fontSize: 11,
        textTransform: 'uppercase',
        letterSpacing: '0.06em',
        color: 'var(--muted)',
        border: '1px solid var(--border)',
        borderRadius: 999,
        padding: '2px 8px',
        background: 'var(--panel-2)',
      }}
    >
      <span
        aria-hidden="true"
        style={{
          width: 6,
          height: 6,
          borderRadius: '50%',
          background: 'var(--ok, #4ec9b0)',
          // Use the cadence as the animation period so the dot pulse
          // visually maps to the polling interval.
          animation: `tw-pulse ${Math.max(1.2, intervalMs / 1000)}s ease-in-out infinite`,
        }}
      />
      <style>{`@keyframes tw-pulse {
        0%, 100% { opacity: 1; transform: scale(1); }
        50%      { opacity: 0.3; transform: scale(0.7); }
      }`}</style>
      <span>{label}</span>
      <span style={{ opacity: 0.7 }}>· {cadence}</span>
      {ago !== null && <span style={{ opacity: 0.7 }}>· {ago}s ago</span>}
    </span>
  );
}
