import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { SidebarContextV1, SidebarNodeV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import { acme } from '../testing';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { ConnectionsApi } from './connections';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// The tab on screen alone says where the window is: the rail, the sidebar and the new tab follow it, and nothing else remembers an app or a connection. Two invented plugins with connections; the tree of each says the connection it was asked for.

const useNodes = ({ route }: SidebarContextV1): readonly SidebarNodeV1[] => [
  { id: 'widgets', label: `Widgets in ${route.connection ?? 'none'}`, icon: 'box' },
  { id: 'gadgets', label: `Gadgets in ${route.connection ?? 'none'}`, icon: 'box' },
];
const plugin = (id: string, name: string): PluginEntry => ({
  id,
  name,
  phase: 'ready',
  contribution: acme({
    plugin: { name },
    sidebar: { label: `${name} navigation`, title: name, nodes: [], useNodes },
    pages: {
      ...acme().pages,
      landing: {
        kind: 'custom',
        scope: 'plugin',
        title: `${name} start`,
        icon: 'house',
        Body: () => <p>{`Choose a place of ${name}`}</p>,
      },
    },
    landing: 'landing',
  }),
});
const ORCHARD = plugin('orchard', 'Orchard');
const HARBOUR = plugin('harbour', 'Harbour');
const BROKEN: PluginEntry = {
  id: 'broken',
  name: 'Broken',
  phase: 'failed',
  failure: { kind: 'missing', message: 'The interface could not be read.' },
};

type SavedTab = readonly [id: string, plugin: string, page: string, connection?: string];
/** The text of a window saved with these tabs, `active` on screen. */
const windowOf = (tabs: readonly SavedTab[], active: string | null) =>
  JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active,
      tabs: tabs.map(([id, of, contribution, connection]) => ({
        id,
        route: { plugin: of, contribution, params: connection === undefined ? {} : { connection } },
        pinned: false,
      })),
    },
    panel: { version: 1 },
  });

function mount(
  text: string | undefined,
  entries: readonly PluginEntry[] = [ORCHARD, HARBOUR],
  over: Partial<PluginHostProps> = {},
) {
  const memory = memoryStorage(text);
  const props: PluginHostProps = {
    plugins: { getSnapshot: () => entries, subscribe: () => () => undefined },
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    session: openSession(memory.storage, text),
    ...over,
  };
  const view = render(<PluginHost {...props} />);
  return {
    /** Closes the window and opens it again on what it saved. */
    restart: async () => {
      view.unmount();
      await act(async () => {
        await Promise.resolve();
      });
      mount(memory.text(), entries);
    },
  };
}

/** A window with these tabs, that a person went through in this order: the last is on screen. */
function used(saved: readonly SavedTab[], ...ids: readonly string[]) {
  const opened = mount(windowOf(saved, ids[0] ?? null));
  for (const id of ids.slice(1)) {
    fireEvent.click(tabs()[saved.findIndex((tab) => tab[0] === id)]);
  }

  return opened;
}

// Read by the attributes, not by the role: the random walk asks them hundreds of times, and a query by role reads the whole window's styles.
const every = (selector: string) => [...document.querySelectorAll<HTMLElement>(selector)];
const tabs = () => every('[aria-label="Open tabs"] [role="tab"]');
const shownTab = () => tabs().findIndex((tab) => tab.getAttribute('aria-selected') === 'true');
const railButtons = () =>
  every('[data-shell-part="rail"] [role="group"][aria-label="Plugins"] button');
const railButton = (name: string) =>
  railButtons().find((button) => button.getAttribute('aria-label') === name) ??
  expect.fail(`the rail has no ${name}`);
const railCurrent = () =>
  railButtons()
    .filter((button) => button.hasAttribute('aria-current'))
    .map((button) => button.getAttribute('aria-label'));
const sidebars = () =>
  every('nav[aria-label$=" navigation"]').map((nav) => nav.getAttribute('aria-label'));
