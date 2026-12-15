import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { makePalette } from './core/palette/testing';
import { createAnnouncer, type PaletteBindings } from './palette/host';
import { installDialog } from './palette/testing';
import type { ShellRegistration } from './registration';
import { createSettingsControl } from './settings/host';
import { Shell } from './Shell';
import { staticTabs } from './testing';

// What the window's top row draws, in the order it draws it: Back and Forward, the strip of tabs and the drag lane after it, the page's scope, and the window actions. These are the parts, their order and their names, which the row's geometry is made of;
// the rectangles are the probes'. A row with nothing added to it is the row every test below is compared with.

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const WIDGETS = { title: 'Widgets', icon: 'box', path: ['Acme', 'north', 'Widgets'] } as const;
const SCOPE: ShellRegistration = { plugin: { name: 'Acme' }, scope: [{ label: 'Connection', icon: 'server', text: 'north' }] };
const NO_SCOPE: ShellRegistration = { plugin: { name: 'Acme' } };

type Extras = { readonly registration?: ShellRegistration; readonly palette?: boolean; readonly settings?: boolean };

function mount({ registration = SCOPE, palette = true, settings = true }: Extras = {}) {
  installDialog();
  const announcer = createAnnouncer();
  const bindings: PaletteBindings = { store: makePalette({ announce: announcer.announce }).palette, announcer, opening: () => ({}) };
  render(
    <Shell
      registration={registration}
      tabs={staticTabs([WIDGETS])}
      renderPage={() => null}
      empty={null}
      palette={palette ? bindings : undefined}
      settings={settings ? createSettingsControl({ load: async () => new Promise(() => undefined) }) : undefined}
    />,
  );
  return screen.getByRole('banner', { name: 'Window' });
}

/** What each child of the row is, by the part it says it is, else its role, else its tag. */
const partsOf = (row: HTMLElement): readonly string[] => [...row.children].map((child) => child.getAttribute('data-shell-part') ?? child.getAttribute('role') ?? child.tagName.toLowerCase());

describe('the top row', () => {
  it('draws Back and Forward, the tracks of the strip and the drag lane, the page\'s scope and the window actions, in that order, with nothing between the scope and the actions', () => {
    const row = mount();

    expect(partsOf(row)).toEqual(['group', 'div', 'div', 'lane', 'actions']);
    const [navigation, gap, tracks, scope, actions] = [...row.children] as HTMLElement[];
    expect(navigation).toBe(within(row).getByRole('group', { name: 'Navigation' }));
    expect(gap).toHaveAttribute('aria-hidden', 'true');
    expect(scope).toBe(within(row).getByRole('group', { name: 'Acme scope' }));
    expect(actions).toBe(within(row).getByRole('group', { name: 'Window actions' }));
    expect(scope.nextElementSibling).toBe(actions);
    expect(tracks).toContainElement(within(row).getByRole('tablist', { name: 'Open tabs' }));
  });

  it('ends the tracks with the drag lane, an empty element after the strip, so that the strip and the lane share what the scope and the actions leave', () => {
    const row = mount();

    const lane = row.querySelector('[data-shell-part="dragLane"]');
    expect(lane).toBeEmptyDOMElement();
    expect(lane).toBe(row.children[2]?.lastElementChild);
    expect(row.children[2]?.children).toHaveLength(2);
  });

  it('holds Search and Settings in the window actions, Search first', () => {
    const row = mount();

    const actions = within(row).getByRole('group', { name: 'Window actions' });
    expect(within(actions).getAllByRole('button').map((button) => button.getAttribute('data-shell-part'))).toEqual(['search', 'settings']);
  });

  it('has no element, width or gap for a page with no scope, and keeps the window actions\' track, empty and hidden, for a window with neither Search nor Settings', () => {
    const row = mount({ registration: NO_SCOPE, palette: false, settings: false });

    expect(partsOf(row)).toEqual(['group', 'div', 'div', 'actions']);
    const actions = row.querySelector('[data-shell-part="actions"]');
    expect(actions).toHaveAttribute('aria-hidden', 'true');
    expect(actions).not.toHaveAttribute('role');
    expect(actions).toBeEmptyDOMElement();
  });
});
