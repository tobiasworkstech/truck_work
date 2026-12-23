import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import type { Driver } from '../api/dispatch';
import { Truck, truckResource } from '../api/trucks';
import { ErrorBox } from './ErrorBox';

// Change or clear who drives a truck.
export function TruckDriver({ truck, drivers }: { truck: Truck; drivers: Pick<Driver, 'id' | 'name'>[] }) {
  const qc = useQueryClient();
  const current = truck.driver_id ?? '';
  // null until touched, so polling keeps showing the saved driver.
  const [choice, setChoice] = useState<string | null>(null);
  const value = choice ?? current;
  const name = (id: string) => drivers.find((d) => d.id === id)?.name ?? id.slice(0, 8);
  const save = useMutation({
    mutationFn: (driverId: string) => truckResource.setDriver(truck.id, driverId || null),
    onSuccess: () => setChoice(null),
    onSettled: () => qc.invalidateQueries({ queryKey: ['trucks'] }),
  });

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (value === current || save.isPending) return;
        const question = value
          ? `${truck.name} is assigned to ${name(current)}. Give it to ${name(value)} instead?`
          : `Remove ${name(current)} from ${truck.name}?`;
        if (current && !window.confirm(question)) return;
        save.mutate(value);
      }}
    >
      <ErrorBox error={save.error} />
      <div className="row filters">
        <label className="inline-field grow">
          Assigned driver
          <select value={value} onChange={(e) => setChoice(e.target.value)}>
            <option value="">No driver</option>
            {current && !drivers.some((d) => d.id === current) && <option value={current}>{name(current)}</option>}
            {drivers.map((d) => (
              <option key={d.id} value={d.id}>
                {d.name}
              </option>
            ))}
          </select>
        </label>
        <button type="submit" disabled={value === current || save.isPending}>
          {save.isPending ? 'Saving…' : 'Save driver'}
        </button>
      </div>
    </form>
  );
}