const treeRows = () => every('[role="treeitem"]').map((row) => row.textContent);
const scope = () => every('[role="group"][aria-label$=" scope"]')[0]?.textContent;

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const NORTH: SavedTab = ['n', 'orchard', 'widgets', 'north'];
const SOUTH: SavedTab = ['s', 'orchard', 'widgets', 'south'];
const PIER: SavedTab = ['p', 'harbour', 'widgets', 'pier'];
const HOME_TAB: SavedTab = ['h', 'host', 'home'];

describe('an entry of the rail', () => {
  it('shows the tab of the app that was used last, with the sidebar of its connection beside it (G1, G6, G14)', () => {
    used([NORTH, SOUTH, PIER], 's', 'n', 'p');
    fireEvent.click(railButton('Orchard'));

    expect(shownTab()).toBe(0);
    expect(tabs()).toHaveLength(3);
    expect(scope()).toContain('north');
    expect(railCurrent()).toEqual(['Orchard']);
    expect(sidebars()).toEqual(['Orchard navigation']);
    expect(treeRows()).toEqual(['Widgets in north', 'Gadgets in north']);

    // What the sidebar opens is in the connection of the page it stands beside.
    fireEvent.click(screen.getByRole('treeitem', { name: 'Gadgets in north' }));
    expect(shownTab()).toBe(0);
    expect(scope()).toContain('north');
  });

  it('opens the landing of an app with no tab in a new tab, and never a connection', () => {
    used([PIER], 'p');
    fireEvent.click(railButton('Orchard'));

    expect(tabs().map((tab) => tab.textContent)).toEqual([
      expect.stringContaining('Widgets'),
      'Orchard start',
    ]);
    expect(shownTab()).toBe(1);
    expect(railCurrent()).toEqual(['Orchard']);
  });

  it('opens the landing after the last tab of the app was closed: its connection is not remembered (G10)', () => {
    used([PIER, NORTH], 'p', 'n');
    fireEvent.keyDown(tabs()[1], { key: 'Delete' });
    fireEvent.click(railButton('Orchard'));

    expect(screen.getByText('Choose a place of Orchard')).toBeInTheDocument();
  });

  it('does nothing for the app on screen', () => {
    used([NORTH, SOUTH], 'n', 's');
    fireEvent.click(railButton('Orchard'));

    expect(tabs()).toHaveLength(2);
    expect(shownTab()).toBe(1);
  });

  it('shows the open tab from a page of the host too, and opens no second one (G11)', () => {
    used([NORTH, HOME_TAB], 'n', 'h');
    expect(railCurrent()).toEqual([]);
    fireEvent.click(railButton('Orchard'));

    expect(tabs()).toHaveLength(2);
    expect(shownTab()).toBe(0);
  });

  it('leads to the same tab after a restart: the order of the strip says nothing of what was used (G2)', async () => {
    const { restart } = used([SOUTH, PIER, NORTH], 'n', 's', 'p');
    await restart();
    expect(shownTab()).toBe(1);
    fireEvent.click(railButton('Orchard'));

    expect(shownTab()).toBe(0);
    expect(scope()).toContain('south');
  });

  it('is current for a plugin that did not load while its page is on screen, with no sidebar of another', () => {
    mount(windowOf([NORTH], 'n'), [ORCHARD, BROKEN]);
    fireEvent.click(railButton('Broken, did not load'));

    expect(railCurrent()).toEqual(['Broken, did not load']);
    expect(sidebars()).toEqual([]);
  });
});

