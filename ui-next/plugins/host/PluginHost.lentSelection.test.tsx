import { MenuHost } from '@omniviewdev/kit';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { PluginManager } from '@omniviewdev/runtime/api';
import type * as Wails from '@wailsio/runtime';
import type { ExtensionEdge, ExtensionOffer } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ListPageV1, ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { ActionDescriptor, HostRecord } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useSyncExternalStore } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import type { ActivityFeed, ActivityRecordLike } from '../../shell/panel/activity';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import { STATE_VERSION } from '../../shell/core/tabs';
import { resetConnectionReadinessForTests } from '../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import { acme } from '../testing';
import { ExtensionAuthority, type ExtensionSource } from './extensions/extensionAuthority';
import { ExtensionAuthorityContext } from './extensions/extensionAuthorityContext';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { PluginHost } from './PluginHost';
import { NO_ROUTE } from './pages/route';
import { ServesGate } from './extensions/ServesGate';
// The lazy chunks of the host's points: their load counts against no test's wait.
import './detail/resourcePlaces';
import './extensions/ServesFollowers';

// The actions of other plugins that accept several chosen objects, in the selection bar of a list whose plugin does nothing for them. The host's reading of a row is what the fixture holds of it, as in the row's menu.

const host = vi.hoisted(() => ({
  /** What the host holds, by address key, the labels each lacks, and the keys at which it holds another object. */
  held: new Map<string, unknown>(),
  unlabelled: new Set<string>(),
  replaced: new Set<string>(),
  asked: new Set<string>(),
  /** The keys the window asks about no more. */
  released: new Set<string>(),
  /** The keys whose ask fails, and those the host does not answer. */
  unreadable: new Set<string>(),
  silent: new Set<string>(),
  /** The keys asked in one turn of the window, which the client sends as one call (`askShown`), for each such turn. */
  calls: [] as string[][],
  turn: undefined as string[] | undefined,
  plan: vi.fn(),
  lent: new Map<string, unknown[]>(),
}));
vi.mock('@wailsio/runtime', async (original) => {
  const actual = await original<typeof Wails>();
  return { ...actual, Events: { ...actual.Events, On: () => () => undefined } };
});
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/shown', () => ({
  askShown: async (...args: unknown[]) => {
    const [, , key, , tests] = args as [
      string,
      string,
      string,
      number,
      ReadonlyArray<{ readonly label: string }>,
    ];
    host.asked.add(key);
    if (!host.turn) {
      host.calls.push((host.turn = []));
      queueMicrotask(() => {
        host.turn = undefined;
      });
    }

    host.turn.push(key);
    if (host.unreadable.has(key)) {
      throw new Error('the object could not be read');
    }

    if (host.silent.has(key)) {
      return new Promise(() => undefined);
    }

    const held = host.held.get(key) as { readonly reference: Record<string, unknown> } | undefined;
    return {
      labels: tests.map(() => (host.unlabelled.has(key) ? 'no' : 'yes')),
      resource:
        held && host.replaced.has(key)
          ? { ...held, reference: { ...held.reference, incarnation: 'uid-other' } }
          : (held ?? null),
    };
  },
  releaseShown: async (...args: unknown[]) => {
    host.released.add(args[2] as string);
  },
}));
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/client', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  Catalog: async () => ({
    provider: 'acme',
    revision: '1',
    coverage: { kind: 'complete' },
    types: [{ type: 'items' }],
  }),
}));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness',
  () => ({ useConnectionReadiness: () => ({ phase: 'connected' }) }),
);
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionGeneration', () => ({
  useConnectionGeneration: () => 1,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionQueryGuard', () => ({
  useConnectionQueryGuard: () => (_key: unknown, _signal: unknown, read: () => unknown) => read(),
}));
vi.mock('../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  GetActions: async (plugin: string, route: { owner?: string }) =>
    route.owner === undefined ? [] : (host.lent.get(plugin) ?? []),
  GetHostActions: async () => ({ revision: 0, actions: [] }),
  accessActions: async () => [],
  PlanAction: host.plan,
}));

