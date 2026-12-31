import { PluginContext, type PluginContextType } from '@omniviewdev/runtime';
import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import type { Binding, BindingProjection } from '@omniviewdev/runtime/ui/v2';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render, waitFor } from '@testing-library/react';
import { createElement, type ReactElement } from 'react';
import { createRoot } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetConnectionReadinessForTests } from '../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import { heldDrafts, watchLostDrafts } from '../../shell/core/drafts';
import { clearBundle, importBundle, importDevBundle } from './importBundle';

// What the host answers to a request tells something of the plugin it names (that a type is not one of its catalog, say), so what a page asks names its own plugin: the loader binds every function of the curated entry that reads or opens something of
// a plugin to the plugin of the bundle, wherever in the window the code runs. A bundle loaded by the REAL loader, with the real readiness store; only the transports are replaced, and the hooks of the measurements and the log session, whose first
// word of the plugin is what they are called with.
const transport = vi.hoisted(() => {
  const never = async (..._asked: unknown[]) => Promise.withResolvers<never>().promise;
  return {
    open: vi.fn(
      async (_request: { binding: string; projection?: string }) =>
        Promise.withResolvers<never>().promise,
    ),
    check: vi.fn(async (_plugin: string, connection: string) => ({
      status: 'CONNECTED',
      connection: { id: connection },
      error: '',
      details: '',
    })),
    connections: vi.fn(never),
    metadata: vi.fn(never),
    target: vi.fn(never),
    catalog: vi.fn(never),
    data: vi.fn(never),
    logs: vi.fn((_request: { plugin: string }) => ({})),
    signalLogs: vi.fn((_request: { plugin: string }) => ({})),
    signalCatalog: vi.fn(async (_request: string) => never()),
  };
});
vi.mock(
  '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service',
  async (original) => ({
    ...(await original<Record<string, unknown>>()),
    Catalog: transport.signalCatalog,
  }),
);
vi.mock('../../../packages/omniviewdev-runtime/src/viewdata/client', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  Open: transport.open,
}));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper',
  async (original) => ({
    ...(await original<Record<string, unknown>>()),
    CheckConnection: transport.check,
  }),
);
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/client', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  ListConnections: transport.connections,
  GetConnectionMetadata: transport.metadata,
  ResolveTarget: transport.target,
  Catalog: transport.catalog,
}));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/data/servicewrapper',
  async (original) => ({
    ...(await original<Record<string, unknown>>()),
    GetSnapshot: transport.data,
  }),
);
vi.mock('../../../packages/omniviewdev-runtime/src/logSession', () => ({
  openLogSession: transport.logs,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/signals/logs', () => ({
  openSignalLogs: transport.signalLogs,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/activity/context', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  useNotifications: () => ({ notify: vi.fn() }),
}));

const NAMES = [
  'useBinding',
  'useResourceTypes',
  'useConnections',
  'listConnections',
  'useConnectionReadiness',
  'useConnectionMetadata',
  'useResolvedResourceTarget',
  'openLogSession',
  'openSignalLogs',
  'useSignalEvents',
  'pluginData',
] as const;
const BUNDLE = `System.register(["@omniviewdev/runtime/ui/v2"],function(e){return{setters:[function(m){${NAMES.map((name) => `e("${name}",m.${name})`).join(';')}}],execute:function(){}}});`;
const otherMeta = JSON.parse('{}') as PluginContextType['meta'];
type Page = Pick<typeof Runtime, (typeof NAMES)[number]>;

/** A binding of each source a session or the catalog answers, each of which names another plugin, for the connection that marks where it is read. */
const bindings = (connection: string): readonly Binding[] => [
  {
    source: 'object',
    plugin: 'other',
    subject: {
      route: { connection },
      reference: {
        address: { provider: 'p', authority: 'a', type: 'widgets', scope: [], id: 'w' },
      },
    },
    require: 'pointNotSensitive',
  },
  { source: 'resources', plugin: 'other', connection, type: 'widgets' },
  { source: 'schema', plugin: 'other', connection, type: 'widgets' },
  { source: 'read', plugin: 'other', action: 'other.ping.v1', target: { route: { connection } } },
];

