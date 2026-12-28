import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  useBinding,
  type DataState,
  type HostSourceStatus,
  type ResourcesBinding,
} from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useMemo } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { PREFETCH_VIEW_LINGER_MS } from '../../../packages/omniviewdev-runtime/src/viewdata/limits';
import { createPanelStore } from '../../shell';
import type {
  ContextV1,
  ListPageV1,
  ListPageViewV1,
  SidebarNodeV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { acme, answering, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
import { pluginSource } from './home/homeTesting';
import { PluginHost } from './PluginHost';
import { INTENT_DWELL_MS, PREFETCH_RELEASE_MS } from './pages/prefetch';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// What a warm-up is for: the page that opens after it finds what it read. The window mounts the page's own `usePrefetch` under the runtime's `ResourcePrefetchScope`, so the source view the warm-up opened is the one the page acquires
// (one native open in all), the page draws its rows in its first commit and the tab shows it at once, and a view that only a warm-up ever held is let go soon, not after the minutes a page's view stays. The plugin reads through the curated
// entry (`@omniviewdev/runtime/ui/v2`) and the window scopes through the main entry: the same module, or the mark would never reach the view.

const native = vi.hoisted(() => ({ open: vi.fn() }));
vi.mock('../../../packages/omniviewdev-runtime/src/viewdata/store', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  openView: native.open,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/useResolvedPluginId', () => ({
  useResolvedPluginId: (id?: string) => id ?? 'provider',
}));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness',
  async (importOriginal) => ({
    ...(await importOriginal<Record<string, unknown>>()),
    useConnectionReadiness: () => ({ phase: 'connected' }),
  }),
);
vi.mock(
  '../../../packages/omniviewdev-runtime/src/connection/connectionReadiness',
  async (importOriginal) => ({
    ...(await importOriginal<Record<string, unknown>>()),
    getConnectionReadinessGeneration: () => 1,
    isConnectionReadinessCurrent: (_plugin: string, _connection: string, generation: number) =>
      generation === 1,
    connectionReadinessStore: () => ({ subscribe: () => () => undefined }),
  }),
);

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

const following: HostSourceStatus = {
  state: 'following',
  mode: 'snapshotAndUpdates',
  continuity: 'bestEffort',
  count: { kind: 'exact', value: '1' },
};
const live: DataState = {
  phase: 'ready',
  freshness: 'live',
  coverage: 'complete',
  source: { owner: 'sessions', key: 'audience:digest' },
};
const READ: ResourcesBinding = {
  source: 'resources',
  plugin: 'acme',
  connection: 'north',
  type: 'items',
};

/** The native view the runtime opens, as far as `useBinding` asks of it. */
type OpenedView = {
  readonly getSnapshot: () => {
    readonly viewGeneration: string;
    readonly records: Map<string, Record<string, unknown>>;
    readonly status: HostSourceStatus;
    readonly complete: boolean;
    readonly state: DataState;
    readonly answers: number;
  };
  readonly recordCount: () => number;
  readonly subscribe: () => () => void;
  readonly refresh: Mock;
  readonly visible: Mock;
  readonly close: Mock;
};

/** A source view whose snapshot is complete from the start, with one record. */
function opened(): OpenedView {
  const snapshot = {
    viewGeneration: 'g1',
    records: new Map<string, Record<string, unknown>>([['r1', {}]]),
    status: following,
    complete: true,
    state: live,
    answers: 1,
  };
  return {
    getSnapshot: () => snapshot,
    recordCount: () => snapshot.records.size,
    subscribe: () => () => undefined,
    refresh: vi.fn(),
    visible: vi.fn(),
    close: vi.fn(),
  };
}

/** What the page reads: the one collection, through the curated entry, as its own data hook and its warm-up both do. */
function useGizmos(_context: ContextV1): ListPageViewV1<Widget> {
  const { data: records, state } = useBinding(READ);
  const rows = useMemo(
    () => records.map((_record, index) => ({ key: String(index), name: `gizmo ${String(index)}` })),
    [records],
  );
  const ready = state.phase === 'ready';
  return {
    frame: {
      tab: { title: 'Gizmos', icon: 'box' },
      path: ['Acme', 'Gizmos'],
      scope: [{ label: 'Scope', icon: 'server', text: 'none' }],
    },
    source: {
      state: { kind: ready ? 'ready' : 'loading' },
      rows,
      complete: ready,
      refreshing: false,
      refresh: async () => undefined,
    },
  };
}

