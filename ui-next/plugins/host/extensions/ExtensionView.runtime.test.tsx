import { PluginContext, type PluginContextType } from '@omniviewdev/runtime';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import * as shared from '@omniviewdev/runtime/ui/v2';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { type ReactElement, type ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ActivityActionsContext } from '../../../../packages/omniviewdev-runtime/src/activity/context';
import { heldDrafts, reportDrafts, watchLostDrafts } from '../../../shell/core/drafts';
import type { LentPage } from '../../../../packages/omniviewdev-runtime/src/viewdata/lentReader';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import { ExtensionAuthorityContext } from './extensionAuthorityContext';
import type { CommandHost } from './extensionCommand';
import { runExtensionCommand } from './extensionCommandRun';
import { evaluateExtensionFeature } from './extensionFeature';
import { ExtensionView } from './ExtensionView';

// A contribution's view imports `@omniviewdev/runtime/ui/v2` (A29): what it is linked to, what it reads, and what ends it. Only the lowest transport is replaced (`@wailsio/runtime`'s `Call` and `Events.On`, which the test reads as the host would be asked, and the reading of a role
// module): the loader, the copy, the authority, React, React Query and the runtime's REAL hooks and functions are the host's own, so what a call is addressed to is read from the wire and not from a spy.
type WireCall = { readonly method: string; readonly args: readonly unknown[] };
const wire = await vi.hoisted(async () => {
  const { readFileSync } = await import('node:fs');
  const path = await import('node:path');
  // The generated bindings call by id: the names of the methods the page can ask are read from them.
  const ids = new Map<number, string>();
  for (const [service, prefix] of [
    ['plugin/resource/servicewrapper', ''],
    ['plugin/metric/servicewrapper', ''],
    ['signals/desktop/service', 'signals.'],
  ] as const) {
    const text = readFileSync(
      path.resolve(
        process.cwd(),
        `packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/${service}.ts`,
      ),
      'utf8',
    );
    for (const [, name, id] of text.matchAll(
      /export function (\w+)\([^)]*\)[^{]*\{\s*return \$Call\.ByID\((\d+)/g,
    )) {
      ids.set(Number(id), `${prefix}${String(name)}`);
    }
  }

  return {
    ids,
    calls: [] as WireCall[],
    events: [] as string[],
    failing: new Set<string>(),
    read: vi.fn(),
  };
});
const answer = (method: string, args: readonly unknown[]): unknown => {
  switch (method) {
    case 'ListConnections':
      return [{ id: 'tarn', name: 'tarn' }];
    case 'CheckConnection':
    case 'StartConnection':
      return {
        status: 'CONNECTED',
        connection: { id: args[1], name: String(args[1]) },
        error: '',
        details: '',
      };
    case 'GetConnectionMetadata':
    case 'RefreshConnectionMetadata':
      return {
        pluginID: args[0],
        connectionID: args[1],
        supported: false,
        transportAvailable: true,
        registrationID: 'r',
        revision: '1',
      };
    case 'Catalog':
      return { catalog: { types: [] } };
    case 'Open':
      return { viewId: 'view', mode: 'snapshot', pullCursor: 'cursor', target: {} };
    case 'GetSupportedResources':
      return [];
    case 'Enumerate':
    case 'NativeQuery':
      return { records: [], sourcePage: {} };
    case 'signals.OpenLog':
      return { key: '' };
    case 'signals.Catalog':
      return { signals: [], failures: [] };
    default:
      return {};
  }
};

/* oxlint-disable conventions/naming-convention */
/* oxlint-disable typescript/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away; and `ByID` and `ByName` are Wails' names */
const settle = (method: string, args: readonly unknown[]) =>
  Object.assign(
    wire.failing.has(method)
      ? Promise.reject(new Error('The backend said no.'))
      : Promise.resolve(answer(method, args)),
    { cancel: async () => Promise.resolve() },
  );

vi.mock('@omniviewdev/runtime/api', async (load) => {
  const api = await load<typeof RuntimeApi>();
  return { ...api, PluginManager: { ...api.PluginManager, ReadExtensionAsset: wire.read } };
});
vi.mock('@wailsio/runtime', async (importOriginal) => {
  const actual = await importOriginal<Record<string, unknown>>();
  const asked = (method: string, args: unknown[]) => {
    wire.calls.push({ method, args });
    return settle(method, args);
  };

  return {
    ...actual,
    Call: {
      ...(actual.Call as Record<string, unknown>),
      ByID: (id: number, ...args: unknown[]) => asked(wire.ids.get(id) ?? `id:${String(id)}`, args),
      ByName: (name: string, ...args: unknown[]) =>
        asked(name.slice(name.lastIndexOf('.') + 1), args),
    },
    Events: {
      ...(actual.Events as Record<string, unknown>),
      On: (name: string) => {
        wire.events.push(name);
        return () => undefined;
      },
    },
  };
});
/* oxlint-enable conventions/naming-convention */
/* oxlint-enable typescript/promise-function-async */

const OWNER = 'workspace';
const PEER = 'peer';
const RUNTIME = '@omniviewdev/runtime/ui/v2';
const point = 'workspace/sidebar';
const protocol = { kind: 'view', protocol: 'workspace/panel@1', fields: {} } as const;
const ownerSource: ExtensionSource = {
  id: OWNER,
  generation: 'owner-1',
  ordinaryReady: true,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: OWNER,
    points: [
      {
        ...protocol,
        id: 'sidebar',
        label: 'Tools',
        placement: 'sidebar',
        contract: { package: '@test/points', version: '1.0.0', export: 'sidebar' },
      },
    ],
    offers: [],
    bindings: [],
  }),
};
const peerSource = (
  extra: Partial<ExtensionSource> = {},
  generation = 'peer-1',
): ExtensionSource => ({
  id: PEER,
  generation,
  ordinaryReady: false,
  ...extra,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: PEER,
    points: [],
    offers: ['panel', 'sibling'].map((id) => ({ ...protocol, id, label: 'Panel', requests: [] })),
    bindings: ['panel', 'sibling'].map((offer) => ({ offer, target: point })),
  }),
});

