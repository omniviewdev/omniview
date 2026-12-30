import { act, cleanup, render, screen } from '@testing-library/react';
import { useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { VisualSourceProvider } from '@omniviewdev/kit';
import { PAGE_HOLD_MS, createPanelStore, useReportSettled, type TabsStore } from '../../shell';
import { fakeVisuals } from '../../shell/testingVisuals';
import type { LoadedSession } from '../../shell/session';
import type {
  ContextV1,
  CustomPageV1,
  DetailPageV1,
  DetailSource,
  DetailView,
  FilterListPageV1,
  ListFilterSource,
  ListPageV1,
  ListPageViewV1,
  ListSource,
  OverviewPageV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { acme, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
import { HOME_PAGE_ID, registerHostPage } from '../../shell/hostPages';
import { HOST_PLUGIN } from '../../shell/hostPages';
import { pluginSource } from './home/homeTesting';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';
import { GRAPH_PAGE } from '../../graph/route';
import type { Route } from '../../shell/core/tabs';

// A tab that moves to another page keeps the page it had until the new one has drawn something (`PAGE_HOLD_MS`, `useReportSettled`). The host says for each kind of page when that is: rows, the empty set or a failure of a list; the object, or what
// became of it, for a detail and an overview page; the first commit for a page the plugin draws whole, for a page of the host's own, for a state of a plugin that is not there and for the fallback of a page that threw. A page that is only waiting does
// not say it, so the page before stays while it waits; the page that has drawn is shown in the commit that moves the tab, with no timer.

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

/** A value the test changes while a page reads it: the page is drawn again when it is. */
function controlled<T>(initial: T) {
  let value = initial;
  const listeners = new Set<() => void>();
  return {
    use: () =>
      useSyncExternalStore(
        (listener) => {
          listeners.add(listener);
          return () => {
            listeners.delete(listener);
          };
        },
        () => value,
      ),
    set: (next: T) => {
      value = next;
      act(() => {
        for (const listener of [...listeners]) {
          listener();
        }
      });
    },
  };
}

type ListPhase = 'loading' | 'partial' | 'rows' | 'empty' | 'failed';
type FilterPhase = 'loading' | 'rows' | 'denied' | 'failed';
type DetailPhase = 'loading' | 'ready without a view' | 'ready' | 'not found' | 'denied' | 'failed';

const phases = {
  list: controlled<ListPhase>('loading'),
  filter: controlled<FilterPhase>('loading'),
  detail: controlled<DetailPhase>('loading'),
  overview: controlled<DetailPhase>('loading'),
};
const refresh = async (): Promise<void> => undefined;
const frame = (title: string, icon: 'box' | 'rocket' = 'box'): ListPageViewV1<Widget>['frame'] => ({
  tab: { title, icon },
  path: ['Acme', title],
  scope: [{ label: 'Scope', icon: 'server', text: 'none' }],
});

function listSource(phase: ListPhase): ListSource<Widget> {
  switch (phase) {
    case 'loading':
      return { state: { kind: 'loading' }, rows: [], complete: false, refreshing: false, refresh };
    case 'partial':
      // The source says it is ready and has read none: the page draws its loading body, not an empty set.
      return { state: { kind: 'ready' }, rows: [], complete: false, refreshing: false, refresh };
    case 'rows':
      return {
        state: { kind: 'ready' },
        rows: WIDGETS,
        complete: true,
        refreshing: false,
        refresh,
      };
    case 'empty':
      return { state: { kind: 'ready' }, rows: [], complete: true, refreshing: false, refresh };
    case 'failed':
      return {
        state: { kind: 'failed', message: 'The read timed out.' },
        rows: [],
        complete: false,
        refreshing: false,
        refresh,
      };
  }
}

const slow: ListPageV1<Widget> = {
  ...widgetPage('Slow', (_context: ContextV1) => ({
    frame: frame('Slow', 'rocket'),
    source: listSource(phases.list.use()),
  })),
  resourceType: 'type:acme/slow',
};

function filterSource(phase: FilterPhase): ListFilterSource<Widget> {
  const evidence = (
    access: ListFilterSource<Widget>['filtering']['access'],
    received: ListFilterSource<Widget>['filtering']['received'],
  ): ListFilterSource<Widget>['filtering'] => ({
    contextKey: 'scope/target',
    access,
    received,
    enumeration: received === 'none' ? 'unknown' : 'exhausted',
  });
  switch (phase) {
    case 'loading':
      return { ...listSource('loading'), filtering: evidence('readable', 'none') };
    case 'rows':
      return { ...listSource('rows'), filtering: evidence('readable', 'snapshot') };
    case 'denied':
      return { ...listSource('loading'), filtering: evidence('denied', 'none') };
    case 'failed':
      return { ...listSource('failed'), filtering: evidence('readable', 'none') };
  }
}

const base = widgetPage('Filtered', () => ({
  frame: frame('Filtered'),
  source: listSource('rows'),
}));
const filtered: FilterListPageV1<Widget> = {
  kind: 'filter-list',
  definition: {
    title: base.definition.title,
    nouns: base.definition.nouns,
    lines: base.definition.lines,
    getRowKey: base.definition.getRowKey,
    searchText: base.definition.searchText,
    columns: base.definition.columns,
    filters: {
      fields: [
        {
          id: 'node',
          label: 'Node',
          kind: 'string',
          suggest: 'observed',
          read: (row) => `${row.key}-node`,
        },
      ],
    },
  },
  usePage: () => ({ frame: frame('Filtered'), source: filterSource(phases.filter.use()) }),
};

const view: DetailView = { tabs: { overview: { kind: 'overview', sections: [] } } };

function detailSource(phase: DetailPhase): DetailSource {
  const base = { refreshing: false, refresh };
  switch (phase) {
    case 'loading':
      return { ...base, state: { kind: 'loading' }, view: undefined };
    case 'ready without a view':
      return { ...base, state: { kind: 'ready' }, view: undefined };
    case 'ready':
      return { ...base, state: { kind: 'ready' }, view };
    case 'not found':
      return { ...base, state: { kind: 'not-found' }, view: undefined };
    case 'denied':
      return { ...base, state: { kind: 'denied' }, view: undefined };
    case 'failed':
      return {
        ...base,
        state: { kind: 'failed', message: 'The read timed out.' },
        view: undefined,
      };
  }
}

const thing: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/widgets',
  definition: {
    kind: 'Widget',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    list: { page: 'widgets', label: 'Widgets' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: () => ({ source: detailSource(phases.detail.use()) }),
};

const scope: OverviewPageV1 = {
  kind: 'overview',
  definition: {
    title: 'Overview',
    tile: { icon: 'server' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: () => ({
    scope: [{ label: 'Scope', icon: 'server', text: 'all' }],
    source: detailSource(phases.overview.use()),
  }),
};

/** A page the plugin draws whole: what it says it is doing is its own, and the host never waits for it. */
const custom: CustomPageV1 = {
  kind: 'custom',
  scope: 'plugin',
  title: 'Custom',
  icon: 'server',
  Body: () => <p>Still reading…</p>,
};

const throwing: ListPageV1<Widget> = widgetPage('Throwing', () => {
  throw new Error('the page failed');
});

const acmeEntry: PluginEntry = {
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme({
    pages: { ...acme().pages, slow, filtered, thing, scope, custom, throwing },
  }),
};
const late: PluginEntry = { id: 'late', name: 'Late plugin', phase: 'loading' };
const gone: PluginEntry = {
  id: 'gone',
  name: 'Gone plugin',
  phase: 'failed',
  failure: {
    kind: 'missing',
    message: "The plugin's interface could not be read.",
    detail: 'SECRET',
  },
};

let store: TabsStore | undefined;
let visuals = fakeVisuals();

function mount() {
  const started = startedOn([acmeEntry]);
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
  render(
    <VisualSourceProvider source={visuals.source}>
      <PluginHost
        plugins={pluginSource([acmeEntry, late, gone])}
        inventory="ready"
        link={NO_ROUTE}
        session={session}
        panel={createPanelStore()}
        onRetry={vi.fn()}
        onRetryInventory={vi.fn()}
      />
    </VisualSourceProvider>,
  );
}

/** The tab on screen moves to a page, in place. */
function go(
  contribution: string,
  plugin = 'acme',
  params: Readonly<Record<string, string>> = {},
): void {
  act(() => {
    store?.open({ route: { plugin, contribution, params } }, { source: 'test' });
  });
}

/** A tab at a page of Acme that goes Forward to a page of another plugin: in one place, as only a saved tab does. */
function stepTo(
  contribution: string,
  plugin: string,
  params: Route['params'] = {},
  before: Route = { plugin: 'acme', contribution: 'widgets', params: {} },
): void {
  const route = { plugin, contribution, params };
  act(() => {
    const first = store?.getSnapshot().active;
    store?.adopt({ id: 'steps', route: before, history: { entries: [before, route], index: 0 } });
    store?.close(first ?? undefined);
  });
  act(() => {
    store?.forward();
  });
}

const layer = (role: 'held' | 'staged' | 'shown'): Element | null =>
  document.querySelector(`[data-page-slot] [data-page-layer="${role}"]`);
/** The tab still shows the page it left, because the page it moved to has nothing to draw yet. */
const holding = (): boolean => layer('held') !== null && layer('staged') !== null;
/** The page the tab moved to is the one on screen, and no other is drawn beside it. */
const shown = (): boolean =>
  layer('held') === null && layer('staged') === null && layer('shown') !== null;

beforeEach(() => {
  visuals = fakeVisuals();
  phases.list.set('loading');
  phases.filter.set('loading');
  phases.detail.set('loading');
  phases.overview.set('loading');
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  store = undefined;
});

describe('a list page', () => {
  it.each<readonly [string, ListPhase]>([
    ['rows', 'rows'],
    ['the whole set, when it has no row', 'empty'],
    ['a failure', 'failed'],
  ])('is shown in the commit that moves the tab once it has drawn %s', (_what, phase) => {
    phases.list.set(phase);
    mount();

    go('slow');

    expect(shown()).toBe(true);
    expect(screen.getByRole('heading', { name: 'Slow' })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Widgets' })).toBeNull();
  });

  it.each<readonly [string, ListPhase]>([
    ['it is loading', 'loading'],
    ['it is read in part and has no row yet', 'partial'],
  ])(
    'holds the page before while %s, and shows the new page when its rows come, with no timer',
    (_state, phase) => {
      phases.list.set(phase);
      mount();

      go('slow');
      expect(holding()).toBe(true);
      expect(screen.getByRole('heading', { name: 'Widgets' })).toBeInTheDocument();

      phases.list.set('rows');

      expect(shown()).toBe(true);
      expect(screen.getByRole('heading', { name: 'Slow' })).toBeInTheDocument();
      expect(screen.queryByRole('heading', { name: 'Widgets' })).toBeNull();
    },
  );

  it('holds the page before for no longer than the hold when it never draws anything', () => {
    vi.useFakeTimers();
    mount();

    go('slow');
    act(() => {
      vi.advanceTimersByTime(PAGE_HOLD_MS - 1);
    });
    expect(holding()).toBe(true);
    act(() => {
      vi.advanceTimersByTime(1);
    });

    expect(shown()).toBe(true);
    expect(screen.getByRole('heading', { name: 'Slow' })).toBeInTheDocument();
  });
});

/** The glyph beside the title of the page a person can see. */
const glyphBeside = (name: string): string | null | undefined =>
  screen
    .getByRole('heading', { level: 1, name })
    .closest('header')
    ?.querySelector('[data-ov-header-tile] svg')
    ?.getAttribute('data-ov-glyph');

/** Back or Forward of the tab on screen. */
function travel(to: 'back' | 'forward'): void {
  act(() => {
    const id = store?.getSnapshot().active;
    if (id !== null && id !== undefined) {
      store?.[to](id);
    }
  });
}

describe('the glyph of a header while the tab holds the page it left', () => {
  it("stays the held page's, and changes with the title in the commit that shows the new page", () => {
    mount();
    expect(glyphBeside('Widgets')).toBe('box');

    go('slow');
    expect(holding()).toBe(true);
    expect(glyphBeside('Widgets')).toBe('box');

    phases.list.set('rows');
    expect(glyphBeside('Slow')).toBe('rocket');
  });

  it.each(['back', 'forward'] as const)("stays the held page's on %s", (to) => {
    phases.list.set('rows');
    mount();
    go('slow');
    go('widgets');
    if (to === 'forward') {
      travel('back');
      travel('back');
    }

    phases.list.set('loading');
    travel(to);
    expect(holding()).toBe(true);
    expect(glyphBeside('Widgets')).toBe('box');

    phases.list.set('rows');
    expect(glyphBeside('Slow')).toBe('rocket');
  });

  it("takes the visual of the held page's own type when it arrives late, and not the new page's", () => {
    phases.list.set('rows');
    mount();
    go('slow');
    go('filtered');
    expect(holding()).toBe(true);
    expect(glyphBeside('Slow')).toBe('rocket');

    visuals.set('type:acme/slow', { icon: 'layers' });
    expect(glyphBeside('Slow')).toBe('layers');
  });
});

describe('an extension view whose plugin does not run', () => {
  it('has the glyph of its tab beside its title', () => {
    mount();

    act(() => {
      store?.open(
        {
          route: {
            kind: 'extension-view',
            plugin: 'gone',
            point: 'sidebar',
            offer: 'peer/manager',
          },
        },
        { source: 'test' },
      );
    });

    const tab = screen
      .getByRole('tab', { selected: true })
      .querySelector('svg')
      ?.getAttribute('data-ov-glyph');
    expect(tab).toBeTruthy();
    expect(
      screen
        .getByRole('heading', { level: 1 })
        .closest('header')
        ?.querySelector('[data-ov-header-tile] svg')
        ?.getAttribute('data-ov-glyph'),
    ).toBe(tab);
  });
});

describe('a list page that gives evidence of its reply', () => {
  it.each<readonly [string, FilterPhase]>([
    ['rows', 'rows'],
    ['a refusal', 'denied'],
    ['a failure with nothing received', 'failed'],
  ])('is shown in the commit that moves the tab once it has drawn %s', (_what, phase) => {
    phases.filter.set(phase);
    mount();

    go('filtered');

    expect(shown()).toBe(true);
  });

  it('holds the page before while nothing has been received, and shows the new page when a reply comes', () => {
    mount();

    go('filtered');
    expect(holding()).toBe(true);

    phases.filter.set('rows');

    expect(shown()).toBe(true);
    expect(screen.getByRole('heading', { name: 'Filtered' })).toBeInTheDocument();
  });
});

describe.each<readonly [string, string, typeof phases.detail]>([
  ['a detail page', 'thing', phases.detail],
  ['an overview page', 'scope', phases.overview],
])('%s', (_kind, page, phase) => {
  it.each<DetailPhase>(['ready', 'not found', 'denied', 'failed'])(
    'is shown in the commit that moves the tab once its source says %s',
    (state) => {
      phase.set(state);
      mount();

      go(page, 'acme', page === 'thing' ? { name: 'alpha' } : {});

      expect(shown()).toBe(true);
    },
  );

  it.each<DetailPhase>(['loading', 'ready without a view'])(
    'holds the page before while its source says %s, and shows the new page when the object comes',
    (state) => {
      phase.set(state);
      mount();

      go(page, 'acme', page === 'thing' ? { name: 'alpha' } : {});
      expect(holding()).toBe(true);

      phase.set('ready');

      expect(shown()).toBe(true);
    },
  );
});

describe('a page that is settled when it is drawn', () => {
  it('is shown in the commit that moves the tab when the plugin draws it whole, whatever its body says it is doing', () => {
    mount();

    go('custom');

    expect(shown()).toBe(true);
    expect(screen.getByText('Still reading…')).toBeInTheDocument();
  });

  it("is shown in the commit that moves the tab when it is a page of the host's own", () => {
    mount();

    go(HOME_PAGE_ID, HOST_PLUGIN);

    expect(shown()).toBe(true);
    expect(screen.getByRole('heading', { name: 'Home' })).toBeInTheDocument();
  });

  it("is held until a page of the host's own that settles itself says it has drawn, and then shown with no timer", () => {
    const drawn = controlled(false);
    registerHostPage({
      id: 'settles-itself',
      title: 'Settles itself',
      icon: 'box',
      settlesItself: true,
      Page: function Loading() {
        const done = drawn.use();
        useReportSettled(done);
        return <p>{done ? 'Drawn' : 'Loading its body'}</p>;
      },
    });
    mount();

    stepTo('settles-itself', HOST_PLUGIN);

    expect(holding()).toBe(true);
    expect(screen.getByText('Loading its body')).toBeInTheDocument();
    drawn.set(true);
    expect(shown()).toBe(true);
    expect(screen.getByText('Drawn')).toBeInTheDocument();
  });

  it('is shown in the commit that moves the tab when it is the fallback of a page that threw', () => {
    mount();

    go('throwing');

    expect(shown()).toBe(true);
    expect(screen.getByRole('alert')).toHaveTextContent('This page failed to display.');
  });

  it('is shown in the commit that moves the tab when it says a plugin did not load', () => {
    mount();

    go('overview', 'gone');

    expect(shown()).toBe(true);
    expect(screen.getByRole('alert')).toBeInTheDocument();
  });
});

describe('a page that says a plugin is loading', () => {
  it('holds the page before, as the loading it says is waiting for something, until the plugin is there or the hold ends', () => {
    vi.useFakeTimers();
    registerHostPage({ id: GRAPH_PAGE, title: 'Graph', icon: 'box', Page: () => <p>Graph</p> });
    mount();

    // The graph of a connection is of its area, whichever plugin has loaded.
    stepTo(
      'overview',
      'late',
      { connection: 'north' },
      {
        plugin: HOST_PLUGIN,
        contribution: GRAPH_PAGE,
        params: { plugin: 'late', connection: 'north' },
      },
    );
    expect(holding()).toBe(true);
    act(() => {
      vi.advanceTimersByTime(PAGE_HOLD_MS);
    });

    expect(shown()).toBe(true);
    expect(screen.getByRole('status', { name: 'Loading Late plugin' })).toBeInTheDocument();
  });
});