describe('the sidebar', () => {
  it('stays with the last page of a connection closed, with none of its entries current', () => {
    mount(windowOf([NORTH], 'n'));
    fireEvent.keyDown(tabs()[0], { key: 'Delete' });

    expect(tabs()).toHaveLength(0);
    expect(sidebars()).toEqual(['Orchard navigation']);
    expect(screen.queryByRole('treeitem', { selected: true })).toBeNull();
  });

  it('is not reserved for a window with no tab while its plugins load', () => {
    mount(undefined, [ORCHARD, { id: 'slow', name: 'Slow', phase: 'loading' }]);

    expect(screen.queryByRole('navigation', { name: 'Loading navigation' })).toBeNull();
  });
});

describe('the new-tab control', () => {
  it("opens an empty tab of the page's app, with its sidebar (G8)", () => {
    used([PIER, NORTH], 'p', 'n');
    fireEvent.click(screen.getByRole('button', { name: 'New tab' }));

    expect(tabs()).toHaveLength(3);
    expect(tabs()[shownTab()]).toHaveTextContent('New tab');
    expect(railCurrent()).toEqual(['Orchard']);
    expect(sidebars()).toEqual(['Orchard navigation']);
  });

  it.each([
    ['a page of the host', windowOf([NORTH, HOME_TAB], 'h'), 2],
    ['a window with no tab', windowOf([], null), 0],
  ])('opens an empty tab of the window from %s', (_from, text, before) => {
    mount(text);
    expect(tabs()).toHaveLength(before);
    fireEvent.click(screen.getByRole('button', { name: 'New tab' }));

    expect(tabs()).toHaveLength(before + 1);
    expect(tabs()[shownTab()]).toHaveTextContent('New tab');
    expect(railCurrent()).toEqual([]);
    expect(sidebars()).toEqual([]);
  });
});

describe('the new-tab control on the page of an app that failed', () => {
  it('opens an empty tab of the window, not the failure again', () => {
    mount(windowOf([['b', 'broken', 'widgets', 'x']], 'b'), [ORCHARD, BROKEN]);
    fireEvent.click(every('button[aria-label="New tab"]')[0]);
    expect(tabs()).toHaveLength(2);
    expect(tabs()[1]).toHaveTextContent('New tab');
    expect(railCurrent()).toEqual([]);
  });
});

describe('an open that waits for the list of connections', () => {
  /** An app with no landing: what it opens is read in a connection, so the press waits until the window knows them. */
  const waits = (entry: PluginEntry): PluginEntry => {
    if (entry.phase !== 'ready') {
      return entry;
    }

    const { landing: _landing, ...contribution } = entry.contribution;
    return { ...entry, contribution };
  };

  const slow = (tabs_: readonly SavedTab[], active: string | null) => {
    const list = Promise.withResolvers<void>();
    const connections = {
      states: async () => {
        await list.promise;
        return {
          orchard: [{ connection: { id: 'north', name: 'north' }, readiness: 'CONNECTED' }],
          harbour: [{ connection: { id: 'pier', name: 'pier' }, readiness: 'CONNECTED' }],
        };
      },
      onStatus: () => () => undefined,
      onSync: () => () => undefined,
    } as unknown as ConnectionsApi;
    mount(windowOf(tabs_, active), [waits(ORCHARD), waits(HARBOUR)], { connections });
    return async () => {
      await act(async () => {
        list.resolve();
        await Promise.resolve();
      });
    };
  };

  const OTHER_PIER: SavedTab = ['q', 'harbour', 'gadgets', 'pier'];

  it('shows what was asked for to a person who is still there', async () => {
    const listed = slow([PIER, OTHER_PIER], 'p');
    fireEvent.click(railButton('Orchard'));
    expect(tabs()).toHaveLength(2);
    await listed();

    expect(tabs()).toHaveLength(3);
    expect(railCurrent()).toEqual(['Orchard']);
  });

  it('opens nothing for a person who went to another tab since a press on the rail, also one who came back', async () => {
    const listed = slow([PIER, OTHER_PIER], 'p');
    fireEvent.click(railButton('Orchard'));
    fireEvent.click(tabs()[1]);
    fireEvent.click(tabs()[0]);
    await listed();

    expect(tabs()).toHaveLength(2);
    expect(shownTab()).toBe(0);
    expect(railCurrent()).toEqual(['Harbour']);
    expect(sidebars()).toEqual(['Harbour navigation']);
  });

  it('opens the last of two presses alone, from the empty window as well', async () => {
    const listed = slow([], null);
    fireEvent.click(railButton('Orchard'));
    fireEvent.click(railButton('Harbour'));
    await listed();

    expect(tabs()).toHaveLength(1);
    expect(railCurrent()).toEqual(['Harbour']);
  });
});