const ITEMS = [{ provider: 'acme', type: 'items' }];
/** A plugin that changes the owner's items by a grant, and offers that at the menu of any resource. */
function contributor(
  id: string,
  offers: readonly ExtensionOffer[],
  bindings: readonly ExtensionEdge[],
  operations = ['catalog', 'get', 'update'],
): ExtensionSource {
  return {
    id,
    generation: `${id}-life`,
    ordinaryReady: false,
    requires: { connections: [{ plugin: 'owner', operations, resource_types: ['items'] }] },
    manifest: JSON.stringify({ schemaVersion: 2, id, points: [], offers, bindings }),
  };
}

const offer = (id: string, label: string): ExtensionOffer => ({
  id,
  label,
  kind: 'menu',
  protocol: 'host/resource-item@1',
  requests: [],
  action: { kind: 'action', id },
});
const bound = (id: string, when?: ExtensionEdge['when']): ExtensionEdge => ({
  target: 'host/resource-item',
  offer: id,
  ...(when ? { when } : {}),
});
const accepting = (
  id: string,
  label: string,
  over: Partial<ActionDescriptor> = {},
): ActionDescriptor => ({
  id,
  label,
  description: '',
  icon: '',
  scope: 'connection',
  effect: 'write',
  streaming: false,
  connectionOwner: 'owner',
  accepts: { types: ['items'], selection: 'many' },
  ...over,
});

const protect = accepting('protect', 'Protect');
const cogs = contributor(
  'cogs',
  [offer('protect', 'Protect')],
  [bound('protect', [{ label: 'app' }])],
);

type Row = { readonly key: string; readonly name: string };
const rowsOf = (count: number): readonly Row[] =>
  Array.from({ length: count }, (_, at) => ({ key: `r${String(at)}`, name: `row-${String(at)}` }));
const addressOf = (name: string, type = 'items') => ({
  provider: 'acme',
  authority: 'saved',
  type,
  scope: [],
  id: name,
});
function recordOf(name: string, type = 'items'): HostRecord {
  return {
    key: name,
    addressKey: `key-${name}`,
    targetId: 'items',
    route: { connection: 'west' },
    displayName: name,
    record: {
      reference: { address: addressOf(name, type), incarnation: `uid-${name}` },
      body: {},
      representation: { id: 'v1', revision: '1' },
      coverage: { kind: 'complete', paths: [] },
    },
  };
}

function feed() {
  let records: readonly ActivityRecordLike[] = [];
  const listeners = new Set<() => void>();
  return {
    activity: {
      getSnapshot: () => records,
      getError: () => undefined,
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
    } as unknown as ActivityFeed,
    ended: (id: string) => {
      act(() => {
        records = [{ id, task: { state: 'succeeded' } } as unknown as ActivityRecordLike];
        for (const listener of listeners) {
          listener();
        }
      });
    },
  };
}

type Mounted = {
  readonly count?: number;
  readonly contributors?: readonly ExtensionSource[];
  readonly typeOf?: (name: string) => string;
  readonly activity?: ActivityFeed;
  /** The owner's own menu point of a row, and the tag its row publishes there. */
  readonly tagOf?: (name: string) => string;
  /** The page's own name of a row. */
  readonly labelOf?: (name: string) => string;
};

const rowPoint = { kind: 'menu', protocol: 'owner/actions@1', fields: { tag: 'string' } } as const;
const NO_SHELLS: readonly never[] = [];

