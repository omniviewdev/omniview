// The real window with the real Credentials page over the credential service in memory, for the probe (credentials-probe.mjs): the product's own `PluginHost` (the shell, the rail, the tab model, the palette and its command "Credentials",
// the page host) around a plugin store of the four plugins of the world, a fake host for the window's connections (the real connection store reads it), and `createCredentialsPage` over the twin (`credentials-page/testing.ts`) registered in
// place of the production page (`registerHostPage`). What is invented is the host: the credential service, its events and the connections. A second HTML entry that the probe builds on its own; `vite build` of the channel never reaches it.
//
//   ?scene=filled     the world the page is drawn over: none (no plugin offers credentials), empty, locked, nokeychain, damaged, filled (entered and issued credentials, bindings, a dangling and a damaged entry, each lease state)
//   ?now=<ms>         the instant the world's leases are told from (default: now)
//   ?icons=atlas:SiX,cirrus:SiY   the `icon` of those plugins' manifests (a Simple Icons name, as a plugin.yaml writes it), and no image served for them: the window draws each by the brand the name stands for
//   ?hold=credentials:atlas   a call the service keeps until `window.__twin.release()`: `<call>` or `<call>:<plugin>`
//   ?refused=review   the connection of that key failed to start because the host refused its credential: the service lists it FAILED with the host's error (`readinessError`), as the host does
//   #/host/credentials   the address of the page: the window opens it as it opens any link (the palette's command "Credentials" is the other way, and the one a person uses)
//   #/host/blank         another page, to take the Credentials page off the screen
//
// What the page exposes to the probe: `window.__twin` (the service: `calls`, `emit`, `hold`, `release`, `pending`, `listeners`, `set`, `world`), `window.__lease(plugin, id, patch)` (moves a lease in what the service holds, and says nothing)
// and `window.__scene`.
import '@omniviewdev/kit/styles.css';
import '../../global.css';
import { type IconName, MenuHost, ThemeProvider, TooltipHost } from '@omniviewdev/kit';
import type { AppError } from '@omniviewdev/runtime/ui/v2';
import { QueryClientProvider } from '@tanstack/react-query';
import { useLayoutEffect, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import type { ConnectionsApi } from '../../plugins/host/connections';
import type { StateRecord } from '../../plugins/host/connections/api';
import { registerHostPage } from '../hostPages';
import { describePlugins, type InstalledPlugin } from '../../plugins/host/window/inventory';
import { PluginHost } from '../../plugins/host/PluginHost';
import { PluginStore, type LoaderDeps } from '../../plugins/loader/pluginStore';
import { useHashLink } from '../../plugins/host/pages/route';
import { acme, listedPlugin } from '../../plugins/testing';
import { createQueryClient } from '../../queryClient';
import { createCredentialsPage } from '../credentials-page/CredentialsPage';
import {
  createTwin,
  FILLED_CONNECTIONS,
  withLease,
  worlds,
  type Call,
} from '../credentials-page/testing';
import type { ShellAccent } from '@omniviewdev/runtime/ui/pages/v1';
import { ExtensionFactsContext } from '../plugins-page/extensionFacts';

const params = new URLSearchParams(window.location.search);
const SCENE = params.get('scene') ?? 'filled';
const scenes = worlds(Number(params.get('now') ?? Date.now()));
const scene = scenes[SCENE];
if (scene === undefined) {
  throw new Error(`?scene= must be one of ${Object.keys(scenes).join(', ')}`);
}

// A plugin that is only a backend: its manifest lists `credential` and not `ui`, so the window's plugin store has no entry for it and the rail no mark, and the image the host serves for it (the probe writes it beside the build) is read from the service's list of plugins.
const BACKEND_ONLY: Readonly<Record<string, string>> = {
  'delta-vault': '/shell/probes/vault-icon.svg',
};
// The manifest icons the address gives plugins: such a plugin has no image of its own, so that what the window draws for it is the mark of the brand its icon names.
const ICONS = new Map(
  (params.get('icons') ?? '')
    .split(',')
    .filter((entry) => entry !== '')
    .map((entry): [string, string] => [
      entry.slice(0, entry.indexOf(':')),
      entry.slice(entry.indexOf(':') + 1),
    ]),
);
const world = {
  ...scene,
  plugins: scene.plugins.map(({ iconUrl: _iconUrl, ...plugin }) => {
    const icon = ICONS.get(plugin.id);
    if (icon !== undefined) {
      return { ...plugin, icon };
    }

    return BACKEND_ONLY[plugin.id] === undefined
      ? { ...plugin, ...(_iconUrl === undefined ? {} : { iconUrl: _iconUrl }) }
      : { ...plugin, icon: 'LuLock', iconUrl: BACKEND_ONLY[plugin.id] };
  }),
};

const twin = createTwin(world);
const held = params.get('hold');
if (held !== null) {
  const [name, plugin] = held.split(':');
  twin.hold(name as Call['name'], plugin);
}

// ---------------------------------------------------------------------------------------------------------------------------
// The window: its plugin store over the plugins of the world (interfaces that load at once), and its connections over a fake host. A plugin that lists its capabilities and not `ui` has no interface and no entry in the rail (`describePlugins`), so these list it.

// What each plugin's rail entry draws, as the plugin contributes it: a glyph and a hue, and for one the image the host serves (the probe writes it beside the build): the page draws each plugin by the same mark.
const MARKS: Readonly<
  Record<
    string,
    { readonly icon: IconName; readonly accent: ShellAccent; readonly iconUrl?: string }
  >
> = {
  atlas: { icon: 'rocket', accent: 'teal', iconUrl: '/shell/probes/atlas-icon.svg' },
  borealis: { icon: 'package', accent: 'blue' },
  cirrus: { icon: 'gauge', accent: 'orange' },
};
// The entries are shaped as the real host sends them: the manifest's list in `metadata.capabilities`, and at the top level the set the running process detected, which never holds `ui`.
const installed: readonly InstalledPlugin[] = world.plugins.map((plugin) => {
  const named = ICONS.get(plugin.id);
  const iconUrl =
    named === undefined ? (MARKS[plugin.id]?.iconUrl ?? BACKEND_ONLY[plugin.id]) : undefined;
  const capabilities =
    BACKEND_ONLY[plugin.id] === undefined ? ['ui', 'credential'] : ['credential'];
  return listedPlugin(plugin.id, capabilities, {
    metadata: {
      name: plugin.name,
      version: '1.0.0',
      capabilities,
      ...(named === undefined ? {} : { icon: named }),
    },
    ...(iconUrl === undefined ? {} : { iconUrl }),
  });
});
const loader: LoaderDeps = {
  importBundle: async (id) => ({
    contributionV1: acme({
      plugin: { name: id, accent: MARKS[id]?.accent ?? 'blue' },
      rail: { icon: MARKS[id]?.icon ?? 'box' },
    }),
  }),
  clearBundle: () => undefined,
  log: () => undefined,
};
const store = new PluginStore(loader, 5, async () => true);

const READINESS: Readonly<Record<string, string>> = {
  connected: 'CONNECTED',
  connecting: 'PENDING',
  disconnected: 'DISCONNECTED',
};

/** The host's refusal of a credential at a start, as its list gives it: the class, its code and its own sentence, which is longer than the connection store keeps of it. */
const REFUSAL: AppError = {
  type: 'omniview:credential/store-unavailable',
  title: 'Credential unavailable',
  status: 424,
  code: 'CREDENTIAL_AUDIENCE_MISMATCH',
  detail:
    'The credential issued for this connection is not valid for the server the connection now points at. Use another credential, or point the connection at the server it was issued for, then connect again.',
};
const refused = params.get('refused');

/** What the host lists of the connections of every plugin that has any. */
function listed(): Record<string, StateRecord[]> {
  const byPlugin: Record<string, StateRecord[]> = {};
  for (const entry of FILLED_CONNECTIONS) {
    const refusal = entry.key === refused;
    byPlugin[entry.plugin] = [
      ...(byPlugin[entry.plugin] ?? []),
      {
        connection: { id: entry.key, name: entry.name },
        readiness: refusal ? 'FAILED' : (READINESS[entry.state] ?? 'FAILED'),
        ...(refusal ? { readinessError: REFUSAL } : {}),
      },
    ];
  }

  return byPlugin;
}

const connections: ConnectionsApi = {
  accept: async () => undefined,
  states: async () => listed(),
  start: async () => ({ status: 'CONNECTED' }),
  check: async () => ({ status: 'CONNECTED' }),
  stop: async () => undefined,
  remove: async () => undefined,
  rename: async () => undefined,
  load: async () => undefined,
  onStatus: () => () => undefined,
  onSync: () => () => undefined,
};

function Screen(): ReactNode {
  const link = useHashLink();
  useLayoutEffect(() => {
    for (const plugin of describePlugins(installed)) {
      void store.load(plugin);
    }
  }, []);
  return (
    <ExtensionFactsContext.Provider value={null}>
      <PluginHost
        plugins={store}
        inventory="ready"
        link={link}
        connections={connections}
        onRetry={() => undefined}
        onRetryInventory={() => undefined}
      />
    </ExtensionFactsContext.Provider>
  );
}

// ---------------------------------------------------------------------------------------------------------------------------
// The pages, in place of the production page, and the probe's handles.

registerHostPage(createCredentialsPage({ client: twin.client }));
registerHostPage({
  id: 'blank',
  title: 'Blank',
  icon: 'key-round',
  Page: () => <p data-fixture="blank">Another page</p>,
});

Reflect.set(window, '__twin', twin);
Reflect.set(window, '__scene', SCENE);
Reflect.set(
  window,
  '__lease',
  (plugin: string, id: string, patch: Parameters<typeof withLease>[3]): void => {
    twin.set(withLease(twin.world(), plugin, id, patch));
  },
);

createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={createQueryClient()}>
    <ThemeProvider themeId={params.get('theme') ?? undefined}>
      <MenuHost>
        <Screen />
      </MenuHost>
      <TooltipHost />
    </ThemeProvider>
  </QueryClientProvider>,
);
