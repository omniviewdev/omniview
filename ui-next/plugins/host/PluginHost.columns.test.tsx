import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ContextV1, ListPageV1, ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import {
  ColumnLayoutsContext,
  createColumnLayouts,
  FIRST_READ_MS,
  type ColumnLayouts,
} from '../../page/columnLayout';
import { fakeBackend, type FakeBackend } from '../../page/columnLayout/testing';
import { openSession, SESSION_VERSION, type LoadedSession } from '../../shell/session';
import { acme } from '../testing';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';
// Parts the window reads for later, which no test here waits for. Read first, so that the file does not end in the middle of one.
import './pages/Held';
import './schemaPages/list';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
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

// A plugin's lists through the host with the person's column choices: the window's one store of them is started with the window, a list is filed under its owner and the type it lists (else its page), it waits a moment for the
// first read and then draws as it can. The plugin is invented (Acme); what is under test is what the HOST does with its definition and its owner's view of the store.

type Row = { readonly key: string; readonly name: string; readonly count: number };
const ROWS: readonly Row[] = [
  { key: 'a', name: 'alpha', count: 10 },
  { key: 'b', name: 'beta', count: 9 },
];

const TYPE = 'type:acme/res:/widgets';

const WIDGETS_SCOPE = { columns: [{ id: 'name' }, { id: 'count', hidden: true }, { id: 'note' }] };
const GADGETS_SCOPE = { columns: [{ id: 'name' }, { id: 'note', hidden: true }, { id: 'count' }] };
const DOCUMENT = {
  version: 1,
  lists: {
    [`acme/${TYPE}`]: WIDGETS_SCOPE,
    'acme/page:gadgets': GADGETS_SCOPE,
    'other/page:gadgets': { columns: [{ id: 'count' }] },
  },
};

/** What the pages' data hooks saw of the owner's store the first time each was called: whether the store was already waiting for its first read. */
const seen: Array<{ readonly page: string; readonly waiting: boolean }> = [];
let layouts: ColumnLayouts | undefined;

function listPage(title: string, resourceType?: string): ListPageV1<Row> {
  return {
    kind: 'list',
    ...(resourceType === undefined ? {} : { resourceType }),
    definition: {
      title,
      nouns: { one: title, other: title },
      columns: [
        {
          id: 'name',
          header: 'Name',
          fit: 'flex',
          width: 160,
          text: (row) => row.name,
          cell: (row) => row.name,
        },
        { id: 'count', header: 'Count', fit: 'fixed', width: 80, cell: (row) => String(row.count) },
        { id: 'note', header: 'Note', fit: 'fixed', width: 80, cell: () => 'note' },
      ],
      lines: 1,
      getRowKey: (row) => row.key,
      searchText: (row) => row.name,
    },
    usePage: (context: ContextV1): ListPageViewV1<Row> => {
      seen.push({ page: context.route.page, waiting: layouts?.of('acme').waiting() ?? false });
      return {
        frame: {
          tab: { title, icon: 'box' },
          path: ['Acme', title],
          scope: [{ label: 'Scope', icon: 'server', text: 'none' }],
        },
        source: {
          state: { kind: 'ready' },
          rows: ROWS,
          complete: true,
          refreshing: false,
          refresh: async () => undefined,
        },
      };
    },
  };
}

const entry = (phase: 'ready' | 'loading'): PluginEntry =>
  phase === 'ready'
    ? {
        id: 'acme',
        name: 'Acme plugin',
        phase,
        contribution: acme({
          pages: { widgets: listPage('Widgets', TYPE), gadgets: listPage('Gadgets') },
        }),
      }
    : { id: 'acme', name: 'Acme plugin', phase };

