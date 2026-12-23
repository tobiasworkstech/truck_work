import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { FormEvent, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { customersApi } from '../api/dispatch';
import { ordersApi, schedulesApi } from '../api/orders';
import { ErrorBox } from '../components/ErrorBox';
import { LocationField } from '../components/LocationField';
import { toLocalInput } from '../util/localTime';
import { MAX_LOADS, OrderForm, orderBody, orderFormError, scheduleBody, WEEKDAYS } from '../util/orders';

function initialForm(): OrderForm {
  const inAnHour = toLocalInput(new Date(Date.now() + 3600_000).toISOString());
  return {
    customerId: '',
    pickup: '',
    pickupGeo: null,
    dropoff: '',
    dropoffGeo: null,
    material: '',
    loads: '1',
    scheduledAt: inAnHour,
    notes: '',
    repeat: false,
    weekdays: [1, 2, 3, 4, 5],
    localTime: '08:00',
    timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    startDate: inAnHour.slice(0, 10),
    endDate: '',
  };
}

export function OrderNew() {
  const nav = useNavigate();
  const qc = useQueryClient();
  const customers = useQuery({ queryKey: ['customers'], queryFn: () => customersApi.list() });
  const [form, setForm] = useState(initialForm);
  const set = (changes: Partial<OrderForm>) => setForm((f) => ({ ...f, ...changes }));
  const problem = orderFormError(form);

  const create = useMutation({
    mutationFn: async () => {
      if (form.repeat) {
        await schedulesApi.create(scheduleBody(form));
        return '/orders';
      }
      return `/orders/${(await ordersApi.create(orderBody(form))).id}`;
    },
    onSuccess: (to) => {
      qc.invalidateQueries({ queryKey: ['orders'] });
      qc.invalidateQueries({ queryKey: ['order-schedules'] });
      qc.invalidateQueries({ queryKey: ['jobs'] });
      nav(to);
    },
  });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!problem && !create.isPending) create.mutate();
  };

  return (
    <div className="card form-card">
      <h2>New order</h2>
      <ErrorBox error={customers.error || create.error} />
      {customers.data?.length === 0 && <p className="banner">Add a customer before creating an order.</p>}
      <form onSubmit={submit} noValidate>
        <div className="form-row">
          <label htmlFor="order-customer">Customer</label>
          <select id="order-customer" value={form.customerId} onChange={(e) => set({ customerId: e.target.value })}>
            <option value="">{customers.isLoading ? 'Loading…' : 'Choose customer…'}</option>
            {(customers.data ?? []).map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        </div>
        <LocationField
          label="Pickup"
          address={form.pickup}
          geo={form.pickupGeo}
          onChange={(pickup, pickupGeo) => set({ pickup, pickupGeo })}
        />
        <LocationField
          label="Dropoff"
          address={form.dropoff}
          geo={form.dropoffGeo}
          onChange={(dropoff, dropoffGeo) => set({ dropoff, dropoffGeo })}
        />
        <div className="form-row">
          <label htmlFor="order-material">Material (optional)</label>
          <input id="order-material" maxLength={100} value={form.material} onChange={(e) => set({ material: e.target.value })} />
        </div>
        <div className="form-row">
          <label htmlFor="order-loads">Number of loads</label>
          <input
            id="order-loads"
            type="number"
            min={1}
            max={MAX_LOADS}
            value={form.loads}
            onChange={(e) => set({ loads: e.target.value })}
          />
        </div>
        <div className="form-row">
          <label htmlFor="order-notes">Notes (optional)</label>
          <textarea id="order-notes" rows={2} maxLength={1000} value={form.notes} onChange={(e) => set({ notes: e.target.value })} />
        </div>

        <label className="check">
          <input type="checkbox" checked={form.repeat} onChange={(e) => set({ repeat: e.target.checked })} />
          Repeat this order on a schedule
        </label>

        {!form.repeat ? (
          <div className="form-row">
            <label htmlFor="order-time">Pickup time</label>
            <input
              id="order-time"
              type="datetime-local"
              value={form.scheduledAt}
              onChange={(e) => set({ scheduledAt: e.target.value })}
            />
          </div>
        ) : (
          <>
            <fieldset className="weekdays">
              <legend>Days</legend>
              {WEEKDAYS.map((d) => (
                <label key={d.value} className="check">
                  <input
                    type="checkbox"
                    checked={form.weekdays.includes(d.value)}
                    onChange={(e) =>
                      set({
                        weekdays: e.target.checked
                          ? [...form.weekdays, d.value]
                          : form.weekdays.filter((v) => v !== d.value),
                      })
                    }
                  />
                  {d.label}
                </label>
              ))}
            </fieldset>
            <div className="form-row">
              <label htmlFor="schedule-time">Pickup time on those days</label>
              <input id="schedule-time" type="time" value={form.localTime} onChange={(e) => set({ localTime: e.target.value })} />
            </div>
            <div className="form-row">
              <label htmlFor="schedule-zone">Time zone</label>
              <input id="schedule-zone" value={form.timezone} onChange={(e) => set({ timezone: e.target.value })} />
            </div>
            <div className="form-row">
              <label htmlFor="schedule-start">First date</label>
              <input id="schedule-start" type="date" value={form.startDate} onChange={(e) => set({ startDate: e.target.value })} />
            </div>
            <div className="form-row">
              <label htmlFor="schedule-end">Last date (optional)</label>
              <input id="schedule-end" type="date" value={form.endDate} onChange={(e) => set({ endDate: e.target.value })} />
            </div>
          </>
        )}

        {problem && <p className="muted">{problem}</p>}
        <div className="row">
          <button type="submit" disabled={problem !== null || create.isPending}>
            {create.isPending ? 'Saving…' : form.repeat ? 'Create schedule' : 'Create order'}
          </button>
          <button type="button" className="secondary" onClick={() => nav('/orders')}>
            Cancel
          </button>
        </div>
      </form>
    </div>
  );
}