async function mount({
  count = 6,
  contributors = [cogs],
  typeOf = () => 'items',
  activity,
  tagOf,
  labelOf,
}: Mounted = {}) {
  const authority = new ExtensionAuthority();
  const points =
    tagOf === undefined
      ? []
      : [
          {
            ...rowPoint,
            id: 'actions',
            label: 'Item actions',
            placement: 'context-menu',
            contract: { package: '@unit/points', version: '1.0.0', export: 'actions' },
          },
        ];
  await authority.replaceSources([
    ...contributors,
    {
      id: 'owner',
      generation: 'owner-life',
      ordinaryReady: true,
      manifest: JSON.stringify({ schemaVersion: 2, id: 'owner', points, offers: [], bindings: [] }),
    },
  ]);
  const rows = rowsOf(count);
  for (const row of rows) {
    host.held.set(`key-${row.name}`, {
      reference: { address: addressOf(row.name), incarnation: `uid-${row.name}` },
      name: row.name,
      scope: [],
      version: 'v1',
    });
  }

  let source = {
    state: { kind: 'ready' as const },
    rows,
    complete: true,
    refreshing: false,
    refresh: async () => undefined,
  };
  const listeners = new Set<() => void>();
  const subscribe = (notify: () => void) => {
    listeners.add(notify);
    return () => {
      listeners.delete(notify);
    };
  };

  /** The list reads its rows anew, as after a write: other objects for the same keys, and one of them gone. */
  const readAgain = (without: string) => {
    act(() => {
      source = {
        ...source,
        rows: source.rows.filter((row) => row.name !== without).map((row) => ({ ...row })),
      };
      for (const notify of listeners) {
        notify();
      }
    });
  };

  const list: ListPageV1<Row> = {
    kind: 'list',
    definition: {
      title: 'Items',
      nouns: { one: 'Item', other: 'Items' },
      lines: 1,
      getRowKey: (row) => row.key,
      searchText: (row) => row.name,
      columns: [
        {
          id: 'name',
          header: 'Name',
          fit: 'id',
          text: (row) => row.name,
          cell: (row) => <button type="button">{row.name}</button>,
        },
      ],
      ...(labelOf === undefined ? {} : { rowLabel: (row: Row) => labelOf(row.name) }),
      ...(tagOf === undefined
        ? {}
        : { rowOutlet: (row: Row) => ({ point: 'actions', context: { tag: tagOf(row.name) } }) }),
    },
    usePage: (): ListPageViewV1<Row> => {
      const read = useSyncExternalStore(subscribe, () => source);
      return {
        frame: { tab: { title: 'Items', icon: 'box' }, path: ['Owner', 'Items'] },
        source: read,
        record: (row) => recordOf(row.name, typeOf(row.name)),
        typeTarget: { provider: 'acme', authority: 'saved', type: 'items', scope: [] },
      };
    },
  };
  const contribution = acme({ pages: { ...acme().pages, items: list }, home: 'items' });
  const plugins = pluginSource([
    { id: 'owner', phase: 'ready', name: 'Owner', contribution, generation: 'owner-life' },
  ]);
  const here = { plugin: 'owner', contribution: 'items', params: { connection: 'west' } };
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: STATE_VERSION,
      active: 'T',
      tabs: [
        {
          id: 'T',
          pinned: false,
          preview: false,
          route: here,
          history: { entries: [here], index: 0 },
        },
      ],
    },
  });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ServesGate authority={authority} />
      <MenuHost>
        <ExtensionAuthorityContext.Provider value={authority}>
          <PluginHost
            plugins={plugins}
            inventory="ready"
            link={NO_ROUTE}
            onRetry={vi.fn()}
            onRetryInventory={vi.fn()}
            activity={activity}
            session={openSession(memoryStorage(text).storage, text)}
            terminals={{
              shells: { getSnapshot: () => NO_SHELLS, subscribe: () => () => undefined },
            }}
            connections={{
              ...unusedVerbs,
              states: async () => ({
                owner: [{ connection: { id: 'west', name: 'west' }, readiness: 'CONNECTED' }],
              }),
              start: async () => ({ status: 'CONNECTED' }),
              onSync: () => () => undefined,
              onStatus: () => () => undefined,
            }}
          />
        </ExtensionAuthorityContext.Provider>
      </MenuHost>
    </QueryClientProvider>,
  );
  await screen.findByRole('button', { name: 'row-0' });
  return { authority, readAgain };
}

const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const select = (...names: string[]) => {
  for (const name of names) {
    fireEvent.click(box(name));
  }
};

