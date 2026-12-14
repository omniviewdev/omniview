import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ContextV1, ListPageV1, ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { ColumnLayoutsContext, createColumnLayouts, FIRST_READ_MS, HOST_OWNER, type ColumnLayouts } from '../../page/columnLayout';
import { fakeBackend, type FakeBackend } from '../../page/columnLayout/testing';
import { openSession, SESSION_VERSION, type LoadedSession } from '../../shell/session';
import { acme } from '../testing';
import { activateColumnLayouts } from './columnLayouts';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import { NO_ROUTE } from './route';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 1117 : 0;
} });

// A plugin's lists through the host with the person's column choices: the owner's store of them is started when the plugin comes up, a list is filed under the type it lists (else its page), it waits a moment for the first
// read and then draws as it can. The plugin is invented (Acme); what is under test is what the HOST does with its definition and its owner's store.

type Row = { readonly key: string; readonly name: string; readonly count: number };
const ROWS: readonly Row[] = [{ key: 'a', name: 'alpha', count: 10 }, { key: 'b', name: 'beta', count: 9 }];

const TYPE = 'type:acme/res:/widgets';

const WIDGETS_SCOPE = { columns: [{ id: 'name' }, { id: 'count', hidden: true }, { id: 'note' }] };
const GADGETS_SCOPE = { columns: [{ id: 'name' }, { id: 'note', hidden: true }, { id: 'count' }] };
const DOCUMENT = { version: 1, lists: { [TYPE]: WIDGETS_SCOPE, 'page:gadgets': GADGETS_SCOPE } };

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
        { id: 'name', header: 'Name', fit: 'flex', width: 160, text: (row) => row.name, cell: (row) => row.name },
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
        frame: { tab: { title, icon: 'box' }, path: ['Acme', title], scope: [{ label: 'Scope', icon: 'server', text: 'none' }] },
        source: { state: { kind: 'ready' }, rows: ROWS, complete: true, refreshing: false, refresh: async () => undefined },
      };
    },
  };
}

const entry = (phase: 'ready' | 'loading'): PluginEntry => phase === 'ready'
  ? { id: 'acme', name: 'Acme plugin', phase, contribution: acme({ pages: { widgets: listPage('Widgets', TYPE), gadgets: listPage('Gadgets') } }) }
  : { id: 'acme', name: 'Acme plugin', phase };

function sessionOf(page: string): LoadedSession | undefined {
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: { version: 1, active: 't1', tabs: [{ id: 't1', route: { plugin: 'acme', contribution: page, params: {} }, key: `acme:${page}:`, pinned: false, preview: false }] },
    rail: null,
    panel: { version: 1 },
  });
  return openSession({ read: async () => text, write: async () => undefined, keep: async () => undefined }, text);
}

/** The window as the screen builds it: the owner's stores, over a stand-in for the host's data, and the plugin store that tells them when a plugin is up. The plugin's interface is loading when the host is mounted, as it is in a window. */
function mount(initial: readonly PluginEntry[], page: string) {
  const backend: FakeBackend = fakeBackend(DOCUMENT);
  // The host's own tables keep their choices elsewhere (`windowColumnLayout.ts`): the window starts that store with itself, and it is not the plugin's.
  const own = fakeBackend();
  layouts = createColumnLayouts({ backend: (owner) => (owner === HOST_OWNER ? own : backend), lifecycle: { onHide: () => () => undefined }, report: vi.fn() });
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
  const props: PluginHostProps = { plugins, inventory: 'ready', link: NO_ROUTE, onRetry: vi.fn(), onRetryInventory: vi.fn(), session: sessionOf(page) };
  const screenOf = render(
    <ColumnLayoutsContext.Provider value={layouts}>
      <PluginHost {...props} />
    </ColumnLayoutsContext.Provider>,
  );
  // As the window does it: the host is mounted and listens first, and the activation after it.
  const stop = activateColumnLayouts(plugins, layouts);
  return {
    ...screenOf,
    backend,
    stop,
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

const headers = () => screen.getAllByRole('columnheader').map((cell) => cell.textContent);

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

describe('a plugin\'s list through the host: the columns its owner\'s store holds', () => {
  it('draws the columns the store holds for the type the list lists, and for another list the ones it holds for its page', () => {
    const first = mount([entry('loading')], 'widgets');
    first.set([entry('ready')]);
    act(() => {
      first.backend.answer();
    });
    expect(headers()).toEqual(['Name', 'Note']);
    first.stop();
    cleanup();

    const other = mount([entry('loading')], 'gadgets');
    other.set([entry('ready')]);
    act(() => {
      other.backend.answer();
    });
    expect(headers()).toEqual(['Name', 'Count']);
  });

  it('starts the owner\'s store when the plugin\'s interface comes up, before the first page of it is drawn: its data hook finds the store already waiting for the first read', () => {
    const view = mount([entry('loading')], 'widgets');
    expect(view.backend.followers()).toBe(0);
    expect(seen).toEqual([]);
    view.set([entry('ready')]);
    expect(view.backend.followers()).toBe(1);
    expect(seen[0]).toEqual({ page: 'widgets', waiting: true });
  });

  it('starts the store of a plugin once, however often the plugin\'s interface is loaded again', () => {
    const view = mount([entry('loading')], 'widgets');
    view.set([entry('ready')]);
    expect(view.backend.followers()).toBe(1);
    view.set([entry('loading')]);
    view.set([entry('ready')]);
    expect(view.backend.followers()).toBe(1);
  });

  it('does not start the store of a plugin that has no interface up: it has no list to draw', () => {
    const view = mount([entry('loading')], 'widgets');
    view.set([{ id: 'acme', name: 'Acme plugin', phase: 'loading' }]);
    expect(view.backend.followers()).toBe(0);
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
    render(<PluginHost plugins={plugins} inventory="ready" link={NO_ROUTE} onRetry={vi.fn()} onRetryInventory={vi.fn()} session={sessionOf('widgets')} />);
    expect(headers()).toEqual(['Name', 'Count', 'Note']);
  });
});