function sessionOf(page: string): LoadedSession | undefined {
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active: 't1',
      tabs: [
        {
          id: 't1',
          route: { plugin: 'acme', contribution: page, params: {} },
          key: `acme:${page}:`,
          pinned: false,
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

/** The window as the screen builds it: the window's one store, over a stand-in for the host's document, started with the window, and the plugin store. The plugin's interface is loading when the host is mounted, as it is in a window. */
function mount(initial: readonly PluginEntry[], page: string) {
  const backend: FakeBackend = fakeBackend(DOCUMENT);
  layouts = createColumnLayouts({
    backend,
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  // As the window does it: the store starts with the window, before any page of any plugin.
  layouts.activate();
  let entries = initial;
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
    session: sessionOf(page),
  };
  const screenOf = render(
    <ColumnLayoutsContext.Provider value={layouts}>
      <PluginHost {...props} />
    </ColumnLayoutsContext.Provider>,
  );
  return {
    ...screenOf,
    backend,
    /** The plugin's interface comes up (or goes): the plugin store tells everyone that listens, in the order they listen. */
    set: (next: readonly PluginEntry[]) => {
      act(() => {
        entries = next;
        for (const listener of [...listeners]) {
          listener();
        }
      });
    },
  };
}

// Without the column of the rows' menu buttons, which every list has.
const headers = () =>
  screen
    .getAllByRole('columnheader')
    .filter((cell) => cell.getAttribute('data-ov-kind') !== 'menu')
    .map((cell) => cell.textContent);

beforeEach(() => {
  seen.length = 0;
  layouts = undefined;
  vi.useFakeTimers();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("a plugin's list through the host: the columns its owner's store holds", () => {
  it('draws the columns the store holds for the type the list lists, and for another list the ones it holds for its page', () => {
    const first = mount([entry('loading')], 'widgets');
    first.set([entry('ready')]);
    act(() => {
      first.backend.answer();
    });
    expect(headers()).toEqual(['Name', 'Note']);
    layouts?.dispose();
    cleanup();

    const other = mount([entry('loading')], 'gadgets');
    other.set([entry('ready')]);
    act(() => {
      other.backend.answer();
    });
    expect(headers()).toEqual(['Name', 'Count']);
  });

  it("has the store reading with the window, before any plugin's interface is up: the data hook of the first page finds it already waiting for the first read", () => {
    const view = mount([entry('loading')], 'widgets');
    expect(view.backend.followers()).toBe(1);
    expect(seen).toEqual([]);
    view.set([entry('ready')]);
    expect(seen[0]).toEqual({ page: 'widgets', waiting: true });
  });

  it("is one store whatever the plugins do: a plugin's interface loaded again starts nothing", () => {
    const view = mount([entry('loading')], 'widgets');
    view.set([entry('ready')]);
    view.set([entry('loading')]);
    view.set([entry('ready')]);
    expect(view.backend.followers()).toBe(1);
  });

  it("reads the lists of the plugin's own name and no other's: another plugin's choice for the same page does not reach it", () => {
    const view = mount([entry('loading')], 'gadgets');
    view.set([entry('ready')]);
    act(() => {
      view.backend.answer();
    });
    expect(headers()).toEqual(['Name', 'Count']);
  });

  it('holds the list while the first read is out, in the loading state of the host, and draws it with the choices when the read answers', () => {
    const view = mount([entry('loading')], 'widgets');
    view.set([entry('ready')]);
    expect(screen.getByRole('status', { name: 'Loading Widgets' })).toBeInTheDocument();
    expect(screen.queryAllByRole('columnheader')).toEqual([]);
    act(() => {
      view.backend.answer();
    });
    expect(screen.queryByRole('status', { name: 'Loading Widgets' })).toBeNull();
    expect(headers()).toEqual(['Name', 'Note']);
  });

  it('draws the list with the columns it declares when the host has not answered in FIRST_READ_MS, and applies the answer when it comes', () => {
    const view = mount([entry('loading')], 'widgets');
    view.set([entry('ready')]);
    act(() => {
      vi.advanceTimersByTime(FIRST_READ_MS - 1);
    });
    expect(screen.queryAllByRole('columnheader')).toEqual([]);
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(headers()).toEqual(['Name', 'Count', 'Note']);
    act(() => {
      view.backend.answer();
    });
    expect(headers()).toEqual(['Name', 'Note']);
  });

  it('draws the columns the list declares, with no choice to make, in a window that has no store of choices', () => {
    const entries = [entry('ready')];
    const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
    render(
      <PluginHost
        plugins={plugins}
        inventory="ready"
        link={NO_ROUTE}
        onRetry={vi.fn()}
        onRetryInventory={vi.fn()}
        session={sessionOf('widgets')}
      />,
    );
    expect(headers()).toEqual(['Name', 'Count', 'Note']);
  });
});