/** What a module's top level and its components leave for the test to read: the copies they were linked to, what they opened and what ran. */
const seen: unknown[] = [];
type Copy = Readonly<Record<string, (...args: unknown[]) => unknown>>;
type Kept = {
  readonly rt: Copy;
  readonly connect: () => unknown;
  readonly retry: () => unknown;
  readonly refetch: () => unknown;
};

/** The text of a views module that imports `imports` and binds each, in order, to the variable of `names`; `top` runs when the module does and `body` is the body of its one component. */
function views(
  imports: readonly string[],
  names: readonly string[],
  body: string,
  top = '',
): string {
  return `System.register(${JSON.stringify(imports)}, function (publish) {
    var ${names.join(', ')};
    return { setters: [${names.map((name) => `function (m) { ${name} = m; }`).join(', ')}], execute: function () {
      ${top}
      publish({ panel: Panel, sibling: Panel });
      function Panel() { ${body} }
    } };
  });`;
}

/** A views module that draws with `jsx` and reads through `rt`, the entry as the contributor was given it. */
const draw = (body: string, top = '') =>
  views(
    ['react/jsx-runtime', RUNTIME],
    ['runtime_jsx', 'rt'],
    `var jsx = runtime_jsx.jsx; ${body}`,
    top,
  );

function cancellable<T>(value: T): PromiseLike<T> & { readonly cancel: () => Promise<void> } {
  return Object.assign(Promise.resolve(value), { cancel: vi.fn(async () => undefined) });
}

async function host(contributor: ExtensionSource = peerSource(), page?: LentPage) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([ownerSource, contributor]);
  const placement = authority.setPlacement(
    {},
    {
      owner: OWNER,
      point,
      placement: 'sidebar',
      ready: true,
      visible: true,
      subject: 'private-subject',
      connection: 'private-connection',
      visit: {},
      context: {},
    },
  )!;
  const frame = (around: (children: ReactElement) => ReactElement = (children) => children) =>
    around(
      <ExtensionAuthorityContext.Provider value={authority}>
        <ExtensionView
          surface="sidebar"
          placement={placement}
          binding={authority.point(point).find((row) => row.declaration.id === 'panel')}
          page={page && JSON.stringify(page)}
        />
      </ExtensionAuthorityContext.Provider>,
    );
  return { authority, frame };
}

const recordOf = (authority: ExtensionAuthority, key: string) =>
  authority.diagnostics.getSnapshot().records.get(key);
