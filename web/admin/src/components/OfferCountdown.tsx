import { useNow } from '../hooks/useNow';
import { offerCountdown } from '../util/countdown';

export function OfferCountdown({ expiresAt }: { expiresAt: string | null | undefined }) {
  const now = useNow();
  const left = offerCountdown(expiresAt, now);
  if (!left) return null;
  return (
    <span className="countdown" title={`Offer expires ${new Date(expiresAt!).toLocaleTimeString()}`}>
      {left === 'expired' ? 'Offer expired' : `Offer expires in ${left}`}
    </span>
  );
}
