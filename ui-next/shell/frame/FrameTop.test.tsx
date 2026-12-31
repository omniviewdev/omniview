import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { TabsProvider } from '../tabs/context';
import { staticTabs } from '../testing';
import { createScopeSeat } from './PageScope';
import { FrameTop } from './FrameTop';
import type { Place, PlacesSource, PlaceUnit, ShellPlaces } from './types';

// jsdom hides a `[popover]` that no rule shows, and what is hidden takes no focus: the setup's stand-in marks one that is shown.
beforeEach(() => {
  const shown = document.createElement('style');
  shown.textContent = '[data-test-popover-open] { display: block !important; }';
  document.head.append(shown);
  return () => {
    shown.remove();
  };
});
const maximise = vi.hoisted(() => vi.fn(async () => undefined));
vi.mock('@omniviewdev/runtime/runtime', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  Window: { IsMaximised: async () => false, ToggleMaximise: maximise },
}));

afterEach(cleanup);

const place = (name: string): Place => ({
  id: name,
  name,
  app: 'Cloud',
  identity: { visual: `conn:cloud/${name}`, name },
  kept: false,
});
const folder = (name: string, ...of: string[]): PlaceUnit => ({
  id: `folder:${name}`,
  folder: { name },
  places: of.map(place),
});
const alone = (name: string): PlaceUnit => ({ id: name, places: [place(name)] });

function mount(said: ShellPlaces, width = 1440) {
  vi.stubGlobal('innerWidth', width);
  let now = said;
  const listeners = new Set<() => void>();
  const choose = vi.fn<PlacesSource['choose']>();
  const home = vi.fn<PlacesSource['home']>();
  const tabs = staticTabs([{ title: 'Widgets', icon: 'box', path: ['Widgets'] }]);
  const app = vi.fn<() => void>();
  render(
    <MenuHost>
      <TabsProvider store={tabs}>
        <FrameTop
          places={{
            getSnapshot: () => now,
            subscribe: (listener) => {
              listeners.add(listener);
              return () => listeners.delete(listener);
            },
            of: () => 'home',
            here: () => 'home',
            choose,
            home,
            switcher: () => [],
            itemsOf: (id) => [{ kind: 'action', id: 'x', label: `Close ${id}`, onSelect: app }],
          }}
          homeMenu={() => [{ kind: 'action', id: 'app', label: 'Cloud', onSelect: app }]}
          row={tabs}
          prefix="tab"
          panelId="panel"
          onNewTab={undefined}
          scope={undefined}
          scopeLabel="scope"
          scopeSeat={createScopeSeat()}
        />
      </TabsProvider>
    </MenuHost>,
  );
  const say = (next: ShellPlaces): void => {
    act(() => {
      now = next;
      for (const listener of listeners) {
        listener();
      }
    });
  };
  const nav = screen.getByRole('navigation', { name: 'Places' });
  const drawn = () =>
    [...nav.querySelectorAll('[data-shell-part="place"]')].map((chip) =>
      chip.getAttribute('aria-label'),
    );
  return { choose, home, app, say, nav, drawn };
}