/** The calls that name nothing, or what they act on by its own ID, which is not a plugin's: a log session, a metric observation after it is open, and a view of a binding after it is open. */
const BY_ID: readonly string[] = [
  'signals.Close',
  'signals.ListSessions',
  'AttachMetricsObservation',
  'RefreshMetricsObservation',
  'CloseMetricsObservation',
  'Sync',
  'Refresh',
  'Close',
  'Visible',
  'Pull',
];
/** The plugin a call is addressed to: the first argument of a resource call, the owner that a metric request names, the one of the subject that a signals request, which is text, names. */
const addresseeOf = ({ method, args: [first] }: WireCall): unknown => {
  if (method.startsWith('signals.')) {
    return (JSON.parse(String(first)) as { subject?: { pluginId?: unknown } }).subject?.pluginId;
  }

  const request =
    typeof first === 'object' && first !== null
      ? (first as {
          owner_plugin_id?: unknown;
          spec?: { owner_plugin_id?: unknown };
          binding?: unknown;
        })
      : undefined;
  // The call that opens a view of a binding names its plugin in the binding, which it carries as text.
  if (typeof request?.binding === 'string') {
    const binding: unknown = JSON.parse(request.binding);
    return typeof binding === 'object' && binding !== null && 'plugin' in binding
      ? binding.plugin
      : undefined;
  }

  return request === undefined ? first : (request.owner_plugin_id ?? request.spec?.owner_plugin_id);
};

/** The plugins that the calls were addressed to. */
const addressed = () => [
  ...new Set(wire.calls.filter((call) => !BY_ID.includes(call.method)).map(addresseeOf)),
];
/** The methods whose arguments say `text` anywhere. */
const mentions = (text: string) =>
  wire.calls
    .filter((call) =>
      JSON.stringify(call.args, (_key, value: unknown) =>
        typeof value === 'bigint' ? String(value) : value,
      ).includes(text),
    )
    .map((call) => call.method);

/** What the window's activity centre was told. */
const notify = vi.fn(async (_options: unknown) => Promise.resolve(undefined));

