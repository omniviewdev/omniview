import { Link } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useEffect } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LoadedSession } from '../../shell/session';
import { createPanelStore, type PaletteStore, type TabsStore } from '../../shell';
import type {
  ContextV1,
  ListPageV1,
  PageV1,
  SidebarNodeV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { acme, answering, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import type { ConnectionsApi, StateRecord } from './connections/api';
import * as palette from './palette/palette';
import { PluginHost } from './PluginHost';
import {
  INTENT_DEBOUNCE_MS,
  INTENT_DWELL_MS,
  INTENT_LIFETIME_MS,
  PREFETCH_RELEASE_MS,
} from './pages/prefetch';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE, type HostRoute } from './pages/route';

// Prefetch on intent, through the real window (`prefetch.tsx` is tested on its own): a person who rests the pointer on a sidebar entry or on a link, or highlights a row of the palette, is about to open a page, and the window
// mounts that page's own `usePrefetch` for as long as the intent lasts and a moment after. What is under test is what the window decides: which route an intent names, when a page may be warmed at all, and when a warm-up goes.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

// jsdom has no modal dialog: a stand-in that opens the element, as the attribute does (what a modal does in a real engine is the shell's probes').
const dialog = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
dialog.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

/** What the warm-ups did: the context each was called with, and how many are mounted now. */
const warm = { contexts: [] as ContextV1[], live: 0, log: [] as string[] };

/** A page's warm-up: it reads nothing, and says when it is mounted and when it is let go. */
function warming(name: string): (context: ContextV1) => void {
  return (context) => {
    warm.contexts.push(context);
    useEffect(() => {
      warm.live += 1;
      warm.log.push(`on ${name}`);
      return () => {
        warm.live -= 1;
        warm.log.push(`off ${name}`);
      };
    }, []);
  };
}

const linking: ListPageV1<Widget> = {
  ...widgetPage('Widgets', answering(WIDGETS)),
  definition: {
    ...widgetPage('Widgets', answering(WIDGETS)).definition,
    columns: [
      {
        id: 'name',
        header: 'Name',
        fit: 'flex',
        width: 160,
        text: (row) => row.name,
        cell: (row) => <Link to={{ page: 'gadgets' }}>{row.name}</Link>,
      },
    ],
  },
  usePrefetch: warming('widgets'),
};
const gadgets: ListPageV1<Widget> = {
  ...widgetPage('Gadgets', answering([{ key: 'g', name: 'gizmo' }], 'Gadgets')),
  usePrefetch: warming('gadgets'),
};
const plain = widgetPage('Plain', answering([{ key: 'p', name: 'pebble' }], 'Plain'));
const nodes: readonly SidebarNodeV1[] = [
  {
    id: 'group',
    label: 'Group',
    icon: 'layers',
    children: [
      { id: 'widgets', label: 'Widgets', icon: 'box' },
      { id: 'gadgets', label: 'Gadgets', icon: 'box' },
      { id: 'plain', label: 'Plain', icon: 'box' },
    ],
  },
];

const ready = (
  pages: Readonly<Record<string, PageV1>> = { widgets: linking, gadgets, plain },
): PluginEntry => ({
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme({ sidebar: { label: 'Acme navigation', title: 'Acme', nodes }, pages }),
});

function mount(
  initial: readonly PluginEntry[] = [ready()],
  over: Partial<Parameters<typeof PluginHost>[0]> = {},
  options: { readonly reactStrictMode?: boolean } = {},
) {
  const plugins = pluginSource(initial);
  let store: TabsStore | undefined;
  const started = over.link === undefined ? startedOn(initial) : undefined;
  const session: LoadedSession | undefined =
    started === undefined
      ? undefined
      : {
          ...started,
          attach: (parts) => {
            store = parts.tabs as TabsStore;
            return started.attach(parts);
          },
        };
  const view = render(
    <PluginHost
      plugins={plugins}
      inventory="ready"
      link={NO_ROUTE}
      session={session}
      panel={createPanelStore()}
      onRetry={vi.fn()}
      onRetryInventory={vi.fn()}
      {...over}
    />,
    options,
  );
  return { plugins, view, tabs: () => store! };
}

const entry = (name: string) => screen.getByRole('treeitem', { name });

const hover = (name: string) => {
  fireEvent.pointerEnter(entry(name), { pointerType: 'mouse' });
};

const leave = (name: string) => {
  fireEvent.pointerLeave(entry(name), { pointerType: 'mouse' });
};

const wait = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

beforeEach(() => {
  vi.useFakeTimers();
  warm.contexts.length = 0;
  warm.log.length = 0;
  warm.live = 0;
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('a pointer that rests on an entry of the sidebar', () => {
  it('warms the page the entry opens once it has rested, with the context the page would be given, and lets it go PREFETCH_RELEASE_MS after the pointer leaves', () => {
    mount();

    hover('Gadgets');
    wait(INTENT_DWELL_MS - 1);
    expect(warm.live).toBe(0);
    wait(1);

    expect(warm.log).toEqual(['on gadgets']);
    expect(warm.contexts).toHaveLength(1);
    // The graph is a read, so a hook that reads ahead has it; the panel and the delete are what a page acts through, and a warm-up has neither.
    expect(warm.contexts[0]).toEqual({
      plugin: 'acme',
      graph: expect.anything() as unknown,
      route: { page: 'gadgets', connection: undefined, params: {} },
    });
    expect(warm.contexts[0]).not.toHaveProperty('panel');
    expect(warm.contexts[0]).not.toHaveProperty('deleteResources');

    leave('Gadgets');
    wait(PREFETCH_RELEASE_MS - 1);
    expect(warm.live).toBe(1);
    wait(1);
    expect(warm.live).toBe(0);
  });

  it('warms nothing for a pointer that leaves first, nor for an entry whose page has no warm-up', () => {
    mount();

    hover('Gadgets');
    wait(INTENT_DWELL_MS - 1);
    leave('Gadgets');
    hover('Plain');
    wait(PREFETCH_RELEASE_MS);

    expect(warm.log).toEqual([]);
  });

  it('warms nothing for the page that is on screen: it holds its own reads', () => {
    mount();

    hover('Widgets');
    wait(INTENT_DWELL_MS + PREFETCH_RELEASE_MS);

    expect(warm.log).toEqual([]);
  });

  it('is told by the keyboard as well: a focus that stays warms the entry it is on, after the longer wait of a focus', () => {
    mount();

    act(() => {
      entry('Gadgets').focus();
    });
    wait(INTENT_DWELL_MS);
    expect(warm.live).toBe(0);
    wait(INTENT_DEBOUNCE_MS - INTENT_DWELL_MS - 1);
    expect(warm.live).toBe(0);
    wait(1);

    expect(warm.log).toEqual(['on gadgets']);
  });

  it('holds the page for the pointer and for the focus apart: the pointer that leaves does not let it go while the focus stays', () => {
    mount();
    hover('Gadgets');
    act(() => {
      entry('Gadgets').focus();
    });
    wait(INTENT_DEBOUNCE_MS);
    expect(warm.live).toBe(1);

    leave('Gadgets');
    wait(PREFETCH_RELEASE_MS * 2);
    expect(warm.live).toBe(1);

    act(() => {
      entry('Gadgets').blur();
    });
    wait(PREFETCH_RELEASE_MS);
    expect(warm.live).toBe(0);
  });

  it('lets the warm-up of an entry go when the sidebar is built again with the pointer on it, which sends no leave', () => {
    const { plugins } = mount();
    hover('Gadgets');
    wait(INTENT_DWELL_MS);
    expect(warm.live).toBe(1);

    act(() => {
      plugins.set([
        {
          id: 'acme',
          name: 'Acme plugin',
          phase: 'ready',
          contribution: acme({
            sidebar: { label: 'Acme navigation, again', title: 'Acme', nodes },
            pages: { widgets: linking, gadgets, plain },
          }),
        },
      ]);
    });
    expect(screen.queryByRole('tree', { name: 'Acme navigation' })).toBeNull();
    wait(PREFETCH_RELEASE_MS);

    expect(warm.live).toBe(0);
  });

  it('holds one warm-up for the pointer: the entry it moves to is warmed, and the one it left is let go after the release', () => {
    mount();
    hover('Gadgets');
    wait(INTENT_DWELL_MS);
    leave('Gadgets');
    hover('Plain');
    wait(INTENT_DWELL_MS);
    hover('Gadgets');
    wait(INTENT_DWELL_MS + PREFETCH_RELEASE_MS);

    expect(warm.live).toBe(1);
    expect(warm.log).toEqual(['on gadgets']);
  });

  it('lets the warm-up go at once when the page opens: the page holds what it read', () => {
    mount();
    hover('Gadgets');
    wait(INTENT_DWELL_MS);
    expect(warm.live).toBe(1);

    fireEvent.click(entry('Gadgets'));

    expect(warm.live).toBe(0);
    expect(screen.getByText('gizmo')).toBeInTheDocument();
  });

  it('lets the warm-ups go with the window', () => {
    const { view } = mount();
    hover('Gadgets');
    wait(INTENT_DWELL_MS);
    expect(warm.live).toBe(1);

    view.unmount();

    expect(warm.live).toBe(0);
  });

  it('warms one page at a time when the window mounts twice, as React does while it is developed', () => {
    mount([ready()], {}, { reactStrictMode: true });

    hover('Gadgets');
    wait(INTENT_DWELL_MS);
    expect(warm.live).toBe(1);

    leave('Gadgets');
    wait(PREFETCH_RELEASE_MS);
    expect(warm.live).toBe(0);
  });

  it('warms nothing in a document that is hidden: nobody is looking', () => {
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    mount();

    hover('Gadgets');
    wait(INTENT_DWELL_MS + PREFETCH_RELEASE_MS);

    expect(warm.log).toEqual([]);
  });

  it('lets a warm-up go when its plugin is not ready any more', () => {
    const { plugins } = mount();
    hover('Gadgets');
    wait(INTENT_DWELL_MS);
    expect(warm.live).toBe(1);

    act(() => {
      plugins.set([{ id: 'acme', name: 'Acme plugin', phase: 'loading' }]);
    });

    expect(warm.live).toBe(0);
  });

  it('contains a warm-up that throws: the window stays, and the page is as it was', () => {
    const throwing: ListPageV1<Widget> = {
      ...gadgets,
      usePrefetch: () => {
        throw new Error('the warm-up failed');
      },
    };
    mount([ready({ widgets: linking, gadgets: throwing, plain })]);

    hover('Gadgets');
    wait(INTENT_DWELL_MS);

    expect(screen.getByRole('heading', { name: 'Widgets' })).toBeInTheDocument();
    fireEvent.click(entry('Gadgets'));
    expect(screen.getByText('gizmo')).toBeInTheDocument();
  });
});

const linkMove = { pointerType: 'mouse', buttons: 0, clientX: 11, clientY: 10, movementX: 1 };

describe('pointer intent on a link', () => {
  it('does not warm a row link that appears beneath a stationary pointer', () => {
    mount();
    const link = screen.getByRole('link', { name: 'alpha' });
    const stationary = { ...linkMove, movementX: 0, movementY: 0 };

    fireEvent.pointerMove(document.body, stationary);
    fireEvent.pointerEnter(link, stationary);
    fireEvent.pointerMove(link, stationary);
    wait(INTENT_DWELL_MS);

    expect(warm.log).toEqual([]);
  });

  it('warms the destination in the current connection on the first move onto the link even when native deltas are zero', () => {
    mount();
    const link = screen.getByRole('link', { name: 'alpha' });
    const arrived = { ...linkMove, movementX: 0, movementY: 0 };

    fireEvent.pointerMove(document.body, { ...arrived, clientX: 10 });
    fireEvent.pointerEnter(link, arrived);
    fireEvent.pointerMove(link, arrived);
    wait(INTENT_DWELL_MS - 1);
    expect(warm.log).toEqual([]);
    wait(1);

    expect(warm.log).toEqual(['on gadgets']);
    expect(warm.contexts[0]?.route).toEqual({ page: 'gadgets', connection: undefined, params: {} });

    fireEvent.pointerLeave(link, { pointerType: 'mouse' });
    wait(PREFETCH_RELEASE_MS);
    expect(warm.live).toBe(0);
  });

  it('does not warm for a touch, which has no pointer to rest', () => {
    mount();

    fireEvent.pointerMove(screen.getByRole('link', { name: 'alpha' }), {
      ...linkMove,
      pointerType: 'touch',
      buttons: 1,
    });
    wait(INTENT_DWELL_MS + PREFETCH_RELEASE_MS);

    expect(warm.log).toEqual([]);
  });

  it.each([
    {
      event: 'pointer leave',
      cancel: (link: HTMLElement) => fireEvent.pointerLeave(link, { pointerType: 'mouse' }),
    },
    {
      event: 'pointer press',
      cancel: (link: HTMLElement) =>
        fireEvent.pointerDown(link, { pointerType: 'mouse', button: 0, buttons: 1 }),
    },
    {
      event: 'context menu',
      cancel: (link: HTMLElement) => fireEvent.contextMenu(link, { button: 2 }),
    },
  ])('does not warm when $event cancels before dwell', ({ cancel }) => {
    mount();
    const link = screen.getByRole('link', { name: 'alpha' });

    fireEvent.pointerMove(link, linkMove);
    wait(INTENT_DWELL_MS - 1);
    cancel(link);
    wait(INTENT_DWELL_MS + PREFETCH_RELEASE_MS);

    expect(warm.log).toEqual([]);
  });
});

describe('a link that goes away with the pointer or the focus on it', () => {
  it('keeps the longer focus dwell when a press cancels pointer dwell', () => {
    mount();
    const link = screen.getByRole('link', { name: 'alpha' });

    act(() => {
      link.focus();
    });
    fireEvent.pointerMove(link, linkMove);
    wait(INTENT_DWELL_MS - 1);
    fireEvent.pointerDown(link, { pointerType: 'mouse', button: 0, buttons: 1 });
    wait(INTENT_DEBOUNCE_MS - INTENT_DWELL_MS);
    expect(warm.log).toEqual([]);
    wait(1);

    expect(warm.log).toEqual(['on gadgets']);
    expect(warm.contexts[0]?.route).toEqual({ page: 'gadgets', connection: undefined, params: {} });
  });

  it('lets the warm-up go when the page the link is in is left in its tab: a link that is gone sends no leave', () => {
    const { tabs } = mount();
    fireEvent.pointerMove(screen.getByRole('link', { name: 'alpha' }), linkMove);
    wait(INTENT_DWELL_MS);
    expect(warm.live).toBe(1);

    act(() => {
      tabs().open(
        { route: { plugin: 'acme', contribution: 'plain', params: {} } },
        { how: 'here', source: 'test' },
      );
    });
    wait(PREFETCH_RELEASE_MS);

    expect(warm.live).toBe(0);
  });

  it('lets the warm-up go when the tab the link is in is hidden by another: the page stays, and its link is not under the pointer', () => {
    const { tabs } = mount();
    act(() => {
      screen.getByRole('link', { name: 'alpha' }).focus();
    });
    wait(INTENT_DEBOUNCE_MS);
    expect(warm.live).toBe(1);

    act(() => {
      tabs().open(
        { route: { plugin: 'acme', contribution: 'plain', params: {} } },
        { how: 'new', source: 'test' },
      );
    });
    wait(PREFETCH_RELEASE_MS);

    expect(warm.live).toBe(0);
  });

  it('lets the warm-up go after INTENT_LIFETIME_MS when nothing said the intent ended, whatever the control was', () => {
    mount();
    fireEvent.pointerMove(screen.getByRole('link', { name: 'alpha' }), linkMove);
    wait(INTENT_DWELL_MS);
    expect(warm.live).toBe(1);

    // The pointer rests on the link for as long as it can: no more than a lifetime, then the page is let go as an `off` lets it go.
    wait(INTENT_LIFETIME_MS + PREFETCH_RELEASE_MS);

    expect(warm.live).toBe(0);
  });
});

describe('a row of the palette that is highlighted', () => {
  /** The palette the window makes, to drive it as a person's keys do. */
  function watched(): () => palette.HostPalette {
    const create = palette.createHostPalette;
    let made: palette.HostPalette | undefined;
    vi.spyOn(palette, 'createHostPalette').mockImplementation((deps) => {
      made = create(deps);
      return made;
    });
    return () => made!;
  }

  /** The palette is open on `query`: the row Enter acts on is the first of what it found. */
  async function search(store: PaletteStore, query: string) {
    await act(async () => {
      store.open();
      store.setQuery(query);
      await vi.advanceTimersByTimeAsync(0);
    });
  }

  it('warms the page of the row Enter would open, once the highlight has stayed, and lets it go after the palette closes', async () => {
    const paletteOf = watched();
    mount();
    const store = paletteOf().store;

    await search(store, 'gadgets');
    const active = store.getSnapshot().rows[store.getSnapshot().activeIndex];
    expect(active?.route?.contribution).toBe('gadgets');
    wait(INTENT_DEBOUNCE_MS - 1);
    expect(warm.live).toBe(0);
    wait(1);
    expect(warm.log).toEqual(['on gadgets']);
    expect(warm.contexts[0]?.route.page).toBe('gadgets');

    act(() => {
      store.close();
    });
    wait(PREFETCH_RELEASE_MS - 1);
    expect(warm.live).toBe(1);
    wait(1);
    expect(warm.live).toBe(0);
  });

  it('warms nothing for a row that moved on before the highlight stayed, and the next row is warmed in its place', async () => {
    const paletteOf = watched();
    mount();
    const store = paletteOf().store;

    await search(store, 'gadgets');
    wait(INTENT_DEBOUNCE_MS - 1);
    await act(async () => {
      store.setQuery('plain');
      await vi.advanceTimersByTimeAsync(0);
    });
    wait(INTENT_DEBOUNCE_MS - 1);
    expect(warm.log).toEqual([]);

    await act(async () => {
      store.setQuery('gadgets');
      await vi.advanceTimersByTimeAsync(INTENT_DEBOUNCE_MS);
    });
    expect(warm.log).toEqual(['on gadgets']);
  });

  it('does not warm the retained row while a different query is waiting for a provider', async () => {
    const paletteOf = watched();
    mount();
    const store = paletteOf().store;
    store.registerProvider({
      id: 'host:slow',
      plugin: 'host',
      local: true,
      section: { id: 'delayed', title: 'Delayed' },
      supports: (_scope, query) => query === 'plain',
      search: async () => Promise.withResolvers<never>().promise,
    });
    await search(store, 'gadgets');
    wait(INTENT_DEBOUNCE_MS - 1);
    act(() => {
      store.setQuery('plain');
    });
    expect(store.getSnapshot().rows[store.getSnapshot().activeIndex]?.route?.contribution).toBe(
      'gadgets',
    );
    wait(INTENT_DEBOUNCE_MS);
    expect(warm.log).toEqual([]);
    act(() => {
      store.close();
    });
  });

  it("warms nothing for the row the palette starts on, which is nobody's choice, until the person moves to a row", async () => {
    const paletteOf = watched();
    const { tabs } = mount();
    const { store, opening } = paletteOf();
    // The person went to Gadgets and came back: Recent offers it first.
    act(() => {
      tabs().open(
        { route: { plugin: 'acme', contribution: 'gadgets', params: {} } },
        { how: 'here', source: 'test' },
      );
    });
    act(() => {
      tabs().open(
        { route: { plugin: 'acme', contribution: 'widgets', params: {} } },
        { how: 'here', source: 'test' },
      );
    });

    await act(async () => {
      store.open(opening());
      await vi.advanceTimersByTimeAsync(0);
    });
    const row = store.getSnapshot().rows[store.getSnapshot().activeIndex];
    expect(row?.route?.contribution).toBe('gadgets');
    wait(INTENT_DEBOUNCE_MS + PREFETCH_RELEASE_MS);
    expect(warm.log).toEqual([]);

    await act(async () => {
      store.focus(row?.id ?? '');
      await vi.advanceTimersByTimeAsync(INTENT_DEBOUNCE_MS);
    });
    expect(warm.log).toEqual(['on gadgets']);
  });

  it('warms nothing for a palette that is closed', () => {
    watched();
    mount();

    wait(INTENT_DEBOUNCE_MS + PREFETCH_RELEASE_MS);

    expect(warm.log).toEqual([]);
  });
});

describe('a connection', () => {
  const state = (id: string, readiness: string): StateRecord => ({
    connection: { id, name: id },
    readiness,
  });
  const apiOf = (record: StateRecord): ConnectionsApi => ({
    ...unusedVerbs,
    states: async () => Promise.resolve({ acme: [record] }),
    start: async () => Promise.resolve({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  });
  const north: HostRoute = { plugin: 'acme', page: 'widgets', connection: 'north', params: {} };

  async function open(record: StateRecord) {
    const mounted = mount([ready()], { link: north, connections: apiOf(record) });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    return mounted;
  }

  it('that is connected is where the page is warmed, in its own connection', async () => {
    await open(state('north', 'CONNECTED'));

    hover('Gadgets');
    wait(INTENT_DWELL_MS);

    expect(warm.log).toEqual(['on gadgets']);
    expect(warm.contexts[0]?.route).toEqual({ page: 'gadgets', connection: 'north', params: {} });
  });

  it('that is not connected is not warmed: a warm-up never connects', async () => {
    await open(state('north', 'DISCONNECTED'));

    hover('Gadgets');
    wait(INTENT_DWELL_MS + PREFETCH_RELEASE_MS);

    expect(warm.log).toEqual([]);
  });
});
