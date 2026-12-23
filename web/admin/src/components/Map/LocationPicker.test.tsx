import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { LocationPicker } from './LocationPicker';

// No DOM in these tests: record what goes through a portal and where to.
const portals = vi.hoisted(() => [] as unknown[]);
vi.mock('react-dom', () => ({
  createPortal: (node: unknown, target: unknown) => {
    portals.push(target);
    return node;
  },
}));
vi.mock('react-map-gl/maplibre', () => ({ default: () => null, Marker: () => null, NavigationControl: () => null }));

describe('LocationPicker', () => {
  afterEach(() => vi.unstubAllGlobals());

  // Inside a .card the overlay would be trapped by the card's transform.
  it('renders its dialog into the document body', () => {
    const body = {};
    vi.stubGlobal('document', { body });
    const html = renderToStaticMarkup(
      createElement(LocationPicker, { open: true, title: 'Pickup', onCancel: () => {}, onConfirm: () => {} }),
    );
    expect(html).toContain('role="dialog"');
    expect(portals).toEqual([body]);
  });
});