beforeEach(() => {
  seen.length = 0;
  wire.calls.length = 0;
  wire.events.length = 0;
  wire.failing.clear();
  wire.read.mockReset();
  notify.mockClear();
  vi.stubGlobal('__seen', seen);
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  vi.spyOn(console, 'log').mockImplementation(() => undefined);
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

/** What a window gives a hook of the entry: its query cache, and the activity provider that `useConnections` reports its failures to. */
const withProviders = (client: QueryClient) => (children: ReactElement) => (
  <QueryClientProvider client={client}>
    <ActivityActionsContext.Provider value={{ notify }}>{children}</ActivityActionsContext.Provider>
  </QueryClientProvider>
);
const ownerContext: PluginContextType = {
  pluginId: OWNER,
  // oxlint-disable-next-line typescript/consistent-type-assertions -- the context is only read for its plugin ID, so its meta is never built
  meta: { name: 'Owner' } as PluginContextType['meta'],
  settings: {},
};
const WITHDRAWN = 'Its load was withdrawn, so it can read nothing more.';

describe('the runtime entry a contributor’s view imports', () => {
  it('addresses every call of every forced export to the contributor, whether it names the owner (in either spelling) or no plugin, and under an owner’s plugin context', async () => {
    wire.read.mockReturnValue(
      cancellable(
        draw(`
      var named = { plugin: '${OWNER}', pluginID: '${OWNER}' }; var route = { connection: 'owner-connection' };
      rt.useConnectionReadiness({ ...named, connectionID: 'owner-connection' });
      rt.useConnectionReadiness({ connectionID: 'another-connection' });
      rt.useConnections(named);
      rt.useConnectionMetadata({ ...named, connectionID: 'owner-connection' });
      rt.useResourceTypes({ ...named, route: route });
      rt.useResolvedResourceTarget({ pluginID: '${OWNER}', route: route, type: 'thing' });
      rt.useBinding({ source: 'resources', plugin: '${OWNER}', connection: 'owner-connection', type: 'thing' });
      rt.useBinding({ source: 'resources', connection: 'another-connection', type: 'thing' });
      if (__seen.length === 0) __seen.push(rt.openSignalLogs({ ...named, connection: 'owner-connection', signal: 's' }));
      return jsx('p', { children: 'matrix' });`),
      ),
    );
    const h = await host();
    render(
      h.frame((children) =>
        withProviders(new QueryClient())(
          <PluginContext.Provider value={ownerContext}>{children}</PluginContext.Provider>,
        ),
      ),
    );
    expect(await screen.findByText('matrix')).toBeVisible();
    await waitFor(() => {
      expect(wire.calls.map((call) => call.method)).toEqual(
        expect.arrayContaining([
          'CheckConnection',
          'ListConnections',
          'Catalog',
          'ResolveTarget',
          'Open',
          'GetConnectionMetadata',
          'signals.OpenLog',
          'signals.Catalog',
        ]),
      );
    });
    expect(addressed()).toEqual([PEER]);
    expect(mentions(OWNER)).toEqual([]);
    expect(wire.events.filter((name) => name.startsWith(`${OWNER}/`))).toEqual([]);
    expect(notify).not.toHaveBeenCalled();
  });

  it('reads the contributor’s own data through the window’s one query cache, and leaves what the owner has there as it was', async () => {
    wire.read.mockReturnValue(
      cancellable(
        draw(
          `var listed = rt.useConnections({ plugin: '${OWNER}' }); return jsx("p", { children: (listed.connections.data || []).map(function (c) { return c.name; }).join(",") });`,
        ),
      ),
    );
    const client = new QueryClient();
    const cached = [{ id: 'owner-connection', name: 'the owner’s own cached connection' }];
    client.setQueryData([OWNER, 'connection', 'list'], cached);
    render((await host()).frame(withProviders(client)));
    expect(await screen.findByText('tarn')).toBeVisible();
    expect(screen.queryByText(/owner/)).toBeNull();
    expect(client.getQueryData([OWNER, 'connection', 'list'])).toBe(cached);
  });

  it('refuses a function a hook handed back, and every hook of the copy, once its load is withdrawn, and hands back the same function for as long as its original is', async () => {
    wire.read.mockReturnValue(
      cancellable(
        draw(`
      var readiness = rt.useConnectionReadiness({ connectionID: 'tarn' }); var listed = rt.useConnections({});
      __seen.push({ rt: rt, connect: readiness.connect, retry: readiness.retry, refetch: listed.connections.refetch });
      return jsx('p', { children: 'kept' });`),
      ),
    );
    const h = await host();
    render(h.frame(withProviders(new QueryClient())));
    await screen.findByText('kept');
    await waitFor(() => {
      expect(wire.calls.some((call) => call.method === 'CheckConnection')).toBe(true);
    });
    const kept = seen as Kept[];
    for (const name of ['connect', 'retry', 'refetch'] as const) {
      expect(new Set(kept.map((each) => each[name])).size, `the ${name} of every render`).toBe(1);
    }

    const last = kept.at(-1)!;
    wire.calls.length = 0;
    await act(async () => {
      await last.retry();
    });
    expect(wire.calls.map((call) => [call.method, call.args[0]])).toEqual([
      ['CheckConnection', PEER],
    ]); // The twin does what its original does while the load stands.
    const counts = h.authority.backendCalls(PEER)!;
    await act(async () => {
      await h.authority.replaceSources([ownerSource, peerSource({}, 'peer-2')]);
    });
    wire.calls.length = 0;
    const refused = counts.failed;
    for (const [name, call] of [
      ['connect', last.connect],
      ['retry', last.retry],
      ['refetch', last.refetch],
      ['useConnections', () => last.rt.useConnections({})],
    ] as const) {
      expect(call, name).toThrow(WITHDRAWN);
    }

    expect(wire.calls).toEqual([]);
    expect([counts.failed - refused, counts.last?.call]).toEqual([4, 'useConnections']);
  });

  it('closes every log session with its load and gives each load a copy of its own, across eight reloads', async () => {
    wire.read.mockReturnValue(
      cancellable(
        draw(`
      __seen.push(rt);
      if (!__opened[__generation]) __opened[__generation] = [rt.openSignalLogs({ plugin: '${OWNER}', connection: 'tarn', signal: 's' })];
      return jsx('p', { children: 'cycle ' + __generation });`),
      ),
    );
    vi.stubGlobal('__opened', {});
    const client = new QueryClient();
    const h = await host();
    render(h.frame(withProviders(client)));
    const cycles = 8;
    for (let cycle = 0; cycle < cycles; cycle++) {
      vi.stubGlobal('__generation', cycle);
      if (cycle > 0) {
        await act(async () => {
          await h.authority.replaceSources([
            ownerSource,
            peerSource({}, `peer-${String(cycle + 1)}`),
          ]);
        });
        cleanup();
        render(h.frame(withProviders(client)));
      }

      await screen.findByText(`cycle ${String(cycle)}`);
    }

    await act(async () => {
      await h.authority.replaceSources([ownerSource]);
    });
    await waitFor(() => {
      expect(wire.calls.filter((call) => call.method === 'signals.Close')).toHaveLength(cycles);
    });
    expect(wire.calls.filter((call) => call.method === 'signals.OpenLog')).toHaveLength(cycles);
    expect(new Set(seen).size).toBe(cycles);
    expect(addressed()).toEqual([PEER]);
  });

  it('counts what the contributor asks of its runtime, and tells the activity centre of a read that failed under the contributor’s name', async () => {
    wire.failing.add('ListConnections');
    wire.read.mockReturnValue(
      cancellable(
        draw(
          'var listed = rt.useConnections({}); return jsx("p", { children: "listed " + (listed.connections.data || []).length });',
        ),
      ),
    );
    const h = await host(peerSource({ name: 'Peer' }));
    render(h.frame(withProviders(new QueryClient())));
    expect(await screen.findByText('listed 0')).toBeVisible(); // The hook turns the failure into an empty list.
    await waitFor(() => {
      expect(notify).toHaveBeenCalled();
    });
    expect(notify.mock.calls[0]).toMatchObject([
      { title: 'Failed to load connections', severity: 'error' },
      PEER,
    ]);
    const counts = h.authority.backendCalls(PEER)!;
    expect([counts.failed, counts.calls > 0, counts.last?.call, typeof counts.last?.at]).toEqual([
      1,
      true,
      'useConnections',
      'number',
    ]);
    expect(h.authority.backendCalls(OWNER)).toEqual({ calls: 0, failed: 0 });
  });

  it('is never the entry the owners’ pages share, by any name its module gives it', async () => {
    wire.read.mockReturnValue(
      cancellable(
        draw(
          'return jsx("p", { children: "seen" });',
          '__seen.push(rt, rt.useConnections, rt.openSignalLogs, rt.extensionRootOf);',
        ),
      ),
    );
    render((await host()).frame());
    await screen.findByText('seen');
    const [copy, useConnections, openSignalLogs, extensionRootOf] = seen;
    expect(copy).not.toBe(shared);
    expect(useConnections).not.toBe(shared.useConnections);
    expect(openSignalLogs).not.toBe(shared.openSignalLogs);
    expect(extensionRootOf).toBeUndefined();
  });

  it.each([
    ['the barrel of the runtime', ['@omniviewdev/runtime']],
    ['the entry as the registry of the owners’ pages names it', [`shared://${RUNTIME}`]],
    ['the entry twice', [RUNTIME, RUNTIME]],
  ])('refuses a module that imports %s, before any code of it runs', async (_what, imports) => {
    wire.read.mockReturnValue(
      cancellable(
        views(
          imports,
          imports.map((_name, i) => `m${String(i)}`),
          'return null;',
          '__seen.push("ran");',
        ),
      ),
    );
    const h = await host();
    render(h.frame());
    expect(await screen.findByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(recordOf(h.authority, `${point}|peer/panel`)?.failure?.sentence).toBe(
      'peer › Panel failed in workspace: Its views module is not valid.',
    );
    expect(seen).toEqual([]);
  });

  it('cannot be reached through the registry: the module’s `System` is the one that registers it, and it is handed no context to import with', async () => {
    const reach = vi.fn();
    vi.stubGlobal('System', { import: reach, get: reach });
    wire.read.mockReturnValue(
      cancellable(`System.register(['react/jsx-runtime'], function (publish, context) { var jsx; return {
      setters: [function (m) { jsx = m; }], execute: function () { publish({ panel: Panel, sibling: Panel }); function Panel() { return jsx.jsx('p', {children: [typeof System.import, typeof System.get, typeof context].join()}); } } }; });`),
    );
    render((await host()).frame());
    expect(await screen.findByText('undefined,undefined,undefined')).toBeVisible();
    expect(reach).not.toHaveBeenCalled();
  });

  it('says that a plugin with no backend has none, in the diagnostics of the contribution that asked, asks nothing of the host and counts the refusal', async () => {
    wire.read.mockReturnValue(
      cancellable(draw('rt.useConnections({}); return jsx("p", { children: "read" });')),
    );
    const h = await host(peerSource({ backend: false }));
    render(h.frame(withProviders(new QueryClient())));
    const sentence =
      'peer › Panel failed in workspace: It has no backend, so it has no data to read.';
    expect(await screen.findByText(sentence)).toBeVisible();
    expect(recordOf(h.authority, `${point}|peer/panel`)?.failure?.sentence).toBe(sentence);
    expect(wire.calls).toEqual([]);
    const counts = h.authority.backendCalls(PEER)!;
    expect(counts.calls).toBeGreaterThan(0); // A render that throws is tried again before its boundary takes it, so there is more than one call.
    expect(counts).toMatchObject({ failed: counts.calls, last: { call: 'useConnections' } });
  });
});

describe('the runtime entry a contributor’s feature imports', () => {
  const owner: ExtensionSource = {
    id: OWNER,
    generation: 'owner-1',
    ordinaryReady: true,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: OWNER,
      offers: [],
      bindings: [],
      points: [
        {
          id: 'menu',
          label: 'Actions',
          kind: 'menu',
          protocol: 'workspace/menu@1',
          fields: { fact: 'string' },
          placement: 'context-menu',
          contract: { package: '@test/points', version: '1.0.0', export: 'menu' },
        },
      ],
    }),
  };
  const peer: ExtensionSource = {
    id: PEER,
    generation: 'peer-1',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: PEER,
      points: [],
      bindings: [{ offer: 'describe', target: 'workspace/menu' }],
      offers: [
        {
          id: 'describe',
          label: 'Describe',
          kind: 'menu',
          protocol: 'workspace/menu@1',
          fields: { fact: 'string' },
          action: { kind: 'info' },
          requests: ['fact'],
        },
      ],
    }),
  };
  const features = (
    imports: readonly string[],
    body: string,
  ) => `System.register(${JSON.stringify(imports)}, function (publish) {
    var ${imports.map((_name, i) => `m${String(i)}`).join(', ') || 'unused'};
    return { setters: [${imports.map((_name, i) => `function (m) { m${String(i)} = m; }`).join(', ')}], execute: function () { publish({ describe: function () { ${body} } }); } };
  });`;

  async function describing() {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, peer]);
    const placement = authority.setPlacement(
      {},
      {
        owner: OWNER,
        point: 'workspace/menu',
        placement: 'context-menu',
        ready: true,
        visible: true,
        subject: 'object',
        connection: 'private',
        scopeKey: 'opaque',
        visit: {},
        context: { fact: 'yes' },
      },
    )!;
    return {
      authority,
      demand: () => authority.beginDemand(placement, authority.eligible(placement)[0])!,
    };
  }

  it('is the contributor’s copy too, and a feature may import that and nothing else', async () => {
    wire.read.mockReturnValueOnce(
      cancellable(
        features(
          [RUNTIME],
          'return { text: [typeof m0.extensionRootOf, typeof m0.parseAppError, typeof m0.scopeKeyOf].join(",") };',
        ),
      ),
    );
    const h = await describing();
    await expect(evaluateExtensionFeature(h.authority, h.demand())).resolves.toEqual({
      text: 'undefined,function,function',
    });
    for (const imports of [['react'], ['@omniviewdev/kit'], ['react/jsx-runtime', RUNTIME]]) {
      wire.read.mockReturnValueOnce(cancellable(features(imports, 'return { text: "ran" };')));
      const other = await describing();
      await expect(
        evaluateExtensionFeature(other.authority, other.demand()),
        imports.join(),
      ).rejects.toThrow('Feature unavailable');
      expect(recordOf(other.authority, 'workspace/menu|peer/describe')?.failure?.sentence).toBe(
        'peer › Describe failed in workspace › Actions: Its features module is not valid.',
      );
    }
  });
});

