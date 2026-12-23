import { useQuery } from '@tanstack/react-query';
import { bookingsApi } from '../api/dispatch';

// Number of booking requests waiting for a decision, for the nav badge.
export function usePendingBookings(): string | null {
  const q = useQuery({
    queryKey: ['bookings', 'pending-count'],
    queryFn: () => bookingsApi.list({ status: 'pending', limit: 100 }),
    refetchInterval: 10_000,
  });
  const n = q.data?.booking_requests?.length ?? 0;
  if (n === 0) return null;
  return q.data?.next_cursor ? `${n}+` : String(n);
}
