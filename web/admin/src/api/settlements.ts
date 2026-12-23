import { payoutsApi } from './client';

export interface SettlementLine {
  payout_id: string;
  job_id?: string | null;
  paid_at?: string | null;
  amount_cents: number;
  expenses_cents?: number;
}

export interface Adjustment {
  id: string;
  amount_cents: number;
  reason: string;
  date: string;
}

export interface Settlement {
  driver_id: string;
  from: string;
  to: string;
  lines?: SettlementLine[] | null;
  adjustments?: Adjustment[] | null;
  totals?: {
    amount_cents?: number;
    expenses_cents?: number;
    adjustments_cents?: number;
    total_cents?: number;
  };
}

export interface SettlementQuery {
  driverId: string;
  from: string;
  to: string;
}

const query = (p: SettlementQuery) => new URLSearchParams({ driver_id: p.driverId, from: p.from, to: p.to }).toString();

export const settlementsApi = {
  get: (p: SettlementQuery) => payoutsApi.get<Settlement>(`/settlements?${query(p)}`),
  pdfPath: (p: SettlementQuery) => `/api/payouts/settlements/pdf?${query(p)}`,
  addAdjustment: (input: { driver_id: string; amount_cents: number; reason: string; date: string }) =>
    payoutsApi.post<Adjustment>('/settlement-adjustments', input),
};
