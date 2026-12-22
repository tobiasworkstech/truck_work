// Footer control for cursor-paginated lists. Shows how many rows are
// currently loaded and, when the keyset cursor reports more, a button to
// fetch the next page (appended via react-query's useInfiniteQuery).
export function LoadMore({
  shown,
  hasMore,
  isLoading,
  onMore,
}: {
  shown: number;
  hasMore: boolean;
  isLoading: boolean;
  onMore: () => void;
}) {
  if (shown === 0) return null;
  return (
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        gap: 12,
        padding: '16px 0 4px',
      }}
    >
      <span className="muted" style={{ fontSize: 12 }}>
        {shown} shown{hasMore ? ' · more available' : ''}
      </span>
      {hasMore && (
        <button className="secondary" style={{ padding: '4px 14px', fontSize: 12 }} onClick={onMore} disabled={isLoading}>
          {isLoading ? 'Loading…' : 'Load more'}
        </button>
      )}
    </div>
  );
}
