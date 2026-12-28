import type { DataTableLayout } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { CustomPageContextV1, CustomPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { ColumnLayoutsContext, createColumnLayouts, SAVE_DELAY_MS } from '../../page/columnLayout';
import { fakeBackend, type FakeBackend } from '../../page/columnLayout/testing';
import { openSession, SESSION_VERSION, type LoadedSession } from '../../shell/session';
import { acme } from '../testing';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// A plugin's custom page through the host with the person's column choices (TC6b): the page draws its own table, and the choices for it are kept where a list page's are: in its owner's view of the window's layout store
// (`page/columnLayout`), which the page is given as `context.columns`. The plugin is invented (Acme, and Bolt for another owner); what is under test is what the HOST gives the page of its store, and what the page can and cannot do with it.

const TYPE = 'type:acme/res:/widgets';
const OTHER = 'type:acme/res:/gadgets';

const WIDGETS = {
  columns: [{ id: 'name' }, { id: 'count', hidden: true }, { id: 'note', width: 90 }],
};
const GADGETS = { columns: [{ id: 'name' }] };
const DOCUMENT = { version: 1, lists: { [`acme/${TYPE}`]: WIDGETS, [`acme/${OTHER}`]: GADGETS } };

const FIRST: DataTableLayout = { order: ['count', 'name', 'note'] };
const CHOSEN: DataTableLayout = {
  order: ['note', 'name', 'count'],
  hidden: ['count'],
  widths: { note: 140 },
};

/** What each draw of a page was told, in order. */
const drawn: Array<{
  readonly plugin: string;
  readonly params: Readonly<Record<string, string>>;
  readonly columns: CustomPageContextV1['columns'];
}> = [];

const NEVER = (): (() => void) => () => undefined;
const NOT = (): boolean => false;
const NO_CHOICE = { layout: undefined, writable: false } as const;

/** The page, as a plugin writes one: it follows its own list's choices in its owner's store, with the store's own subscription, and says what it reads. */
function Board({ context }: { readonly context: CustomPageContextV1 }) {
  const { columns } = context;
  drawn.push({ plugin: context.plugin, params: context.route.params, columns });
  const waiting = useSyncExternalStore(columns?.subscribe ?? NEVER, columns?.waiting ?? NOT);
  const choice = useSyncExternalStore(
    columns?.subscribe ?? NEVER,
    () => columns?.snapshot(TYPE) ?? NO_CHOICE,
  );
  return (
    <section aria-label="Board">
      <output aria-label="Choices">
        {JSON.stringify({
          has: columns !== undefined,
          waiting,
          writable: choice.writable,
          layout: choice.layout,
        })}
      </output>
      <button
        type="button"
        onClick={() => {
          columns?.writer(TYPE)(FIRST);
        }}
      >
        Choose first
      </button>
      <button
        type="button"
        onClick={() => {
          columns?.writer(TYPE)(CHOSEN);
        }}
      >
        Choose
      </button>
      <button
        type="button"
        onClick={() => {
          context.setParams({ step: String(drawn.length) });
        }}
      >
        Move
      </button>
    </section>
  );
}

const board: CustomPageV1 = {
  kind: 'custom',
  scope: 'plugin',
  title: 'Board',
  icon: 'box',
  Body: Board,
};

const entry = (id: string, phase: 'ready' | 'loading'): PluginEntry =>
  phase === 'ready'
    ? {
        id,
        name: `${id} plugin`,
        phase,
        contribution: acme({
          sidebar: {
            label: 'Navigation',
            title: 'Plugin',
            nodes: [{ id: 'board', label: 'Board', icon: 'box' }],
          },
          pages: { board },
          home: 'board',
        }),
      }
    : { id, name: `${id} plugin`, phase };

function sessionOf(plugin: string): LoadedSession | undefined {
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active: 't1',
      tabs: [
        {
          id: 't1',
          route: { plugin, contribution: 'board', params: {} },
          key: `${plugin}:board:`,
          pinned: false,
          preview: false,
        },
      ],
    },
    rail: null,
    panel: { version: 1 },
  });
  return openSession(
    { read: async () => text, write: async () => undefined, keep: async () => undefined },
    text,
  );
}

/**
 * The window as the screen builds it: the window's one store of choices, over a stand-in for the host's document and started with the window, and the plugin store. The tab is at the board of `open`; every plugin's interface
 * is loading when the host is mounted, as it is in a window.
 */
