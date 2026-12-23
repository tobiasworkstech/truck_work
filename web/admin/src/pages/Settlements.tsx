import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { FormEvent, useState } from 'react';
import { driversApi } from '../api/dispatch';
import { downloadAuthed } from '../api/downloads';
import { Settlement, SettlementQuery, settlementsApi } from '../api/settlements';
import { ErrorBox } from '../components/ErrorBox';
import { formatCents, parseCents } from '../util/money';
import { isoDay, lastDay, rangeError } from '../util/settlement';

export function Settlements() {
  const today = new Date();
  const [driverId, setDriverId] = useState('');
  const [from, setFrom] = useState(isoDay(new Date(today.getFullYear(), today.getMonth(), 1)));
  const [to, setTo] = useState(lastDay(today));
  const [shown, setShown] = useState<SettlementQuery | null>(null);
  const [downloadError, setDownloadError] = useState<unknown>(null);
  const drivers = useQuery({ queryKey: ['drivers'], queryFn: () => driversApi.list() });
  const statement = useQuery({
    queryKey: ['settlement', shown],
    queryFn: () => settlementsApi.get(shown!),
    enabled: !!shown,
  });
  const problem = rangeError(from, to);
  const driverName = (id: string) => drivers.data?.find((d) => d.id === id)?.name ?? id.slice(0, 8);

  return (
    <>
      <div className="card">
        <h2>Settlement statement</h2>
        <p className="muted">Days are counted in the server&apos;s statement time zone (UTC unless configured).</p>
        <ErrorBox error={drivers.error} />
        <form
          className="row filters"
          onSubmit={(e) => {
            e.preventDefault();
            if (driverId && !problem) setShown({ driverId, from, to });
          }}
        >
          <label className="inline-field grow">
            Driver
            <select value={driverId} onChange={(e) => setDriverId(e.target.value)}>
              <option value="">{drivers.isLoading ? 'Loading drivers…' : 'Choose driver…'}</option>
              {drivers.data?.map((d) => (
                <option key={d.id} value={d.id}>
                  {d.name}
                </option>
              ))}
            </select>
          </label>
          <label className="inline-field">
            From
            <input type="date" value={from} onChange={(e) => setFrom(e.target.value)} />
          </label>
          <label className="inline-field">
            To
            <input type="date" value={to} onChange={(e) => setTo(e.target.value)} />
          </label>
          <button type="submit" disabled={!driverId || !!problem}>
            Show
          </button>
        </form>
        {problem && (
          <div className="banner" role="alert">
            {problem}
          </div>
        )}
      </div>

      {shown && (
        <div className="card">
          <div className="card-head">
            <h2>
              {driverName(shown.driverId)}, {shown.from} to {shown.to}
            </h2>
            <button
              type="button"
              className="secondary"
              disabled={!statement.data}
              onClick={() => {
                setDownloadError(null);
                downloadAuthed(settlementsApi.pdfPath(shown), `settlement_${shown.from}_${shown.to}.pdf`).catch(
                  setDownloadError,
                );
              }}
            >
              Download PDF
            </button>
          </div>
          <ErrorBox error={statement.error} />
          <ErrorBox error={downloadError} />
          {statement.isLoading && <p className="muted">Loading…</p>}
          {statement.data && <Statement data={statement.data} />}
        </div>
      )}

      {driverId && <AdjustmentForm key={driverId} driverId={driverId} driver={driverName(driverId)} />}
    </>
  );
}

