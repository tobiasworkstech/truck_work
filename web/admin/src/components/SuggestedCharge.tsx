import { centsText, minutesText } from '../util/detention';

// The suggestion beside an invoice or payout amount. The button is offered only
// while the saved amount is 0 and puts the charge itself in the field, so it can
// never be counted twice. Nothing is saved until staff press Save.
export function SuggestedCharge({
  cents,
  minutes,
  amount,
  editable,
  onFill,
  locked = false,
}: {
  cents: number | null | undefined;
  minutes?: number | null;
  amount: number;
  editable: boolean;
  onFill?: (value: number) => void;
  // A payment fixes the amount: the button stays, but cannot be used.
  locked?: boolean;
}) {
  if (!cents || cents <= 0) return null;
  return (
    <div className="suggestion">
      <span>
        Suggested waiting charge {centsText(cents)}
        {minutes ? ` (${minutesText(minutes)})` : ''}
      </span>
      {editable && amount > 0 && <span className="muted">Include it in the amount if it is not there yet.</span>}
      {(editable || locked) && !(amount > 0) && onFill && (
        <button type="button" className="secondary small" disabled={locked} onClick={() => onFill(cents / 100)}>
          Fill {centsText(cents)}
        </button>
      )}
    </div>
  );
}