function mount(open: string, document: unknown) {
  const ids = ['acme', 'bolt'];
  const backend: FakeBackend = fakeBackend(document);
  const layouts = createColumnLayouts({
    backend,
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  layouts.activate();
  let entries = ids.map((id) => entry(id, 'loading'));
  const listeners = new Set<() => void>();
  const plugins = {
    getSnapshot: () => entries,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    session: sessionOf(open),
  };
  render(
    <ColumnLayoutsContext.Provider value={layouts}>
      <PluginHost {...props} />
    </ColumnLayoutsContext.Provider>,
  );
  act(() => {
    entries = ids.map((id) => entry(id, 'ready'));
    for (const listener of [...listeners]) {
      listener();
    }
  });
  return { backend };
}

const choices = () =>
  JSON.parse(screen.getByLabelText('Choices').textContent) as {
    has: boolean;
    waiting: boolean;
    writable: boolean;
    layout: DataTableLayout | undefined;
  };

beforeEach(() => {
  drawn.length = 0;
  vi.useFakeTimers();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("a plugin's custom page through the host: the choices of its owner's store", () => {
  it("gives the page its owner's store: it waits for the first read, then reads the layout filed under its scope", () => {
    const { backend } = mount('acme', DOCUMENT);
    expect(choices()).toEqual({ has: true, waiting: true, writable: false });
    act(() => {
      backend.answer();
    });
    expect(choices()).toEqual({
      has: true,
      waiting: false,
      writable: true,
      layout: { order: ['name', 'count', 'note'], hidden: ['count'], widths: { note: 90 } },
    });
  });

  it("files what the page chose under its scope as a list page's choice is filed: shown at once, written once for the burst, every other list as it was", async () => {
    const { backend } = mount('acme', DOCUMENT);
    act(() => {
      backend.answer();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Choose first' }));
    fireEvent.click(screen.getByRole('button', { name: 'Choose' }));
    expect(choices().layout).toEqual(CHOSEN);
    expect(backend.swaps).toHaveLength(0);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    expect(backend.swaps).toHaveLength(1);
    expect(backend.swaps[0]?.value).toEqual({
      version: 1,
      lists: {
        [`acme/${TYPE}`]: {
          columns: [{ id: 'note', width: 140 }, { id: 'name' }, { id: 'count', hidden: true }],
        },
        [`acme/${OTHER}`]: GADGETS,
      },
    });
  });

  it("draws the page again for a change of its own list alone: not for another list's, and not for the echo of the same content", () => {
    const { backend } = mount('acme', DOCUMENT);
    act(() => {
      backend.answer();
    });
    const settled = drawn.length;
    act(() => {
      backend.remote({
        ...DOCUMENT,
        lists: {
          ...DOCUMENT.lists,
          [`acme/${OTHER}`]: { columns: [{ id: 'name' }, { id: 'age' }] },
        },
      });
    });
    act(() => {
      backend.remote(JSON.parse(JSON.stringify(DOCUMENT)));
    });
    expect(drawn).toHaveLength(settled);
    act(() => {
      backend.remote({
        ...DOCUMENT,
        lists: {
          ...DOCUMENT.lists,
          [`acme/${TYPE}`]: { columns: [{ id: 'note' }, { id: 'name' }] },
        },
      });
    });
    expect(drawn).toHaveLength(settled + 1);
    expect(choices().layout).toEqual({ order: ['note', 'name'] });
  });

  it('is one object for as long as the page is drawn, so a page that follows it is not subscribed again when its parameters change', () => {
    const { backend } = mount('acme', DOCUMENT);
    act(() => {
      backend.answer();
    });
    const first = drawn[0]?.columns;
    expect(first).toBeDefined();
    const before = drawn.length;
    fireEvent.click(screen.getByRole('button', { name: 'Move' }));
    expect(drawn.length).toBeGreaterThan(before);
    expect(drawn.at(-1)?.params).toEqual({ step: String(before) });
    expect(drawn.every(({ columns }) => columns === first)).toBe(true);
  });

  it("gives the page no way to start, stop or write out the store: those are the window's", () => {
    mount('acme', DOCUMENT);
    const columns = drawn[0]?.columns;
    expect(columns).toBeDefined();
    expect(Object.keys(columns ?? {}).sort()).toEqual([
      'snapshot',
      'subscribe',
      'unreadable',
      'waiting',
      'writer',
    ]);
    for (const member of ['activate', 'flush', 'dispose']) {
      expect(member in (columns ?? {})).toBe(false);
    }
  });

  it("gives a page the view of its own plugin and no other's: it reads none of Acme's choices, and what it writes is filed under its own name beside them", async () => {
    const { backend } = mount('bolt', DOCUMENT);
    act(() => {
      backend.answer();
    });
    expect(drawn.every(({ plugin }) => plugin === 'bolt')).toBe(true);
    expect(choices()).toEqual({ has: true, waiting: false, writable: true });
    fireEvent.click(screen.getByRole('button', { name: 'Choose' }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    expect(backend.swaps).toHaveLength(1);
    expect(backend.swaps[0]?.value).toEqual({
      version: 1,
      lists: {
        ...DOCUMENT.lists,
        [`bolt/${TYPE}`]: {
          columns: [{ id: 'note', width: 140 }, { id: 'name' }, { id: 'count', hidden: true }],
        },
      },
    });
  });

  it('gives the page no store in a window that keeps no choices: it draws the columns it declares', () => {
    const entries = [entry('acme', 'ready')];
    const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
    render(
      <PluginHost
        plugins={plugins}
        inventory="ready"
        link={NO_ROUTE}
        onRetry={vi.fn()}
        onRetryInventory={vi.fn()}
        session={sessionOf('acme')}
      />,
    );
    expect(choices()).toEqual({ has: false, waiting: false, writable: false });
  });
});