describe('the runtime entry a contributor’s command imports', () => {
  const owner: ExtensionSource = {
    id: OWNER,
    generation: 'owner-1',
    ordinaryReady: true,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: OWNER,
      offers: [],
      bindings: [],
      points: [
        {
          id: 'menu',
          label: 'Actions',
          kind: 'menu',
          protocol: 'workspace/menu@1',
          fields: { fact: 'string' },
          placement: 'context-menu',
          contract: { package: '@test/points', version: '1.0.0', export: 'menu' },
        },
      ],
    }),
  };
  const peer: ExtensionSource = {
    id: PEER,
    generation: 'peer-1',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: PEER,
      points: [],
      bindings: [{ offer: 'run', target: 'workspace/menu' }],
      offers: [
        {
          id: 'run',
          label: 'Run',
          kind: 'menu',
          protocol: 'workspace/menu@1',
          fields: { fact: 'string' },
          action: { kind: 'command' },
          requests: ['fact'],
        },
      ],
    }),
  };
  // A command that asks its own plugin's backend for its connections, naming the OWNER's plugin as it does, and answers what the backend said.
  const command = `System.register([${JSON.stringify(RUNTIME)}], function (publish) {
    var rt;
    return { setters: [function (m) { rt = m; }], execute: function () { publish({ run: async function (input) {
      var rows = await rt.listConnections({ plugin: '${OWNER}' });
      return { ok: true, message: rows.map(function (c) { return c.name; }).join(',') + ' for ' + input.fact };
    } }); } };
  });`;
  const host: CommandHost = { name: (id) => id, openPage: () => false };

  async function commanding() {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, peer]);
    const placement = authority.setPlacement(
      {},
      {
        owner: OWNER,
        point: 'workspace/menu',
        placement: 'context-menu',
        ready: true,
        visible: true,
        subject: 'object',
        connection: 'private',
        scopeKey: 'opaque',
        visit: {},
        context: { fact: 'yes' },
      },
    )!;
    return {
      authority,
      demand: () => authority.beginDemand(placement, authority.eligible(placement)[0])!,
    };
  }

  it('asks its own plugin’s backend for the connections, whichever plugin it names, and answers what the backend said', async () => {
    wire.read.mockReturnValueOnce(cancellable(command));
    const h = await commanding();
    await expect(runExtensionCommand(h.authority, h.demand(), host)).resolves.toEqual({
      ok: true,
      message: 'tarn for yes',
    });
    expect(wire.calls.map((call) => [call.method, call.args])).toEqual([
      ['ListConnections', [PEER]],
    ]);
    expect(h.authority.backendCalls(PEER)).toMatchObject({
      calls: 1,
      failed: 0,
      last: { call: 'listConnections' },
    });
  });

  it('asks the backend nothing when its load is withdrawn under it, and the run is fenced', async () => {
    // The command holds at a gate the test opens, so that it is withdrawn while it waits.
    const gate = vi.fn<() => void>();
    vi.stubGlobal('__gate', (open: () => void) => {
      gate.mockImplementation(open);
    });
    wire.read.mockReturnValueOnce(
      cancellable(
        command.replace(
          'var rows = await',
          'await new Promise(function (resolve) { __gate(resolve); }); var rows = await',
        ),
      ),
    );
    const h = await commanding();
    const running = runExtensionCommand(h.authority, h.demand(), host);
    running.catch(() => undefined);
    await vi.waitFor(() => {
      expect(gate.getMockImplementation()).toBeDefined();
    });
    await h.authority.replaceSources([owner]);
    gate();
    await expect(running).rejects.toThrow('Command unavailable');
    await new Promise((resolve) => {
      setTimeout(resolve, 0);
    }); // The code that was withdrawn goes on to ask for the connections: the copy refuses it.
    expect(wire.calls).toEqual([]);
  });
});

