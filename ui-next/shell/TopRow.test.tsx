import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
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
const SCOPE: ShellRegistration = {
  plugin: { name: 'Acme' },
  scope: [{ label: 'Connection', icon: 'server', text: 'north' }],
};
const NO_SCOPE: ShellRegistration = { plugin: { name: 'Acme' } };

type Extras = {
  readonly registration?: ShellRegistration;
  readonly palette?: boolean;
  readonly settings?: boolean;
  readonly windowCommands?: PaletteBindings['windowCommands'];
  readonly onNewTab?: () => void;
};

function mount({
  registration = SCOPE,
  palette = true,
  settings = true,
  windowCommands,
  onNewTab,
}: Extras = {}) {
  installDialog();
  const announcer = createAnnouncer();
  const bindings: PaletteBindings = {
    store: makePalette({ announce: announcer.announce }).palette,
    announcer,
    opening: () => ({}),
    windowCommands,
  };
  render(
    <Shell
      registration={registration}
      tabs={staticTabs([WIDGETS])}
      onNewTab={onNewTab}
      renderPage={() => null}
      empty={null}
      palette={palette ? bindings : undefined}
      settings={
        settings
          ? createSettingsControl({ load: async () => new Promise(() => undefined) })
          : undefined
      }
    />,
  );
  return screen.getByRole('banner', { name: 'Window' });
}

/** What each child of the row is, by the part it says it is, else its role, else its tag. */
const partsOf = (row: HTMLElement): readonly string[] =>
  [...row.children].map(
    (child) =>
      child.getAttribute('data-shell-part') ??
      child.getAttribute('role') ??
      child.tagName.toLowerCase(),
  );

