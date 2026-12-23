import { describe, expect, it } from 'vitest';
import { photoUrl } from './photoUrl';

const gw = 'http://gw:8090';
const want = 'http://gw:8090/api/tickets/tickets/t1/photos/0';

describe('photoUrl', () => {
  it('accepts absolute and relative forms', () => {
    expect(photoUrl('http://localhost:8082/tickets/t1/photos/0', gw)).toBe(want);
    expect(photoUrl('/tickets/t1/photos/0', gw)).toBe(want);
    expect(photoUrl('tickets/t1/photos/0', gw)).toBe(want);
    expect(photoUrl('/api/tickets/tickets/t1/photos/0', gw)).toBe(want);
    expect(photoUrl('http://localhost:8090/api/tickets/tickets/t1/photos/0', gw)).toBe(want);
  });
  it('leaves other URLs alone', () => {
    expect(photoUrl('https://cdn.example/a.jpg', gw)).toBe('https://cdn.example/a.jpg');
  });
});