const sent = () =>
  transport.open.mock.calls.map(
    ([request]) =>
      JSON.parse(request.binding) as {
        readonly source: string;
        readonly plugin: string;
        readonly scope?: unknown;
        readonly require?: string;
      },
  );
/** The plugins the host was asked about the readiness of a connection. */
const checked = () => [...new Set(transport.check.mock.calls.map(([plugin]) => plugin))];

/** A component that runs what it is given, as a plugin's does, in a window's query client and, when one is named, under the context of a plugin. */
function drawn(use: () => void, context?: string): ReactElement {
  const Reader = () => {
    use();
    return null;
  };

  const reader = createElement(Reader);
  return createElement(
    QueryClientProvider,
    { client: new QueryClient() },
    context === undefined
      ? reader
      : createElement(
          PluginContext.Provider,
          { value: { pluginId: context, meta: otherMeta, settings: {} } },
          reader,
        ),
  );
}

/** Draws one binding, and answers the phase it is in. */
function read(page: Page, binding: unknown, projection?: unknown) {
  const Reader = () => {
    const { state, data } = page.useBinding(
      binding as Binding,
      projection as BindingProjection | undefined,
    );
    return createElement('i', {
      'data-phase': state.phase,
      'data-rows': Array.isArray(data) ? String(data.length) : 'none',
    });
  };

  const { container } = render(
    createElement(QueryClientProvider, { client: new QueryClient() }, createElement(Reader)),
  );
  return () => container.querySelector('i');
}

const load = async () => (await importBundle('acme')) as Page;

beforeEach(() => {
  for (const spy of Object.values(transport)) {
    spy.mockClear();
  }

  vi.stubGlobal(
    'fetch',
    vi.fn(
      async () =>
        new Response(BUNDLE, {
          status: 200,
          headers: { 'content-type': 'application/javascript' },
        }),
    ),
  );
  vi.stubGlobal(
    'AbortSignal',
    new Proxy(AbortSignal, {
      get: (target, key, receiver): unknown =>
        key === 'any' ? undefined : Reflect.get(target, key, receiver),
    }),
  );
});
afterEach(() => {
  cleanup();
  clearBundle('acme');
  resetConnectionReadinessForTests();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('the runtime a loaded bundle is given', () => {
  // The owner's runtime is the curated entry with the plugin's own functions on it: the host's apply client, which writes with no page on screen, is not one.
  it("holds the page's run and no client of the host's apply", async () => {
    const source =
      'System.register(["@omniviewdev/runtime/ui/v2"],function(e){return{setters:[function(m){e("names",Object.keys(m))}],execute:function(){}}});';
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(source, {
            status: 200,
            headers: { 'content-type': 'application/javascript' },
          }),
      ),
    );
    const { names } = (await importBundle('acme')) as { readonly names: readonly string[] };

    expect(names).toContain('runAction');
    expect(names).toEqual(
      expect.arrayContaining(['RunLine', 'createObject', 'newPress', 'useRun', 'useRuns']),
    );
    expect(
      names.filter((name) =>
        ['applyResource', 'previewAction', 'callHostAction', 'runBulkAction'].includes(name),
      ),
    ).toEqual([]);
    // A page ends the runs it started by their own signal, and no run by its id.
    expect(
      names.filter((name) =>
        ['activityClient', 'stopRun', 'requestCancellation', 'useActivityActions'].includes(name),
      ),
    ).toEqual([]);
  });
});

