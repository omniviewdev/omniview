import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore } from '../../shell';
import { openSession, SESSION_VERSION } from '../../shell/session';
import type {
  ContextV1,
  CustomPageV1,
  DetailPageV1,
  DetailSource,
  ListPageV1,
  OverviewPageV1,
  SidebarContextV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { acme, answering, widgetPage, WIDGETS, type Widget } from '../testing';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import type { ConnectionsApi } from './connections/api';
import { PluginHost } from './PluginHost';
import { INTENT_DWELL_MS, INTENT_DEBOUNCE_MS } from './pages/prefetch';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// A route may name no connection where the plugin has one: the host knows which it is, and tells every hook of the plugin the key and never the gap.

type Where = 'list' | 'detail' | 'overview' | 'custom' | 'sidebar' | 'prefetch';
const told: Array<{ readonly where: Where; readonly connection: string | undefined }> = [];
const tell = (where: Where, context: Pick<ContextV1, 'route'>) => {
  told.push({ where, connection: context.route.connection });
};

const source: DetailSource = {
  refreshing: false,
  refresh: async () => undefined,
  state: { kind: 'ready' },
  view: {
    facts: [],
    commands: {},
    counts: {},
    tabs: { overview: { kind: 'overview', sections: [] } },
  },
};
const list: ListPageV1<Widget> = {
  ...widgetPage('Widgets', (context) => {
    tell('list', context);
    return answering(WIDGETS)(context);
  }),
  usePrefetch: (context) => {
    tell('prefetch', context);
  },
};
const detail: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'acme::v1::Sprocket',
  definition: {
    kind: 'Sprocket',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: (context) => {
    tell('detail', context);
    return { scope: [], source };
  },
};
const overview: OverviewPageV1 = {
  kind: 'overview',
  definition: {
    title: 'Overview',
    tile: { icon: 'server' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: (context) => {
    tell('overview', context);
    return { scope: [], source };
  },
};
const custom: CustomPageV1 = {
  kind: 'custom',
  scope: 'connection',
  title: 'Notes',
  icon: 'box',
  Body: ({ context }) => {
    tell('custom', context);
    return <p>Notes</p>;
  },
};
const ENTRY: PluginEntry = {
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme({
    sidebar: {
      label: 'Acme navigation',
      title: 'Acme',
      nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box' }],
      useNodes: (context: SidebarContextV1) => {
        tell('sidebar', context);
        return undefined;
      },
    },
    pages: { widgets: list, sprocket: detail, overview, notes: custom },
  }),
};

async function openAt(page: string, keys: readonly string[]) {
  const connections = {
    ...unusedVerbs,
    states: async () => ({
      acme: keys.map((id) => ({ connection: { id, name: id }, readiness: 'CONNECTED' })),
    }),
    onSync: () => () => undefined,
    onStatus: () => () => undefined,
  } as unknown as ConnectionsApi;
  const route = {
    plugin: 'acme',
    contribution: page,
    params: page === 'sprocket' ? { name: 'cog' } : {},
  };
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: { version: 2, active: 't', tabs: [{ id: 't', route, pinned: false, preview: false }] },
    panel: { version: 1 },
  });
  const session = openSession(
    { read: async () => text, write: async () => undefined, keep: async () => undefined },
    text,
  );
  render(
    <PluginHost
      plugins={pluginSource([ENTRY])}
      inventory="ready"
      link={NO_ROUTE}
      session={session}
      panel={createPanelStore()}
      connections={connections}
      onRetry={vi.fn()}
      onRetryInventory={vi.fn()}
    />,
  );
  await act(async () => {
    await vi.advanceTimersByTimeAsync(50);
  });
}

beforeEach(() => {
  vi.useFakeTimers();
  told.length = 0;
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const last = (where: Where) => told.findLast((one) => one.where === where);

describe('a route that names no connection', () => {
  it.each([
    ['widgets', 'list'],
    ['sprocket', 'detail'],
    ['overview', 'overview'],
    ['notes', 'custom'],
  ] as const)("has the page %s and the sidebar told the plugin's only one", async (page, where) => {
    await openAt(page, ['north']);
    expect(last(where)).toEqual({ where, connection: 'north' });
    expect(last('sidebar')).toEqual({ where: 'sidebar', connection: 'north' });
  });

  it('has a page that is read ahead told it too', async () => {
    await openAt('overview', ['north']);
    fireEvent.pointerEnter(screen.getByRole('treeitem', { name: 'Widgets' }), {
      pointerType: 'mouse',
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(INTENT_DWELL_MS + INTENT_DEBOUNCE_MS + 50);
    });
    expect(last('prefetch')).toEqual({ where: 'prefetch', connection: 'north' });
  });

  it.each([
    ['widgets', 'list'],
    ['sprocket', 'detail'],
    ['overview', 'overview'],
    ['notes', 'custom'],
  ] as const)(
    'calls no hook of the page %s where the plugin has two: nobody chose',
    async (page, where) => {
      await openAt(page, ['north', 'south']);
      told.length = 0;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1000);
      });
      expect(last(where)).toBeUndefined();
      expect(last('sidebar')?.connection).toBeUndefined();
    },
  );

  it('has a custom page name it in the scope lane', async () => {
    await openAt('notes', ['north']);
    expect(screen.getByRole('group', { name: 'Acme scope' })).toHaveTextContent('north');
  });
});
