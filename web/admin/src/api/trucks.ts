import { cursorOf, listOf } from '../util/list';
import { trucksApi } from './client';

export interface Truck {
  id: string;
  name: string;
  type: string;
  status: string;
  location?: string;
  driver_id?: string | null;
  created_at: string;
  updated_at: string;
}

export interface InspectionItem {
  code: string;
  ok: boolean;
  note?: string | null;
}

// A driver's checklist. Not a legal compliance record.
export interface Inspection {
  id: string;
  truck_id?: string;
  driver_id?: string | null;
  kind: 'pre' | 'post';
  items?: InspectionItem[] | null;
  unsafe?: boolean;
  note?: string | null;
  created_at?: string;
  at?: string;
}

export interface TruckListResponse {
  items: Truck[];
}

export interface CreateTruckInput {
  name: string;
  type: string;
  status: string;
  location?: string;
  driver_id?: string;
}

// Paths include the `/trucks` resource segment — the gateway strips the
// `/api/trucks` prefix before forwarding to truck-svc's `GET /trucks`.
export const truckResource = {
  list: () => trucksApi.get<TruckListResponse>('/trucks'),
  get: (id: string) => trucksApi.get<Truck>(`/trucks/${id}`),
  create: (data: CreateTruckInput) => trucksApi.post<Truck>('/trucks', data),
  updateStatus: (id: string, status: string) => trucksApi.post<Truck>(`/trucks/${id}/status`, { status }),
  // null leaves the truck without a driver.
  setDriver: (id: string, driverId: string | null) =>
    trucksApi.put<Truck>(`/trucks/${id}/driver`, { driver_id: driverId }),
  // Newest first.
  inspections: async (id: string, cursor?: string) => {
    const q = cursor ? `?cursor=${encodeURIComponent(cursor)}` : '';
    const raw = await trucksApi.get<unknown>(`/trucks/${id}/inspections${q}`);
    return { inspections: listOf<Inspection>(raw, 'inspections', 'items'), next_cursor: cursorOf(raw) };
  },
};
