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
};
