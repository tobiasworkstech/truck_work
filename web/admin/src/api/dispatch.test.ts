import { describe, expect, it, vi, beforeEach } from 'vitest';

// Mock the HTTP client so we assert the request shape (path + body) the
// onboard helpers build, without touching the network.
const post = vi.fn((_path: string, _body?: unknown) => Promise.resolve({}));
vi.mock('./client', () => ({
  dispatchApi: {
    get: vi.fn((_path: string) => Promise.resolve({})),
    post: (path: string, body?: unknown) => post(path, body),
  },
}));

import { driversApi, customersApi } from './dispatch';

describe('onboard API helpers', () => {
  beforeEach(() => post.mockClear());

  it('driversApi.onboard posts name+email to /drivers/onboard', () => {
    driversApi.onboard({ name: 'John Doe', email: 'john@x.com' });
    expect(post).toHaveBeenCalledWith('/drivers/onboard', {
      name: 'John Doe',
      email: 'john@x.com',
    });
  });

  it('customersApi.onboard posts name+email to /customers/onboard', () => {
    customersApi.onboard({ name: 'Acme', email: 'ops@acme.com' });
    expect(post).toHaveBeenCalledWith('/customers/onboard', {
      name: 'Acme',
      email: 'ops@acme.com',
    });
  });

  it('legacy create still targets the non-onboard route', () => {
    driversApi.create({ name: 'Jane' });
    expect(post).toHaveBeenCalledWith('/drivers', { name: 'Jane' });
  });
});