describe('the rows at the top of the window', () => {
  it('tell two long names apart in the row and at the head, and keep the cut while the pointer is there', () => {
    const west = 'harbor-production-payments-west-primary';
    const east = 'harbor-production-payments-east-primary';
    const of = (chip: Element | null) => {
      const cut = chip?.querySelector('[data-shell-part="cutName"]')?.cloneNode(true) as Element;
      for (const gone of cut.querySelectorAll('[data-shell-part="cutGone"]')) {
        gone.replaceWith('…');
      }
      return cut.textContent;
    };
    const both: ShellPlaces = { units: [alone(west), alone(east)], chosen: place(west) };
    const { nav, say } = mount(both);
    const chips = () => [...nav.querySelectorAll('[data-shell-part="place"]')].map(of);
    const cell = document.querySelector('[data-shell-part="headerCell"]')!;
    expect(chips()[0]).toContain('west');
    expect(chips()[1]).toContain('east');
    const apart = of(cell);
    expect(apart).toContain('west');

    fireEvent.pointerEnter(cell);
    say({ units: [alone(west)], chosen: place(west) });
    expect(of(cell)).toBe(apart);
    // A name alone is cut as before, once the pointer has left.
    fireEvent.pointerLeave(cell);
    expect(of(cell)).toBe(west);

    say(both);
    const before = chips()[0];
    fireEvent.pointerEnter(nav);
    say({ units: [alone(west)], chosen: place(west) });
    expect(chips()[0]).toBe(before);
    fireEvent.pointerLeave(nav);
    expect(chips()).toEqual([west]);
  });

  it('draw a place of several connections with two tiles, and say how many of them are production', () => {
    const several: Place = {
      ...place('eu + 2 more'),
      full: 'eu + us + lab',
      identity: undefined,
      several: {
        count: 3,
        tiles: [
          { identity: { visual: 'eu', name: 'eu' }, mark: undefined },
          {
            identity: { visual: 'us', name: 'us' },
            mark: { role: 'error', word: 'did not answer' },
          },
        ],
        marked: {
          environment: { word: 'production', production: true, doubt: 'replaced' },
          count: 2,
        },
      },
    };
    mount({ units: [{ id: 'all', places: [several] }], chosen: several });
    const cell = document.querySelector<HTMLElement>('[data-shell-part="headerCell"]')!;
    expect(cell).toHaveTextContent('eu + 2 more');
    expect(cell).toHaveTextContent(/production\? 2 of 3/i);
    expect(cell.querySelector('[data-shell-part="plate"]')).toHaveAttribute(
      'data-ov-tip',
      'production? 2 of 3\nMay be another system now',
    );
    expect(cell.querySelectorAll('[data-ov-part="avatar"]')).toHaveLength(2);
    expect(
      screen.getByRole('button', {
        name: /^Switch from eu \+ us \+ lab, production\? 2 of 3, May be another system now, us: did not answer/,
      }),
    ).toBeInTheDocument();
  });

  it('cut the name of a list once, keep how many more there are whole, and say all of them in the tip', () => {
    const several: Place = {
      ...place('…west-primary + 1 more'),
      identity: undefined,
      full: 'harbor-west-primary + harbor-east-primary',
      several: { count: 2, rest: ' + 1 more', tiles: [] },
    };
    const { nav, say } = mount({ units: [{ id: 'all', places: [several] }], chosen: several });
    const chip = nav.querySelector('[data-shell-part="place"]')!;
    expect(chip).toHaveTextContent('…west-primary + 1 more');
    // The whole of it has room: nothing is left for the layout to cut.
    expect(chip.querySelector('[data-shell-part="cutName"]')).toBeNull();
    expect(chip.getAttribute('data-ov-tip')).toContain('harbor-west-primary + harbor-east-primary');
    const cell = document.querySelector('[data-shell-part="headerCell"]')!;
    expect(cell.querySelector('[data-shell-part="cutRest"]')).toHaveTextContent('+ 1 more');
    // The layout cuts its end where there is no room, so its beginning has no ellipsis of its own.
    const title = cell.querySelector('[data-shell-part="cutName"]')!;
    expect(title.textContent).toBe('west-primary + 1 more');
    // Another has that very name: the ellipsis says that it is not that one.
    say({ units: [{ id: 'all', places: [several] }, alone('west-primary')], chosen: several });
    expect(cell.querySelector('[data-shell-part="cutName"]')?.textContent).toBe(
      '…west-primary + 1 more',
    );
    say({ units: [{ id: 'all', places: [several] }], chosen: several });
    expect(cell.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip')).toBe(
      'harbor-west-primary + harbor-east-primary',
    );
  });

  it('draw the places in their folders, mark the one on screen and head its tabs with it', () => {
    const { nav } = mount({
      units: [folder('Store', 'eu', 'us'), alone('lab')],
      chosen: place('us'),
    });
    const store = within(nav).getByRole('group', { name: 'Store' });
    expect(within(store).getByRole('button', { name: 'us, Cloud' })).toHaveAttribute(
      'aria-current',
      'true',
    );
    expect(within(nav).getByRole('button', { name: 'Home' })).not.toHaveAttribute('aria-current');
    expect(document.querySelector('[data-shell-part="headerCell"]')).toHaveTextContent('usCloud');
  });

  it.each([
    [{ word: 'Production', production: true }, 'Switch from us, Production, Cloud', 'Production'],
    [{ word: 'Staging', production: false }, 'Switch from us, Staging, Cloud', undefined],
  ])('say the environment of the place on screen once: %o', (environment, name, plate) => {
    mount({
      units: [alone('us')],
      chosen: { ...place('us'), word: environment.word, environment },
    });
    expect(screen.getByRole('button', { name })).toBeVisible();
    expect(document.querySelector('[data-shell-part="plate"]')?.textContent).toBe(plate);
  });

  it('end with the caption buttons in the window on Windows, which has none of the system, and with the tools elsewhere', () => {
    mount({ units: [alone('us')] });
    const row = () => screen.getByRole('banner', { name: 'Window' });
    expect(row().lastElementChild).toHaveAccessibleName('Window actions');
    cleanup();
    Object.assign(window, { chrome: { webview: { postMessage: () => undefined } } });
    try {
      mount({ units: [alone('us')] });
      expect(row().lastElementChild).toHaveAccessibleName('Window controls');
      expect(row().querySelector('[data-shell-part="safeArea"]')).toBeNull();
    } finally {
      Reflect.deleteProperty(window, 'chrome');
    }
  });

  it('maximize the window on Windows by a double click where either row moves it, and by none on a tab', () => {
    Object.assign(window, { chrome: { webview: { postMessage: () => undefined } } });
    try {
      mount({ units: [alone('us')] });
      const rows = ['[data-shell-part="dragLane"]', '[data-shell-part="tabRow"]'].map((part) =>
        document.querySelector<HTMLElement>(part)!,
      );
      for (const row of rows) {
        row.style.setProperty('--wails-draggable', 'drag');
        fireEvent.doubleClick(row);
      }

      expect(maximise).toHaveBeenCalledTimes(2);
      document
        .querySelector<HTMLElement>('[data-shell-part="tabStrip"]')!
        .style.setProperty('--wails-draggable', 'no-drag');
      fireEvent.doubleClick(screen.getByRole('tab', { name: 'Widgets' }));
      expect(maximise).toHaveBeenCalledTimes(2);
    } finally {
      Reflect.deleteProperty(window, 'chrome');
    }
  });

  it('go to a place on the press of a mouse and by the keyboard, once each', async () => {
    const user = userEvent.setup();
    const { choose, nav, home } = mount({ units: [alone('lab')] });
    await user.click(within(nav).getByRole('button', { name: 'lab, Cloud' }));
    expect(choose.mock.calls).toEqual([['lab']]);
    await user.keyboard('{Enter}');
    expect(choose).toHaveBeenCalledTimes(2);
    await user.click(within(nav).getByRole('button', { name: 'Home' }));
    expect(home).toHaveBeenCalledTimes(1);
  });

  it('fold a folder by hand, and list its places from there', async () => {
    const user = userEvent.setup();
    const { choose, nav, drawn } = mount({ units: [folder('Store', 'eu', 'us'), alone('lab')] });
    await user.click(within(nav).getByRole('button', { name: 'Store' }));
    expect(drawn()).toEqual(['lab, Cloud']);
    await user.click(within(nav).getByRole('button', { name: 'Store, 2 places' }));
    await user.click(screen.getByRole('menuitem', { name: /us/ }));
    expect(choose).toHaveBeenCalledWith('us');
  });

  it('find a place that has no room by its folder', async () => {
    const user = userEvent.setup();
    const units = Array.from({ length: 12 }, (_, at) =>
      folder(`Folder ${String(at)}`, `c${String(at)}`),
    );
    const { choose, nav } = mount({ units }, 1000);
    await user.click(within(nav).getByRole('button', { name: /more places/ }));
    await user.keyboard('folder 11{Enter}');

    expect(choose.mock.calls).toEqual([['c11']]);
    expect(screen.queryByRole('listbox')).toBeNull();
  });

  it('say in words what needs a look, also from a folder that is folded', async () => {
    const user = userEvent.setup();
    const store = folder('Store', 'eu', 'us');
    const { nav } = mount({
      units: [
        {
          ...store,
          places: [
            { ...place('eu'), mark: { kind: 'shell', word: 'A terminal is open' } },
            { ...place('us'), mark: { kind: 'failed', word: 'Not responding' } },
          ],
        },
      ],
    });
    expect(within(nav).getByRole('button', { name: 'us, Cloud, Not responding' })).toBeVisible();
    await user.click(within(nav).getByRole('button', { name: 'Store' }));
    expect(
      within(nav).getByRole('button', { name: 'Store, 2 places, us: Not responding' }),
    ).toBeVisible();
  });

  it('hold sixty connections at 1000 px, with the one on screen at the end whichever it is', () => {
    const units = Array.from({ length: 10 }, (_, at) =>
      folder(
        `F${String(at)}`,
        ...Array.from({ length: 6 }, (_one, n) => `c${String(at)}-${String(n)}`),
      ),
    );
    const { say, nav, drawn } = mount({ units, chosen: place('c9-5') }, 1000);
    expect(drawn()).toEqual(['c9-5, Cloud']);
    const others = () =>
      [...within(nav).getByRole('group', { name: 'Places' }).children]
        .slice(0, -1)
        .map((unit) => unit.getAttribute('aria-label') ?? unit.textContent);
    const before = others();
    expect(before.at(-1)).toMatch(/^\d+ more$/);
    say({ units, chosen: place('c0-0') });
    expect(drawn()).toEqual(['c0-0, Cloud']);
    expect(others()).toEqual(before);
  });

  it('are one stop of the keyboard, with the arrows between them, and have a menu each', async () => {
    const user = userEvent.setup();
    const { nav, app } = mount({ units: [folder('Store', 'eu', 'us')], chosen: place('eu') });
    const stops = within(nav)
      .getAllByRole('button')
      .filter((button) => button.tabIndex === 0);
    expect(stops.map((stop) => stop.getAttribute('aria-label'))).toEqual(['eu, Cloud']);
    stops[0].focus();
    await user.keyboard('{ArrowRight}');
    expect(document.activeElement).toHaveAccessibleName('us, Cloud');
    await user.pointer({ keys: '[MouseRight]', target: document.activeElement ?? nav });
    await user.click(screen.getByRole('menuitem', { name: 'Close us' }));
    expect(app).toHaveBeenCalledTimes(1);
  });

  it('keep what stands under the pointer until it has left, and say meanwhile what is new of it', () => {
    const { say, nav, drawn } = mount({ units: [alone('b')] });
    fireEvent.pointerEnter(nav);
    say({
      units: [
        alone('a'),
        { id: 'b', places: [{ ...place('b'), mark: { kind: 'failed', word: 'Not responding' } }] },
      ],
    });
    expect(drawn()).toEqual(['b, Cloud, Not responding']);
    fireEvent.pointerLeave(nav);
    expect(drawn()).toEqual(['a, Cloud', 'b, Cloud, Not responding']);
  });

  it('lead to the apps and the pages of the window from Home', async () => {
    const user = userEvent.setup();
    const { app } = mount({ units: [] });
    await user.click(screen.getByRole('button', { name: 'Apps and pages' }));
    await user.click(screen.getByRole('menuitem', { name: 'Cloud' }));
    expect(app).toHaveBeenCalledTimes(1);
  });
});