export function Statement({ data }: { data: Settlement }) {
  const lines = data.lines ?? [];
  const adjustments = data.adjustments ?? [];
  const totals = data.totals ?? {};
  return (
    <>
      <h3>Paid payouts</h3>
      {lines.length === 0 ? (
        <p className="muted">Nothing was paid in this period.</p>
      ) : (
        <table className="stack-table">
          <thead>
            <tr>
              <th>Paid</th>
              <th>Job</th>
              <th style={{ textAlign: 'right' }}>Amount</th>
              <th style={{ textAlign: 'right' }}>Expenses</th>
            </tr>
          </thead>
          <tbody>
            {lines.map((l) => (
              <tr key={l.payout_id}>
                <td data-label="Paid">{l.paid_at ? new Date(l.paid_at).toLocaleDateString() : '—'}</td>
                <td data-label="Job">
                  <code>{l.job_id ? l.job_id.slice(0, 8) : '—'}</code>
                </td>
                <td data-label="Amount" style={{ textAlign: 'right' }}>
                  {formatCents(l.amount_cents)}
                </td>
                <td data-label="Expenses" style={{ textAlign: 'right' }}>
                  {formatCents(l.expenses_cents ?? 0)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <h3 style={{ marginTop: 16 }}>Adjustments (recorded, not paid automatically)</h3>
      {adjustments.length === 0 ? (
        <p className="muted">No adjustments.</p>
      ) : (
        <div className="list">
          {adjustments.map((a) => (
            <div key={a.id} className="list-item">
              <div className="top">
                <span className="title">{formatCents(a.amount_cents)}</span>
                <span className="muted">{a.date}</span>
              </div>
              <div className="sub pre wrap">{a.reason}</div>
            </div>
          ))}
        </div>
      )}
      <dl className="facts totals">
        <dt>Payouts</dt>
        <dd>{formatCents(totals.amount_cents)}</dd>
        <dt>Expenses</dt>
        <dd>{formatCents(totals.expenses_cents)}</dd>
        <dt>Adjustments</dt>
        <dd>{formatCents(totals.adjustments_cents)}</dd>
        <dt>Statement total</dt>
        <dd>
          <strong>{formatCents(totals.total_cents)}</strong>
        </dd>
      </dl>
      {Boolean(totals.adjustments_cents) && (
        <p className="muted">Adjustments are part of this total but are recorded, not paid automatically.</p>
      )}
    </>
  );
}

function AdjustmentForm({ driverId, driver }: { driverId: string; driver: string }) {
  const qc = useQueryClient();
  const [amount, setAmount] = useState('');
  const [reason, setReason] = useState('');
  const [date, setDate] = useState(isoDay(new Date()));
  const typed = parseCents(amount);
  // The server's limit is a million dollars either way.
  const cents = typed && Math.abs(typed) <= 100_000_000 ? typed : null;
  const add = useMutation({
    mutationFn: settlementsApi.addAdjustment,
    onSuccess: () => {
      setAmount('');
      setReason('');
      return qc.invalidateQueries({ queryKey: ['settlement'] });
    },
  });
  const ready = !!cents && reason.trim() !== '' && date !== '' && !add.isPending;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (ready) add.mutate({ driver_id: driverId, amount_cents: cents, reason: reason.trim(), date });
  };
  return (
    <div className="card form-card">
      <h2>Add adjustment for {driver}</h2>
      <p className="muted">
        An adjustment appears on statements only: it is <strong>recorded, not paid automatically</strong>.
      </p>
      <ErrorBox error={add.error} />
      <div role="status">{add.isSuccess && <div className="banner ok">Adjustment recorded.</div>}</div>
      <form onSubmit={submit}>
        <div className="field">
          <label htmlFor="adj-amount">Amount ($, negative to deduct)</label>
          <input id="adj-amount" inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} />
          {amount.trim() !== '' && !cents && (
            <span className="over">Enter an amount other than zero, up to 1,000,000, with at most two decimals.</span>
          )}
        </div>
        <div className="field">
          <label htmlFor="adj-reason">Reason</label>
          <input id="adj-reason" maxLength={500} value={reason} onChange={(e) => setReason(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="adj-date">Date</label>
          <input id="adj-date" type="date" value={date} onChange={(e) => setDate(e.target.value)} />
        </div>
        <button type="submit" disabled={!ready}>
          {add.isPending ? 'Saving…' : 'Record adjustment'}
        </button>
      </form>
    </div>
  );
}
