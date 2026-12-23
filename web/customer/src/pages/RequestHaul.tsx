import { useMutation, useQueryClient } from '@tanstack/react-query';
import { FormEvent, ReactNode, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { bookingsApi } from '../api/dispatch';
import { ApiError } from '../api/client';
import { ErrorBox } from '../components/ErrorBox';
import { loginRedirect, useSession } from '../auth/session';
import { BookingForm, EMPTY_FORM, LIMITS, toRequest, validateBooking } from '../util/bookingForm';

export function RequestHaul() {
  const nav = useNavigate();
  const qc = useQueryClient();
  const { claims, loading } = useSession();
  const [form, setForm] = useState<BookingForm>(EMPTY_FORM);
  const [submitted, setSubmitted] = useState(false);
  const errors = submitted ? validateBooking(form, Date.now()) : {};

  const create = useMutation({
    mutationFn: () => bookingsApi.create(toRequest(form, claims?.sub)),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['booking-requests'] });
      nav('/requests');
    },
  });

  if (loading && !claims) return <p className="muted">Checking session…</p>;
  if (!claims) {
    return (
      <div className="card">
        <h2>Request a haul</h2>
        <p className="muted">Sign in to request a haul.</p>
        <button onClick={() => loginRedirect()}>Sign in</button>
      </div>
    );
  }

  const set = (key: keyof BookingForm) => (e: { target: { value: string } }) =>
    setForm((f) => ({ ...f, [key]: e.target.value }));

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setSubmitted(true);
    if (Object.keys(validateBooking(form, Date.now())).length === 0) create.mutate();
  };

  const field = (key: keyof BookingForm, label: string, control: (props: object) => ReactNode) => (
    <div className="field">
      <label htmlFor={key}>{label}</label>
      {control({
        id: key,
        value: form[key],
        onChange: set(key),
        'aria-invalid': errors[key] ? true : undefined,
        'aria-describedby': errors[key] ? `${key}-error` : undefined,
      })}
      {errors[key] && (
        <span className="field-error" id={`${key}-error`}>
          {errors[key]}
        </span>
      )}
    </div>
  );

  const tooMany = create.error instanceof ApiError && create.error.status === 429;

  return (
    <form className="card form" onSubmit={submit} noValidate>
      <h2>Request a haul</h2>
      <p className="muted">Dispatch reviews every request before a job is booked.</p>
      {field('pickup', 'Pickup address', (p) => <input {...p} maxLength={LIMITS.address} />)}
      {field('pickupLink', 'Pickup map link or coordinates (optional)', (p) => (
        <input {...p} placeholder="41.88, -87.63" />
      ))}
      {field('dropoff', 'Dropoff address', (p) => <input {...p} maxLength={LIMITS.address} />)}
      {field('dropoffLink', 'Dropoff map link or coordinates (optional)', (p) => <input {...p} />)}
      {field('material', 'Material', (p) => (
        <input {...p} maxLength={LIMITS.material} placeholder="e.g. gravel, 14 tons" />
      ))}
      {field('when', 'Pickup time wanted', (p) => <input {...p} type="datetime-local" />)}
      {field('notes', 'Notes (optional)', (p) => <textarea {...p} rows={3} maxLength={LIMITS.notes} />)}
      {tooMany ? (
        <div className="error" role="alert">
          You already have 20 requests waiting. Withdraw one or wait for dispatch to answer.
        </div>
      ) : (
        <ErrorBox error={create.error} />
      )}
      <div className="row">
        <button type="submit" disabled={create.isPending}>
          {create.isPending ? 'Sending…' : 'Send request'}
        </button>
        <Link to="/requests" className="muted">
          My requests
        </Link>
      </div>
    </form>
  );
}