describe('the top row', () => {
  // WebKit's Tab passes by a button that names no tabindex (decision A14). The close control of a tab is out of the order on purpose: the strip is one stop.
  it('makes each of its buttons a Tab stop: Back and Forward, New tab, the scope and the window actions', () => {
    const row = mount({ onNewTab: () => undefined });
    const stops = within(row)
      .getAllByRole('button')
      .filter((button) => button.closest('[role="tablist"]') === null);

    expect(
      stops
        .filter((button) => button.getAttribute('tabindex') !== '0')
        .map((button) => button.getAttribute('aria-label')),
    ).toEqual([]);
    expect(stops.length).toBeGreaterThan(3);
  });
  it("draws Back and Forward, the tracks of the strip and the drag lane, the scope track holding the page's scope, and the window actions, in that order, with nothing between the scope and the actions", () => {
    const row = mount();

    expect(partsOf(row)).toEqual(['group', 'div', 'div', 'scopeTrack', 'actions']);
    const [navigation, gap, tracks, track, actions] = [...row.children] as HTMLElement[];
    expect(navigation).toBe(within(row).getByRole('group', { name: 'Navigation' }));
    expect(gap).toHaveAttribute('aria-hidden', 'true');
    expect(track).toContainElement(within(row).getByRole('group', { name: 'Acme scope' }));
    expect(actions).toBe(within(row).getByRole('group', { name: 'Window actions' }));
    expect(track.nextElementSibling).toBe(actions);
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
    expect(
      within(actions)
        .getAllByRole('button')
        .map((button) => button.getAttribute('data-shell-part')),
    ).toEqual(['search', 'settings']);
  });

  it('reserves the scope track on every page, the same element with the same attributes whether or not the page declares scope faces, and draws no lane in it for a page with none', () => {
    const withFaces = mount();
    const track = withFaces.querySelector('[data-shell-part="scopeTrack"]');
    const attributes = (element: Element | null) =>
      Object.fromEntries([...(element?.attributes ?? [])].map(({ name, value }) => [name, value]));
    expect(track?.querySelector('[data-shell-part="lane"]')).not.toBeNull();
    const wanted = attributes(track);
    cleanup();

    const without = mount({ registration: NO_SCOPE });
    const empty = without.querySelector('[data-shell-part="scopeTrack"]');
    expect(empty).toBeEmptyDOMElement();
    expect(attributes(empty)).toEqual(wanted);
    expect(partsOf(without)).toEqual(partsOf(withFaces));
  });

  it("keeps the scope track and the window actions' track, empty and hidden, for a page with no scope in a window with neither Search nor Settings", () => {
    const row = mount({ registration: NO_SCOPE, palette: false, settings: false });

    expect(partsOf(row)).toEqual(['group', 'div', 'div', 'scopeTrack', 'actions']);
    const actions = row.querySelector('[data-shell-part="actions"]');
    expect(actions).toHaveAttribute('aria-hidden', 'true');
    expect(actions).not.toHaveAttribute('role');
    expect(actions).toBeEmptyDOMElement();
  });

  it('holds Home and Plugins before Search and Settings, each a named button that runs its command and says its chord', async () => {
    const run = vi.fn();
    const row = mount({
      windowCommands: {
        items: [
          { id: 'host.home', title: 'Home', icon: 'house' },
          { id: 'host.plugins', title: 'Plugins', icon: 'puzzle' },
        ],
        run,
      },
    });

    const actions = within(row).getByRole('group', { name: 'Window actions' });
    const buttons = within(actions).getAllByRole('button');
    expect(buttons.map((button) => button.getAttribute('data-shell-part'))).toEqual([
      'homeButton',
      'pluginsButton',
      'search',
      'settings',
    ]);
    expect(buttons.map((button) => button.getAttribute('aria-label'))).toEqual([
      'Home',
      'Plugins',
      'Search',
      'Settings',
    ]);
    expect(buttons.map((button) => button.getAttribute('data-ov-tip')?.split('\n')[0])).toEqual([
      'Home',
      'Plugins',
      'Search',
      'Settings',
    ]);
    expect(buttons[0]?.querySelector('svg')).toHaveAttribute('data-ov-glyph', 'house');
    expect(buttons[1]?.querySelector('svg')).toHaveAttribute('data-ov-glyph', 'puzzle');

    const user = userEvent.setup();
    await user.click(within(actions).getByRole('button', { name: 'Plugins' }));
    await user.click(within(actions).getByRole('button', { name: 'Home' }));
    expect(run.mock.calls).toEqual([['host.plugins'], ['host.home']]);
  });

  it('says on a button how many things of its page need the person, with a dot, for as long as it says so, and a press leads there', async () => {
    let tell: (count: number, show?: () => void) => void = () => undefined;
    const stop = vi.fn();
    const pressed: string[] = [];
    const run = vi.fn(() => {
      pressed.push('run');
    });
    const row = mount({
      windowCommands: {
        items: [
          {
            id: 'host.data-sources',
            title: 'Data sources',
            icon: 'cable',
            needs: (next) => {
              tell = next;
              return stop;
            },
          },
        ],
        run,
      },
    });
    const actions = within(row).getByRole('group', { name: 'Window actions' });
    const button = () =>
      actions.querySelector<HTMLElement>('[data-shell-part="data-sourcesButton"]')!;
    const dot = () => button().querySelector('[data-shell-part="needsDot"][data-on]');

    expect(button()).toHaveAttribute('aria-label', 'Data sources');
    expect(dot()).toBeNull();
    act(() => {
      tell(1, () => {
        pressed.push('show');
      });
    });
    expect(button()).toHaveAttribute('aria-label', 'Data sources, 1 needs you');
    expect(button().getAttribute('data-ov-tip')?.split('\n')[0]).toBe('Data sources, 1 needs you');
    expect(dot()).not.toBeNull();
    // What needs the person is asked for before the page is shown.
    await userEvent.setup().click(button());
    expect(pressed).toEqual(['show', 'run']);
    act(() => {
      tell(2);
    });
    expect(button()).toHaveAttribute('aria-label', 'Data sources, 2 need you');
    act(() => {
      tell(0);
    });
    expect(button()).toHaveAttribute('aria-label', 'Data sources');
    expect(dot()).toBeNull();
    cleanup();
    expect(stop).toHaveBeenCalledOnce();
  });

  it('draws no Home or Plugins button for a window whose host names no such command', () => {
    const row = mount();

    expect(
      within(row)
        .getAllByRole('button')
        .filter((button) => button.closest('[data-shell-part="actions"]') !== null)
        .map((button) => button.getAttribute('data-shell-part')),
    ).toEqual(['search', 'settings']);
  });
});