const bar = () => screen.getByRole('group', { name: 'Selection actions' });
const action = (name: string) => screen.getByRole('button', { name });
/** Why a button of the bar is off, as a person is told; nothing while it can be pressed. */
const why = (name: string) => {
  const button = action(name);
  if (button.getAttribute('aria-disabled') !== 'true' && !button.hasAttribute('disabled')) {
    return undefined;
  }

  const described = button
    .getAttribute('aria-describedby')
    ?.split(' ')
    .map((id) => document.getElementById(id)?.textContent)
    .join(' ');
  return button.getAttribute('aria-description') ?? described ?? button.title;
};

const read = async (...names: string[]) => {
  await waitFor(() => {
    for (const name of names) {
      expect(host.asked).toContain(`key-${name}`);
    }
  });
};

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

beforeAll(() => {
  installDialog();
  installPopover();
});
afterAll(() => {
  teardown();
});
beforeEach(() => {
  host.held.clear();
  host.unlabelled.clear();
  host.replaced.clear();
  host.asked.clear();
  host.released.clear();
  host.unreadable.clear();
  host.silent.clear();
  host.calls.length = 0;
  host.lent.clear();
  host.lent.set('cogs', [protect]);
  host.plan
    .mockReset()
    .mockReturnValue(
      Object.assign(Promise.resolve({ record: { id: 'run-1' } }), {
        cancel: async () => undefined,
      }),
    );
  vi.spyOn(PluginManager, 'ReadExtensionAsset').mockImplementation(
    () => Object.assign(Promise.resolve(''), { cancel: async () => undefined }) as never,
  );
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  resetConnectionReadinessForTests();
});

const PROTECT = 'Protect · cogs';
const NOT_READ = 'Not every selected Item could be read.';
const DOES_NOT_APPLY = 'It does not apply to every selected Item.';