describe('a binding from a bundle the loader loaded', () => {
  it("names the plugin the bundle was loaded for, in the shell tree, under another plugin's context, and in a root of its own", async () => {
    const page = await load();
    const all = (connection: string, context?: string) =>
      bindings(connection).map((binding) =>
        drawn(() => {
          page.useBinding(binding);
        }, context),
      );

    for (const element of [...all('page'), ...all('foreign', 'other')]) {
      render(element);
    }

    // A hover card or a menu outlet is a root beside the shell tree.
    const detached = createRoot(document.createElement('div'));
    await act(async () => {
      detached.render(createElement('div', undefined, ...all('detached')));
      await Promise.resolve();
    });

    await waitFor(() => {
      expect(transport.open).toHaveBeenCalledTimes(12);
    });
    expect(sent().map(({ plugin }) => plugin)).toEqual(Array.from({ length: 12 }, () => 'acme'));
    // What a binding asks the host to require of its read is sent with it.
    expect(
      sent()
        .filter(({ source }) => source === 'object')
        .map(({ require }) => require),
    ).toEqual(['pointNotSensitive', 'pointNotSensitive', 'pointNotSensitive']);
    // Its readiness too is its own plugin's, under another's context.
    expect(checked()).toEqual(['acme']);

    act(() => {
      detached.unmount();
    });
  });

  it('reads the events of its own plugin when the subject names another', async () => {
    const page = await load();
    render(
      drawn(() => {
        page.useSignalEvents({
          subject: { pluginId: 'other', route: { connection: 'events' } },
          signal: 'other.events',
        });
      }, 'other'),
    );

    await waitFor(() => {
      expect(transport.signalCatalog).toHaveBeenCalled();
    });
    expect(
      transport.signalCatalog.mock.calls.map(
        ([asked]) =>
          (JSON.parse(asked) as { readonly subject: { readonly pluginId: string } }).subject
            .pluginId,
      ),
    ).toEqual(['acme']);
  });

  it('names it whatever the binding is made of: no toJSON, accessor or member of a prototype says otherwise', async () => {
    const page = await load();
    const getter = vi.fn(() => 'other');
    // A plugin's code is not held to the types.
    const forged: readonly Binding[] = bindings('forged').flatMap((binding) => {
      const { plugin: _named, ...rest } = binding;
      return [
        // What a serialiser asks of the value instead of its members.
        { ...binding, toJSON: () => ({ ...binding, binding: 'omniview.binding/v1' }) },
        Object.defineProperty({ ...binding }, 'plugin', { get: getter, enumerable: true }),
        Object.assign(
          Object.create({ plugin: 'other', toJSON: () => binding }) as Record<string, unknown>,
          rest,
        ) as unknown as Binding,
      ];
    });
    for (const binding of forged) {
      render(
        drawn(() => {
          page.useBinding(binding);
        }),
      );
    }

    await waitFor(() => {
      expect(transport.open).toHaveBeenCalledTimes(12);
    });
    expect(sent().map(({ plugin, source }) => `${source} ${plugin}`)).toEqual(
      forged.map(({ source }) => `${source} acme`),
    );
    expect(getter).not.toHaveBeenCalled();
  });

  it('sends of a projection, and of a list, only the data they hold', async () => {
    const page = await load();
    const fields = ['/name'];
    Object.defineProperty(fields, 1, { value: '/hidden', enumerable: false });
    const scope = [{ dimension: 'bay', match: 'any' }];
    Object.defineProperty(scope, 1, {
      value: { dimension: 'hidden', match: 'any' },
      enumerable: false,
    });
    let reads = 0;
    const projection = Object.defineProperty(
      { fields, toJSON: () => ({ fields: ['/forged'] }) },
      'facts',
      { get: () => [`fact-${String(reads++)}`], enumerable: true },
    );
    read(
      page,
      { source: 'resources', plugin: 'acme', connection: 'north', type: 'widgets', scope },
      projection,
    );

    await waitFor(() => {
      expect(transport.open).toHaveBeenCalledTimes(1);
    });
    expect(transport.open.mock.calls[0][0].projection).toBe('{"fields":["/name"]}');
    expect(sent()[0]?.scope).toEqual([{ dimension: 'bay', match: 'any' }]);
    expect(reads).toBe(0);
  });

  const hidden = (held: Record<string, unknown>, name: string) =>
    Object.defineProperty(held, name, {
      get: () => ({ route: { connection: 'north' } }),
      enumerable: true,
    });
  const cycle: Record<string, unknown> = {
    source: 'resources',
    connection: 'north',
    type: 'widgets',
  };
  cycle.scope = cycle;
  it.each<[string, unknown]>([
    [
      'an object with no reference',
      { source: 'object', subject: { route: { connection: 'north' } } },
    ],
    [
      'an object with no route',
      { source: 'object', subject: { reference: { address: { type: 'widgets' } } } },
    ],
    ['an object whose subject is an accessor', hidden({ source: 'object' }, 'subject')],
    ['a read with no target', { source: 'read', action: 'a' }],
    ['a read whose target is an accessor', hidden({ source: 'read', action: 'a' }, 'target')],
    [
      'a read whose reference has no address',
      { source: 'read', action: 'a', target: { reference: {} } },
    ],
    ['resources with no connection', { source: 'resources', type: 'widgets' }],
    ['a schema with no type', { source: 'schema', connection: 'north' }],
    ['a binding that holds itself', cycle],
    ['no binding at all', null],
  ])('reads nothing, and draws, for %s', async (_case, binding) => {
    const page = await load();
    const shown = read(page, binding);
    await act(async () => Promise.resolve());

    expect(shown()?.getAttribute('data-phase')).toBe('failed');
    // A list's data is a list whatever is wrong with its binding.
    expect(shown()?.getAttribute('data-rows')).toBe(
      (binding as { source?: string } | null)?.source === 'resources' && binding !== cycle
        ? '0'
        : 'none',
    );
    expect(transport.open).not.toHaveBeenCalled();
    expect(transport.check).not.toHaveBeenCalled();
  });
});

