const STATUS_LABELS: Record<string, string> = {
  en_route: 'En route to pickup',
  on_site: 'At pickup',
  en_route_dropoff: 'En route to dropoff',
};

export function StatusBadge({ status }: { status: string }) {
  const label = STATUS_LABELS[status] ?? status.replace(/_/g, ' ');
  return (
    <span className={`badge ${status}`} title={status}>
      {label}
    </span>
  );
}