describe('what a contributed view reads of the plugin whose page it is on', () => {
  it('asks for the page’s resource in the page’s connection, as the owner’s data and in the contributor’s name, whoever the copy is bound to', async () => {
    const reference = {
      address: { provider: 'workspace', authority: 'a', type: 'cogs', scope: [], id: 'one' },
    };
    wire.read.mockReturnValue(
      cancellable(draw('rt.usePageObject(); return jsx("p", { children: "reads" });')),
    );
    const { frame } = await host(peerSource(), { plugin: OWNER, connection: 'tarn', reference });
    render(<QueryClientProvider client={new QueryClient()}>{frame()}</QueryClientProvider>);

    await waitFor(() => {
      expect(wire.calls.some((call) => call.method === 'Open')).toBe(true);
    });
    const [request] = wire.calls.find((call) => call.method === 'Open')!.args as [
      { binding: string; contributor?: string },
    ];
    expect(request.contributor).toBe(PEER);
    expect(JSON.parse(request.binding)).toMatchObject({
      source: 'object',
      plugin: OWNER,
      subject: { route: { connection: 'tarn' }, reference },
    });
    expect(
      wire.calls.filter((call) => call.method === 'CheckConnection').map((call) => call.args[0]),
    ).toEqual([OWNER]);
  });
});