describe('an action of another plugin that accepts several objects, in the selection bar', () => {
  it('stands there for the chosen rows it can all take, and hands the host each of them, then clears the selection once the run succeeded', async () => {
    const runs = feed();
    await mount({ activity: runs.activity });
    await read('row-0', 'row-1', 'row-2');
    select('row-2', 'row-0');
    await waitFor(() => {
      expect(why(PROTECT)).toBeUndefined();
    });
    fireEvent.click(action(PROTECT));
    await waitFor(() => {
      expect(host.plan).toHaveBeenCalledOnce();
    });
    expect(host.plan.mock.calls[0]?.slice(0, 2)).toEqual([
      'cogs',
      expect.objectContaining({
        route: { connection: 'west' },
        action: 'protect',
        chosen: [
          { address: addressOf('row-0'), incarnation: 'uid-row-0' },
          { address: addressOf('row-2'), incarnation: 'uid-row-2' },
        ],
      }),
    ]);
    runs.ended('run-1');
    await waitFor(() => {
      expect(screen.queryByRole('group', { name: 'Selection actions' })).toBeNull();
    });
  });

  it('runs on while its own writes change the chosen rows, and says how many it is on', async () => {
    const cancel = vi.fn(async () => undefined);
    host.plan.mockReturnValue(Object.assign(new Promise(() => undefined), { cancel }));
    const { readAgain } = await mount();
    await read('row-0', 'row-1');
    select('row-0', 'row-1');
    await waitFor(() => {
      expect(why(PROTECT)).toBeUndefined();
    });
    fireEvent.click(action(PROTECT));
    expect(await screen.findByRole('heading', { name: 'Protect: 2 resources' })).toBeTruthy();
    readAgain('row-1');
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 100));
    });
    expect(cancel).not.toHaveBeenCalled();
    expect(screen.getByRole('heading', { name: 'Protect: 2 resources' })).toBeTruthy();
  });

  it('names the one chosen row in the question, as from its menu', async () => {
    host.plan.mockReturnValue(
      Object.assign(new Promise(() => undefined), { cancel: async () => undefined }),
    );
    await mount({ labelOf: (name) => `the ${name}` });
    await read('row-0');
    select('the row-0');
    await waitFor(() => {
      expect(why(PROTECT)).toBeUndefined();
    });
    fireEvent.click(action(PROTECT));
    expect(await screen.findByRole('heading', { name: 'Protect: the row-0' })).toBeTruthy();
  });

  it('is dimmed, not taken away, where one chosen row does not meet the condition of the offer', async () => {
    host.unlabelled.add('key-row-1');
    await mount();
    await read('row-0', 'row-1');
    select('row-0');
    await waitFor(() => {
      expect(why(PROTECT)).toBeUndefined();
    });
    const before = [...bar().querySelectorAll('button')];
    select('row-1');
    expect(why(PROTECT)).toBe(DOES_NOT_APPLY);
    // The same buttons in the same places.
    const after = [...bar().querySelectorAll('button')];
    expect(after).toHaveLength(before.length);
    after.forEach((button, at) => {
      expect(button).toBe(before[at]);
    });
    fireEvent.click(action(PROTECT));
    expect(host.plan).not.toHaveBeenCalled();
    select('row-1');
    expect(why(PROTECT)).toBeUndefined();
  });

  it('is dimmed where one chosen row is not of a type it takes', async () => {
    await mount({ typeOf: (name) => (name === 'row-1' ? 'others' : 'items') });
    await read('row-0');
    select('row-0', 'row-1');
    await waitFor(() => {
      expect(why(PROTECT)).toBe('Not every selected Item is of a type it takes.');
    });
  });

  it('reads the chosen rows the table never drew, in one call, and can be pressed once they are read', async () => {
    // More rows than the table draws.
    await mount({ count: 60 });
    await read('row-0', 'row-1');
    const drawn = new Set(host.asked);
    expect(drawn).not.toContain('key-row-59');
    host.calls.length = 0;
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all loaded rows' }));
    await waitFor(() => {
      expect(why(PROTECT)).toBeUndefined();
    });
    // The rows not read before, and no other.
    expect(host.calls.map((call) => call.length)).toEqual([60 - drawn.size]);
    expect(host.asked.size).toBe(60);
  });

  it('says that it reads the chosen rows while the host has not answered', async () => {
    host.silent.add('key-row-59');
    await mount({ count: 60 });
    await read('row-0');
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all loaded rows' }));
    await waitFor(() => {
      expect(why(PROTECT)).toBe('Reading the selected Items…');
    });
  });

  it('says that a chosen row could not be read where the read failed', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    host.unreadable.add('key-row-59');
    await mount({ count: 60 });
    await read('row-0');
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all loaded rows' }));
    await waitFor(() => {
      expect(why(PROTECT)).toBe(NOT_READ);
    });
  });

  it('reads no chosen row for the bar where no action for several is on it, or one that the row itself can tell', async () => {
    const single = contributor('one', [offer('mark', 'Mark')], [bound('mark')]);
    host.lent.set('one', [
      accepting('mark', 'Mark', { accepts: { types: ['items'], selection: 'one' } }),
    ]);
    const atRow: ExtensionOffer = {
      id: 'protect',
      label: 'Protect',
      ...rowPoint,
      requests: ['tag'],
      action: { kind: 'action', id: 'protect' },
    };
    const tagged = contributor(
      'cogs',
      [atRow],
      [{ target: 'owner/actions', offer: 'protect', when: [{ field: 'tag', equals: 'gold' }] }],
    );
    await mount({ contributors: [single, tagged], count: 60, tagOf: () => 'gold' });
    await read('row-0');
    const asked = [...host.asked];
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all loaded rows' }));
    await waitFor(() => {
      expect(why(PROTECT)).toBeUndefined();
    });
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 300));
    });
    expect([...host.asked]).toEqual(asked);
  });

  it('keeps what was read of a chosen row that the table no longer draws', async () => {
    await mount({ count: 100 });
    await read('row-3', 'row-4');
    select('row-3');
    await waitFor(() => {
      expect(why(PROTECT)).toBeUndefined();
    });
    const region = screen
      .getByRole('checkbox', { name: 'Select row-3' })
      .closest<HTMLElement>('[role="region"]')!;
    act(() => {
      region.scrollTop = 2000;
      fireEvent.scroll(region);
    });
    await read('row-80');
    // The rows passed are let go, but not the chosen one.
    await waitFor(() => {
      expect(host.released).toContain('key-row-4');
    });
    expect(host.released).not.toContain('key-row-3');
    select('row-80');
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 300));
    });
    expect(why(PROTECT)).toBeUndefined();
  });

  it('is dimmed with the reason past 64 chosen rows, and reads none of them', async () => {
    await mount({ count: 65 });
    await read('row-0');
    const asked = [...host.asked];
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all loaded rows' }));
    await waitFor(() => {
      expect(why(PROTECT)).toBe('Select at most 64 resources for this action.');
    });
    // The footer has one sentence, which names whose limit it is.
    expect(
      screen.getByText('Protect · cogs: Select at most 64 resources for this action.'),
    ).toBeTruthy();
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 300));
    });
    expect([...host.asked]).toEqual(asked);
  });

  it('is not there for an action that takes one object, another type, or a type that the plugin does not ask to change', async () => {
    const one = contributor('one', [offer('mark', 'Mark')], [bound('mark')]);
    const other = contributor('other', [offer('seal', 'Seal')], [bound('seal')]);
    const reader = contributor(
      'reader',
      [offer('stamp', 'Stamp')],
      [bound('stamp')],
      ['catalog', 'get'],
    );
    const elsewhere = contributor(
      'elsewhere',
      [offer('weld', 'Weld')],
      [bound('weld', [{ type: [{ provider: 'acme', type: 'others' }] }])],
    );
    host.lent.set('one', [
      accepting('mark', 'Mark', { accepts: { types: ['items'], selection: 'one' } }),
    ]);
    host.lent.set('other', [
      accepting('seal', 'Seal', { accepts: { types: ['others'], selection: 'many' } }),
    ]);
    host.lent.set('reader', [accepting('stamp', 'Stamp')]);
    host.lent.set('elsewhere', [accepting('weld', 'Weld')]);
    await mount({ contributors: [cogs, one, other, reader, elsewhere] });
    await read('row-0');
    select('row-0');
    await waitFor(() => {
      expect(why(PROTECT)).toBeUndefined();
    });
    expect([...bar().querySelectorAll('button')].map((button) => button.textContent)).toEqual([
      PROTECT,
    ]);
  });

  it('takes a row whose reading is of another object at its key as not known, also for an offer of every item', async () => {
    const plain = contributor(
      'cogs',
      [offer('protect', 'Protect')],
      [bound('protect', [{ type: ITEMS }])],
    );
    host.replaced.add('key-row-1');
    await mount({ contributors: [plain] });
    await read('row-0', 'row-1');
    select('row-0');
    await waitFor(() => {
      expect(why(PROTECT)).toBeUndefined();
    });
    select('row-1');
    expect(why(PROTECT)).toBe('A selected Item was replaced since it was listed.');
  });

  it("judges an offer at the owner's own point of a row by what each chosen row publishes there, with nothing read", async () => {
    const atRow: ExtensionOffer = {
      id: 'protect',
      label: 'Protect',
      ...rowPoint,
      requests: ['tag'],
      action: { kind: 'action', id: 'protect' },
    };
    const tagged = contributor(
      'cogs',
      [atRow],
      [{ target: 'owner/actions', offer: 'protect', when: [{ field: 'tag', equals: 'gold' }] }],
    );
    await mount({
      contributors: [tagged],
      count: 60,
      tagOf: (name) => (name === 'row-1' ? 'tin' : 'gold'),
    });
    select('row-0', 'row-2');
    await waitFor(() => {
      expect(why(PROTECT)).toBeUndefined();
    });
    select('row-1');
    expect(why(PROTECT)).toBe(DOES_NOT_APPLY);
    expect(host.asked.size).toBe(0);
  });
});