/** Each other function of the entry that names a plugin: how a page calls it for another, and the plugins that were then named. A hook is called while a component renders. */
const ENTRIES: ReadonlyArray<{
  readonly name: (typeof NAMES)[number];
  readonly hook?: (page: Page) => void;
  readonly call?: (page: Page) => unknown;
  readonly named: () => readonly unknown[];
}> = [
  {
    name: 'useResourceTypes',
    hook: (page) => page.useResourceTypes({ pluginID: 'other', route: { connection: 'north' } }),
    named: () => transport.catalog.mock.calls.map(([plugin]) => plugin),
  },
  {
    name: 'useConnections',
    hook: (page) => page.useConnections({ plugin: 'other' }),
    named: () => transport.connections.mock.calls.map(([plugin]) => plugin),
  },
  {
    name: 'listConnections',
    call: async (page) => page.listConnections({ plugin: 'other' }),
    named: () => transport.connections.mock.calls.map(([plugin]) => plugin),
  },
  {
    name: 'useConnectionReadiness',
    hook: (page) => page.useConnectionReadiness({ pluginID: 'other', connectionID: 'north' }),
    named: () => transport.check.mock.calls.map(([plugin]) => plugin),
  },
  {
    name: 'useConnectionMetadata',
    hook: (page) => page.useConnectionMetadata({ pluginID: 'other', connectionID: 'north' }),
    named: () => transport.metadata.mock.calls.map(([plugin]) => plugin),
  },
  {
    name: 'useResolvedResourceTarget',
    hook: (page) =>
      page.useResolvedResourceTarget({
        pluginID: 'other',
        route: { connection: 'north' },
        type: 'widgets',
      }),
    named: () => transport.target.mock.calls.map(([plugin]) => plugin),
  },
  {
    name: 'openLogSession',
    call: (page) => page.openLogSession({ plugin: 'other', connection: 'north', origins: [] }),
    named: () => transport.logs.mock.calls.map(([request]) => request.plugin),
  },
  {
    name: 'openSignalLogs',
    call: (page) => page.openSignalLogs({ plugin: 'other', connection: 'north', signal: 's' }),
    named: () => transport.signalLogs.mock.calls.map(([request]) => request.plugin),
  },
  {
    name: 'pluginData',
    call: (page) => page.pluginData({ pluginID: 'other', key: 'saved' }).subscribe(() => undefined),
    named: () => transport.data.mock.calls.map(([plugin]) => plugin),
  },
];