// One short walk of a fixed seed, on which each planted memory of a place is seen: an app that keeps its first connection, and a rail that keeps its app beside Home. The nightly probe walks many and longer (`ui-next/shell/probes/one-place-probe.mjs`).
const NIGHTLY = Number(process.env.ONE_PLACE_WALKS ?? 0);
const STEPS = NIGHTLY > 0 ? 60 : 24;

describe(`${String(STEPS)} random steps through the window`, () => {
  it.each(NIGHTLY > 0 ? Array.from({ length: NIGHTLY }, (_none, walk) => walk + 1) : [38])(
    'keep the rail, the sidebar, its connection and the scope of one page (G7), walk %i',
    (walk) => {
      let seed = walk;
      const next = (n: number) => {
        seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
        // The high bits: the low ones of such a generator repeat after a few steps.
        return (seed >>> 16) % n;
      };

      mount(windowOf([NORTH, PIER, SOUTH, HOME_TAB], 'n'));
      const some = (elements: readonly HTMLElement[], then: (element: HTMLElement) => void) => {
        if (elements.length > 0) {
          then(elements[next(elements.length)]);
        }
      };

      const click = (element: HTMLElement) => {
        fireEvent.click(element);
      };

      const steps: ReadonlyArray<() => void> = [
        () => {
          click(railButton('Orchard'));
        },
        () => {
          click(railButton('Harbour'));
        },
        () => {
          some(tabs(), click);
        },
        () => {
          some(tabs(), click);
        },
        () => {
          some(tabs(), (tab) => {
            fireEvent.keyDown(tab, { key: 'Delete' });
          });
        },
        () => {
          some(every('[role="treeitem"]'), (row) => {
            fireEvent.click(row, { ctrlKey: next(3) === 0 });
          });
        },
        () => {
          click(every('button[aria-label="New tab"]')[0]);
        },
        () => {
          some(every('button[aria-label="Back"], button[aria-label="Forward"]'), click);
        },
      ];
      const apps = new Set<string>();
      for (let i = 0; i < STEPS; i += 1) {
        const at = next(steps.length);
        steps[at]?.();
        const page = every('main')[0].getAttribute('aria-label')?.replace(' workspace', '') ?? '';
        const own = page === 'Omniview' ? undefined : page;
        const where = `step ${String(i)}, operation ${String(at)}, on ${page}`;
        expect(railCurrent(), where).toEqual(own === undefined ? [] : [own]);
        // The landing is read in no connection, and its tree says so.
        const connection = /north|south|pier/.exec(scope() ?? '')?.[0];
        expect(sidebars(), where).toEqual(own === undefined ? [] : [`${own} navigation`]);
        apps.add(page);
        // An empty tab, and a connection with no page open, have the sidebar of the connection and no lane that says it.
        if (shownTab() < 0 || tabs()[shownTab()].textContent === 'New tab') {
          continue;
        }

        expect(treeRows(), where).toEqual(
          own === undefined
            ? []
            : [`Widgets in ${connection ?? 'none'}`, `Gadgets in ${connection ?? 'none'}`],
        );
      }

      // The walk that stands for all of them goes everywhere.
      if (NIGHTLY === 0) {
        expect([...apps].sort()).toEqual(['Harbour', 'Omniview', 'Orchard']);
      }
    },
  );
});
