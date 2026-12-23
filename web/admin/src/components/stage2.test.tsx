import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import type { Incident } from '../api/incidents';
import { Invoices } from '../pages/Invoices';
import { ScheduleItem } from '../pages/Orders';
import { Payouts } from '../pages/Payouts';
import { IncidentItem } from './IncidentItem';
import { ReassignDialog } from './ReassignDialog';
import { SuggestedCharge } from './SuggestedCharge';
import { WaitingSummary } from './WaitingTime';

vi.mock('react-map-gl/maplibre', () => ({ default: () => null, Marker: () => null, NavigationControl: () => null }));

const render = (el: ReactElement, client = new QueryClient()) =>
  renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <MemoryRouter>{el}</MemoryRouter>
    </QueryClientProvider>,
  );

const incident: Incident = {
  id: 'i1',
  job_id: 'job12345-x',
  kind: 'breakdown',
  note: 'flat tyre',
  has_photo: true,
  status: 'open',
  created_at: '2026-12-22T10:00:00Z',
};

describe('IncidentItem', () => {
  it('shows an open problem with its photo and a resolve button', () => {
    const html = render(<IncidentItem incident={incident} driver="Bob" showJob />);
    expect(html).toContain('Breakdown');
    expect(html).toContain('flat tyre');
    expect(html).toContain('class="incident-photo"');
    expect(html).toContain('Resolve');
    expect(html).toContain('href="/jobs/job12345-x"');
  });

  it('shows a resolved one without controls or photo box', () => {
    const html = render(
      <IncidentItem
        incident={{ ...incident, has_photo: undefined, status: 'resolved', resolved_note: 'replaced' }}
        driver={null}
      />,
    );
    expect(html).toContain('replaced');
    expect(html).not.toContain('<button');
    expect(html).not.toContain('incident-photo');
  });
});

describe('SuggestedCharge', () => {
  const props = { onFill: () => {}, editable: true, amount: 0, cents: 4500, minutes: 90 };

  it('shows nothing without a suggestion', () => {
    for (const cents of [null, undefined, 0]) expect(render(<SuggestedCharge {...props} cents={cents} />)).toBe('');
  });

  it('offers to fill the charge only while the saved amount is 0', () => {
    const empty = render(<SuggestedCharge {...props} />);
    expect(empty).toContain('Suggested waiting charge $45.00 (1 h 30 min)');
    expect(empty).toContain('Fill $45.00');
    const saved = render(<SuggestedCharge {...props} amount={400} />);
    expect(saved).not.toContain('<button');
    expect(saved).toContain('if it is not there yet');
  });

  it('is plain text on a record that can no longer change', () => {
    const html = render(<SuggestedCharge {...props} editable={false} />);
    expect(html).not.toContain('<button');
    expect(html).not.toContain('if it is not there yet');
  });
});

describe.each([
  ['invoice', Invoices, ['invoices', '']],
  ['payout', Payouts, ['payouts', '']],
])('%s page', (_name, Page, key) => {
  const page = (amount: number) => {
    const row = {
      id: 'r1',
      driver_id: 'd1',
      customer_id: null,
      job_id: null,
      status: 'pending',
      amount,
      created_at: '2026-12-22T10:00:00Z',
      updated_at: '2026-12-22T10:00:00Z',
      detention_minutes: 90,
      detention_suggested_cents: 4500,
    };
    const qc = new QueryClient();
    qc.setQueryData(key, { pages: [{ items: [row] }], pageParams: [''] });
    return render(<Page />, qc);
  };

  it('has no fill button once an amount is saved', () => {
    const html = page(450);
    expect(html).toContain('Suggested waiting charge $45.00');
    expect(html).toContain('if it is not there yet');
    expect(html).not.toContain('>Fill ');
    expect(html).not.toContain('Add to amount');
  });

  it('offers to fill an amount of 0', () => {
    expect(page(0)).toContain('>Fill $45.00<');
  });
});

describe('WaitingSummary', () => {
  const data = {
    job_id: 'j',
    on_site_minutes: 75,
    free_minutes: 30,
    billable_minutes: 45,
    customer_cents: 4500,
    driver_cents: 1500,
    running: true,
  };
  it('shows a running clock and both charges', () => {
    const html = render(<WaitingSummary data={data} />);
    expect(html).toContain('1 h 15 min so far');
    expect(html).toContain('$45.00');
    expect(html).toContain('$15.00');
  });
  it('has an empty state', () => {
    expect(render(<WaitingSummary data={{ ...data, on_site_minutes: 0, running: false }} />)).toContain(
      'No waiting time yet',
    );
  });
});

describe('ReassignDialog', () => {
  it('requires a driver and a reason before it can be sent', () => {
    const html = render(
      <ReassignDialog
        jobId="j"
        currentDriver="Bob"
        choices={[{ id: 'd', name: 'Ann', on_duty: false }]}
        onClose={() => {}}
        onDone={() => {}}
      />,
    );
    expect(html).toContain('<dialog');
    expect(html).toContain('Ann · off duty');
    expect(html).toMatch(/<textarea[^>]*required/);
    expect(html).toMatch(/<button type="submit" disabled="">Reassign/);
  });
});

describe('ScheduleItem', () => {
  it('offers pause for an active schedule and resume for a paused one', () => {
    const schedule = {
      id: 's',
      active: true,
      weekdays: [1, 2],
      local_time: '07:00',
      timezone: 'UTC',
      start_date: '2027-01-04',
      template: { customer_id: 'c', pickup: 'A', dropoff: 'B', loads_ordered: 3 },
    };
    expect(render(<ScheduleItem schedule={schedule} customerName={() => 'Acme'} />)).toContain('>Pause<');
    expect(render(<ScheduleItem schedule={{ ...schedule, active: false }} customerName={() => 'Acme'} />)).toContain(
      '>Resume<',
    );
  });
});
