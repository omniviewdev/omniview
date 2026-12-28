import { VisualSourceProvider } from '@omniviewdev/kit';
import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { fakeVisuals, type FakeVisuals } from '../testingVisuals';
import { StaticShell, staticTabs } from '../testing';

// The face of a tab whose page is about a resource (a detail page): the resource as the window's visual store has it, in the place the page's glyph had. The store is the backend's; here it is invented, by key.

const watched = vi.hoisted(() => vi.fn<(key?: string) => void>());
vi.mock('@omniviewdev/runtime/ui/v2', async (importOriginal) => ({
  ...(await importOriginal<typeof Runtime>()),
  useWatchedVisual: watched,
}));

afterEach(() => {
  cleanup();
  watched.mockClear();
});

const RESOURCE = 'res:["omniview.address.v1","acme","north","acme:/items",[],"orders-api"]';
const TYPE = 'type:acme/acme:/items';

function mount(visuals: FakeVisuals) {
  const tabs = staticTabs([
    {
      title: 'orders-api',
      icon: 'box',
      path: ['Acme', 'Items', 'orders-api'],
      subject: { visual: RESOURCE, type: TYPE, fallback: 'server' },
    },
    { title: 'Widgets', icon: 'layers', path: ['Acme', 'Widgets'] },
  ]);
  return render(
    <VisualSourceProvider source={visuals.source}>
      <StaticShell registration={{ plugin: { name: 'Acme' } }} tabs={tabs} />
    </VisualSourceProvider>,
  );
}

const tab = (name: string) => screen.getByRole('tab', { name });
const glyphOf = (name: string) =>
  tab(name).querySelector('[data-ov-glyph]')?.getAttribute('data-ov-glyph');
const pictureOf = (name: string) => tab(name).querySelector('img')?.getAttribute('src');

describe('a tab about a resource', () => {
  it("draws the resource as the store has it in place of its page's glyph: its own visual, else its type's, else the glyph of its kind; a tab about none draws its page's glyph", () => {
    mount(fakeVisuals({ [RESOURCE]: { icon: 'database' } }));
    expect(glyphOf('orders-api')).toBe('database');
    expect(glyphOf('Widgets')).toBe('layers');
    cleanup();

    mount(fakeVisuals({ [TYPE]: { icon: 'shield' } }));
    expect(glyphOf('orders-api')).toBe('shield');
    cleanup();

    mount(fakeVisuals());
    expect(glyphOf('orders-api')).toBe('server');
  });

  it("asks the host to keep the resource's own key up to date while the tab is open, and asks nothing for a tab that is about no resource", () => {
    mount(fakeVisuals());
    expect([...new Set(watched.mock.calls.map(([key]) => key))]).toEqual([RESOURCE]);
  });

  it("draws again the tab whose resource's visual the store changed, and no other tab", () => {
    const visuals = fakeVisuals();
    mount(visuals);
    const widgets = tab('Widgets').querySelector('[data-ov-glyph]');

    visuals.set(RESOURCE, { src: '/_visuals/orders.png' });

    expect(pictureOf('orders-api')).toBe('/_visuals/orders.png');
    expect(tab('Widgets').querySelector('[data-ov-glyph]')).toBe(widgets);
  });
});