function useWarmGizmos(): void {
  useBinding(READ);
}

const gizmos: ListPageV1<Widget> = {
  ...widgetPage('Gizmos', useGizmos),
  usePrefetch: useWarmGizmos,
};
const nodes: readonly SidebarNodeV1[] = [
  {
    id: 'group',
    label: 'Group',
    icon: 'layers',
    children: [
      { id: 'widgets', label: 'Widgets', icon: 'box' },
      { id: 'gizmos', label: 'Gizmos', icon: 'box' },
    ],
  },
];
const entries: readonly PluginEntry[] = [
  {
    id: 'acme',
    name: 'Acme plugin',
    phase: 'ready',
    contribution: acme({
      sidebar: { label: 'Acme navigation', title: 'Acme', nodes },
      pages: { widgets: widgetPage('Widgets', answering(WIDGETS)), gizmos },
    }),
  },
];

function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <PluginHost
        plugins={pluginSource(entries)}
        inventory="ready"
        link={NO_ROUTE}
        session={startedOn(entries)}
        panel={createPanelStore()}
        onRetry={vi.fn()}
        onRetryInventory={vi.fn()}
      />
    </QueryClientProvider>,
  );
  return client;
}

const entry = (name: string) => screen.getByRole('treeitem', { name });
/** Moves the clock, letting the promises and the timers it releases run. */
const advance = async (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
const layers = (role: string) => document.querySelectorAll(`[data-page-layer="${role}"]`).length;
let views: OpenedView[];

beforeEach(() => {
  vi.useFakeTimers();
  views = [];
  native.open.mockReset().mockImplementation(async () => {
    const view = opened();
    views.push(view);
    return view;
  });
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('a click after the pointer rested on the entry', () => {
  it('opens the source view once in all, and the page draws its rows in its first commit: the tab shows it at once, with nothing held', async () => {
    mount();
    fireEvent.pointerEnter(entry('Gizmos'), { pointerType: 'mouse' });
    await advance(INTENT_DWELL_MS);
    expect(views).toHaveLength(1);

    act(() => {
      fireEvent.click(entry('Gizmos'));
    });

    expect(views).toHaveLength(1);
    expect(screen.getByText('gizmo 0')).toBeInTheDocument();
    expect(screen.queryByText('alpha')).toBeNull();
    expect(layers('held')).toBe(0);
    expect(layers('staged')).toBe(0);
    await advance(0);
    expect(views).toHaveLength(1);
  });

  it('is what makes it so: with no pointer resting, the page opens the view itself and the page before it stays until its rows come', async () => {
    mount();

    act(() => {
      fireEvent.click(entry('Gizmos'));
    });

    expect(screen.getByText('alpha')).toBeInTheDocument();
    expect(screen.queryByText('gizmo 0')).toBeNull();
    expect(layers('held')).toBe(1);
    expect(layers('staged')).toBe(1);

    await advance(0);

    expect(views).toHaveLength(1);
    expect(screen.getByText('gizmo 0')).toBeInTheDocument();
    expect(screen.queryByText('alpha')).toBeNull();
    expect(layers('held')).toBe(0);
  });
});

describe('a view that only a warm-up held', () => {
  it("is let go PREFETCH_VIEW_LINGER_MS after the warm-up, which is the mark of the main entry's scope on a view read through the curated entry", async () => {
    mount();
    fireEvent.pointerEnter(entry('Gizmos'), { pointerType: 'mouse' });
    await advance(INTENT_DWELL_MS);
    expect(views).toHaveLength(1);
    fireEvent.pointerLeave(entry('Gizmos'), { pointerType: 'mouse' });

    await advance(PREFETCH_RELEASE_MS + PREFETCH_VIEW_LINGER_MS - 1);
    expect(views[0]?.close).not.toHaveBeenCalled();
    await advance(1);

    expect(views[0]?.close).toHaveBeenCalledTimes(1);
  });
});