describe('a contributed view that holds typed text', () => {
  const FORM = views(
    ['react', 'react/jsx-runtime', RUNTIME],
    ['React', 'runtime_jsx', 'rt'],
    `
    var jsx = runtime_jsx.jsx, jsxs = runtime_jsx.jsxs;
    var name = React.useState(''), broken = React.useState(false);
    rt.useUnsaved('Rename widget', name[0] !== '');
    if (broken[0]) { throw new Error('The form broke.'); }
    return jsxs('form', { children: [
      jsx('input', { 'aria-label': 'Name', value: name[0], onChange: function (event) { name[1](event.target.value); } }),
      jsx('button', { type: 'button', onClick: function () { name[1](''); }, children: 'Send' }),
      jsx('button', { type: 'button', onClick: function () { broken[1](true); }, children: 'Break' })
    ] });`,
  );
  const held = [{ id: expect.any(String), title: 'Rename widget', plugin: PEER }];
  const type = (text: string) => {
    fireEvent.change(screen.getByRole('textbox', { name: 'Name' }), { target: { value: text } });
  };

  async function open(extra: Partial<ExtensionSource> = {}) {
    wire.read.mockReturnValue(cancellable(FORM));
    const h = await host(peerSource(extra));
    const shown = render(h.frame());
    await screen.findByRole('textbox', { name: 'Name' });
    return { ...h, shown };
  }

  it("tells the host of it under the contributor's plugin and the form's title, and takes it back when it is sent or closed", async () => {
    const told = vi.fn<(drafts: readonly unknown[]) => Promise<void>>(async () => undefined);
    const report = reportDrafts(told);
    const h = await open();
    expect(heldDrafts()).toEqual([]);

    type('north');
    await report.told();
    expect(told.mock.lastCall?.[0]).toEqual(held);

    fireEvent.click(screen.getByRole('button', { name: 'Send' }));
    await report.told();
    expect(told.mock.lastCall?.[0]).toEqual([]);

    type('north');
    h.shown.unmount();
    await report.told();
    expect(told.mock.lastCall?.[0]).toEqual([]);
    report.stop();
  });

  it('holds nothing of a view that threw', async () => {
    await open();
    type('north');
    expect(heldDrafts()).toEqual(held);
    fireEvent.click(screen.getByRole('button', { name: 'Break' }));
    expect(screen.queryByRole('textbox', { name: 'Name' })).toBeNull();
    expect(heldDrafts()).toEqual([]);
  });

  it.each([
    ['is linked for development', true],
    ['is installed', false],
  ] as const)(
    'drops it when the load ends, and says so where the contributor %s',
    async (_which, dev) => {
      const lost = vi.fn<(plugin: string) => void>();
      const stop = watchLostDrafts(lost);
      const h = await open({ dev });
      type('north');

      await act(async () =>
        h.authority.replaceSources([ownerSource, peerSource({ dev }, 'peer-2')]),
      );

      await waitFor(() => {
        expect(heldDrafts()).toEqual([]);
      });
      await Promise.resolve();
      stop();
      expect(lost.mock.calls).toEqual(dev ? [[PEER, undefined]] : []);
    },
  );

  // A contributor with no pages is in no list of the window while it loads again: its name is taken from the load that held the text.
  it('says whose text was lost by the name of the load that held it, also where the plugin is gone', async () => {
    const lost = vi.fn<(plugin: string, name?: string) => void>();
    const stop = watchLostDrafts(lost);
    const h = await open({ dev: true, name: 'Peer tools' });
    type('north');

    await act(async () => h.authority.replaceSources([ownerSource]));

    await waitFor(() => {
      expect(lost.mock.calls).toEqual([[PEER, 'Peer tools']]);
    });
    stop();
  });
});