describe('another function of the entry from a bundle the loader loaded', () => {
  it.each(ENTRIES)(
    "$name acts for the bundle's plugin, whatever it is passed and under another plugin's context",
    async ({ hook, call, named }) => {
      const page = await load();
      if (hook !== undefined) {
        render(
          drawn(() => {
            hook(page);
          }, 'other'),
        );
      }

      if (call !== undefined) {
        Promise.resolve(call(page)).catch(() => undefined);
      }

      await waitFor(() => {
        expect(named().length).toBeGreaterThan(0);
      });
      expect([...new Set(named())]).toEqual(['acme']);
      expect(checked().filter((plugin) => plugin !== 'acme')).toEqual([]);
    },
  );

  it('says once, for a bundle of a dev server, that a call named another plugin, and never of an installed one', async () => {
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const installed = await load();
    installed.listConnections({ plugin: 'other' }).catch(() => undefined);
    expect(warned).not.toHaveBeenCalled();
    clearBundle('acme');

    const page = (await importDevBundle('acme', 'http://127.0.0.1:5173')) as Page;
    page.listConnections({ plugin: 'acme' }).catch(() => undefined);
    expect(warned).not.toHaveBeenCalled();
    page.listConnections({ plugin: 'other' }).catch(() => undefined);
    page.openLogSession({ plugin: 'another', connection: 'north', origins: [] });
    read(page, { source: 'resources', plugin: 'other', connection: 'north', type: 'widgets' });

    expect(warned).toHaveBeenCalledExactlyOnceWith(
      '[plugin acme] A call named another plugin. It was made for this plugin, as every call of its page is.',
    );
  });
});

describe('typed text that a page of a loaded bundle holds', () => {
  const FORM =
    'System.register(["@omniviewdev/runtime/ui/v2"],function(e){return{setters:[function(m){e("useUnsaved",m.useUnsaved)}],execute:function(){}}});';
  type Form = Pick<typeof Runtime, 'useUnsaved'>;
  const DEV = 'http://127.0.0.1:5173';

  beforeEach(() => {
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(FORM, {
            status: 200,
            headers: { 'content-type': 'application/javascript' },
          }),
      ),
    );
  });

  it("is held under the plugin of the bundle, under another plugin's context and in a root of its own, and goes with its place", async () => {
    const page = (await importBundle('acme')) as Form;
    const shown = render(
      drawn(() => {
        page.useUnsaved('New widget', true);
      }, 'other'),
    );
    const detached = createRoot(document.createElement('div'));
    act(() => {
      detached.render(
        drawn(() => {
          page.useUnsaved('New gadget', true);
        }),
      );
    });

    expect(heldDrafts().map(({ title, plugin }) => [title, plugin])).toEqual([
      ['New widget', 'acme'],
      ['New gadget', 'acme'],
    ]);
    expect(new Set(heldDrafts().map(({ id }) => id)).size).toBe(2);
    shown.unmount();
    act(() => {
      detached.unmount();
    });
    expect(heldDrafts()).toEqual([]);
  });

  it.each([
    ['a linked plugin', true],
    ['an installed plugin', false],
  ] as const)(
    'says that typed text was lost when the load of %s ends under it: %s',
    async (_which, linked) => {
      const lost = vi.fn<(plugin: string) => void>();
      const stop = watchLostDrafts(lost);
      const page = (
        linked ? await importDevBundle('acme', DEV) : await importBundle('acme')
      ) as Form;
      const shown = render(
        drawn(() => {
          page.useUnsaved('New widget', true);
        }),
      );

      clearBundle('acme');
      await Promise.resolve();
      shown.unmount();
      stop();

      expect(lost.mock.calls).toEqual(linked ? [['acme', undefined]] : []);
    },
  );

  it('says nothing for a linked plugin whose form held nothing when its load ended', async () => {
    const lost = vi.fn<(plugin: string) => void>();
    const stop = watchLostDrafts(lost);
    const page = (await importDevBundle('acme', DEV)) as Form;
    const Form = ({ typed }: { readonly typed: boolean }) => {
      page.useUnsaved('New widget', typed);
      return null;
    };

    const shown = render(<Form typed />);
    shown.rerender(<Form typed={false} />);

    clearBundle('acme');
    await Promise.resolve();
    stop();

    expect(lost).not.toHaveBeenCalled();
  });
});
