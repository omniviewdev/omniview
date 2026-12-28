// The REAL Settings over a host that answers from memory, for the probe (settings-probe.mjs): the shell with the product's own settings control (the gear, the chord, the lazy chunk, the kit's sheet around the one body) or the content of
// the Settings window (the product's `window.tsx` over the product's session, form model and kit parts), with the host's six categories as the Go side declares them (`settings/model/testing.ts`). Only what the host answers is invented. A
// second HTML entry that the probe builds on its own; `vite build` of the channel never reaches it.
//
//   ?case=sheet   (default) the window's shell, an invented plugin's frame behind it, and Settings as the product mounts it where there are no native windows: `window.__control` is the control (open, close, getSnapshot)
//   ?case=window  the Settings window's content alone, as the native window of kind `settings` draws it (and `/?screen=settings-window` in a browser): `window.__windows` is the host's window service in memory (emit a request,
//                 count the hides); the page draws nothing visible until it was told to open: `window.__windows.emit({ requestId, target, visible: true })`, as the host's `OpenSettings` does
//   &host=ok      (default) the host answers at once            &host=held   the first answer waits for `window.__release()`            &host=failed   the first answer fails, the next ones do not
//   &host=down    every answer fails                            &host=empty  the host has no settings
//   &values=<json>  settings that differ from their default, by id (`{"terminal.shellIntegration":false}`)        &stored=<json>  the secrets the host holds, by id (`{"telemetry.endpoint_header":true}`)
//   &theme=<id>   the theme the document starts in        &request=<json>   the request the window case starts from (a host that was asked to show Settings, on a page)
//   &plugins=installed  the inventory includes Acme Resources, with a writable plugin-scoped setting; otherwise no plugin is installed
//   &agents=demo        the host declares the Agent access page, over five invented connections of which two were blocked under an earlier id, and a rule of a connection that is gone
//   &plugins=views      Acme Resources contributes a custom editor and a custom page (plugins/fixture/src/entry-settings-views.tsx); &views=fail  its bundle does not load, so the standard rows stand in
//
// `window.__host` is the host in memory (its calls, its values, `change`, `listeners()`, `next`); `window.__hold()` makes the NEXT answer of the host wait for `window.__release()`, which is how the probe sees an open before and after
// the data arrives. `window.__redraw()` draws the page again with nothing changed: the lever of the control that plants a page which draws on a clock of its own (nothing in the product calls it).
import '@omniviewdev/kit/styles.css';
import '../../global.css';
import { Button, MenuHost, ThemeProvider, TooltipHost } from '@omniviewdev/kit';
import { createRoot } from 'react-dom/client';
import { createSettingsControl, Shell, type ShellRegistration } from '..';
import { deferred, type Deferred } from '../core/fields/testing';
import {
  agentRow,
  category,
  fakeHost,
  fakeWindows,
  hostSnapshot,
  setting,
  withAgentAccess,
  withKeymap,
} from '../settings/model/testing';
import type {
  AgentAccessClient,
  AgentAccessRow,
  AgentReach,
  AgentTool,
} from '../settings/model/agentAccess';
import { memoryBindings, memoryHost } from '../chords/testing';
import { provideKeymapBindings } from '../chords/windowBindings';
import { platformOf } from '../core/chords';
import { isNativeWindow } from '../core/native';
import type { HostSnapshot, SettingsClient, SettingsRequest } from '../settings/model/types';
import { createPluginViews } from '../settings/plugins/pluginViews';
import SettingsWindow from '../settings/window';
import { createHostSlots, SettingsSlots } from '../settings/view/coreSlots';
import type { AgentServerClient, AgentServerState } from '../settings/model/agentServer';
import * as fixtureViews from '../../plugins/fixture/src/entry-settings-views';
import { staticTabs, STATIC_RAIL } from '../testing';

const params = new URLSearchParams(window.location.search);
const CASE = params.get('case') ?? 'sheet';
const HOST = params.get('host') ?? 'ok';
const values = JSON.parse(params.get('values') ?? '{}') as Record<string, unknown>;
const stored = JSON.parse(params.get('stored') ?? '{}') as Record<string, boolean>;
const theme = params.get('theme') ?? undefined;

const host = fakeHost(values, stored);
const KEYMAP = params.get('keymap') === 'demo';
// The window follows the person's keymap, so it reads the host's keymap document; the fixture has none on the wire and holds one in memory: the Keymap page's demo, or an empty document.
{
  // The Keymap page over a keymap in memory: a scheme of the person's, based on a built-in one, with a few choices of its own and an action of a plugin that is not offered now.
  const { bindings } = await memoryBindings({
    host: memoryHost(
      KEYMAP
        ? {
            version: 2,
            active: 'mine',
            schemes: [
              {
                id: 'mine',
                title: 'My keymap',
                parent: 'jetbrains',
                bindings: [
                  { command: 'host.panel.toggle', chords: ['Mod+Shift+Y', 'Mod+J'] },
                  { command: 'host.tab.close', chords: [] },
                  { command: 'host.terminal.new', chords: ['Mod+Alt+T'] },
                ],
                actions: [
                  {
                    kind: 'action',
                    pluginID: 'acme',
                    action: 'restart',
                    scope: 'plugin',
                    chord: 'Mod+Alt+R',
                    revision: 'r1',
                  },
                ],
              },
            ],
          }
        : undefined,
    ),
    platform: platformOf(window.navigator),
    nativeWindow: isNativeWindow(window),
  });
  provideKeymapBindings(window, bindings);
}

if (params.get('plugins') === 'installed') {
  host.plugin(
    {
      id: 'acme',
      name: 'Acme Resources',
      description: 'Resource inventory and watches.',
      icon: 'LuBoxes',
    },
    [
      setting(
        'watch.autoRefresh',
        'toggle',
        'Refresh resource watches',
        'Reconnect watches when the resource inventory changes.',
        true,
      ),
    ],
  );
}

if (params.get('plugins') === 'pages') {
  // A plugin that declares a root page and two child pages: the page header's breadcrumb and a nested page of the plugin.
  host.plugin(
    {
      id: 'acme',
      name: 'Acme Resources',
      description: 'Resource inventory and watches.',
      icon: 'LuBoxes',
    },
    [
      setting(
        'watch.autoRefresh',
        'toggle',
        'Refresh resource watches',
        'Reconnect watches when the resource inventory changes.',
        true,
      ),
    ],
    [
      category(
        'tuning',
        'Tuning',
        'How watches behave under load.',
        'LuGauge',
        [
          setting('batch', 'integer', 'Batch size', 'Events handled per tick.', 50, {
            group: 'limits',
          }),
          setting(
            'retry',
            'toggle',
            'Retry failed watches',
            'Try again after a failed connection.',
            true,
            { group: 'limits' },
          ),
        ],
        { parent: 'plugin', groups: [{ id: 'limits', label: 'Limits', order: 1 }] },
      ),
    ],
  );
}

if (params.get('plugins') === 'views') {
  host.plugin(
    {
      id: 'acme',
      name: 'Acme Resources',
      description: 'Resource inventory and watches.',
      icon: 'LuBoxes',
    },
    [
      setting(
        'accent',
        'text',
        'Accent color',
        'The color the plugin marks its resources with.',
        'blue',
        { editor: 'plugin:swatch' },
      ),
      setting('batch', 'integer', 'Batch size', 'Events handled per tick.', 50, {
        min: 1,
        max: 500,
      }),
    ],
    [],
    { page: 'plugin:board' },
  );
}

Reflect.set(window, '__host', host);

// The functions that stop what Settings listens to, in the order it started to listen: the probe calls them to see what a page that stopped listening to its host does (`window.__stops`).
const stops: { readonly changed: Array<() => void>; readonly state: Array<() => void> } = {
  changed: [],
  state: [],
};
Reflect.set(window, '__stops', stops);
const onChanged = host.client.onChanged;
Object.assign(host.client, {
  onChanged: (listener: Parameters<SettingsClient['onChanged']>[0]) => {
    const stop = onChanged(listener);
    stops.changed.push(stop);
    return stop;
  },
});

// What the next answer waits for: `__hold()` arms it, `__release()` lets it go.
let gate: Deferred<undefined> | undefined;
const arm = (): void => {
  const made = deferred<undefined>();
  gate = made;
  host.next.snapshot = async (): Promise<HostSnapshot> => {
    await made.promise;
    return hostSnapshot(Object.fromEntries(host.values), stored);
  };
};

Reflect.set(window, '__hold', arm);
Reflect.set(window, '__release', () => {
  gate?.resolve(undefined);
  gate = undefined;
});

if (HOST === 'held') {
  arm();
} else if (HOST === 'failed') {
  host.next.snapshot = async () => Promise.reject(new Error('The host did not answer.'));
}

/** Core snapshot faults must not replace a plugin's own scoped answer. */
const AGENTS = params.get('agents') === 'demo';
// The page the probe measures the heading of says something under its title. In the product only Privacy & Diagnostics does (#2097), which is not among these six.
const described: SettingsClient = {
  ...host.client,
  snapshot: async (scope) => {
    const answer = await host.client.snapshot(scope);
    const terminal = scope.kind === 'host' ? answer.categories.terminal : undefined;
    return terminal === undefined
      ? answer
      : {
          ...answer,
          categories: {
            ...answer.categories,
            terminal: { ...terminal, description: 'Customize the behavior of the terminal' },
          },
        };
  },
};
const keyed: SettingsClient = KEYMAP ? withKeymap(described) : described;
const base: SettingsClient = AGENTS ? withAgentAccess(keyed) : keyed;
const client: SettingsClient =
  HOST === 'down' || HOST === 'empty'
    ? {
        ...base,
        snapshot: async (scope) => {
          if (scope.kind !== 'host') {
            return base.snapshot(scope);
          }

          host.calls.snapshot += 1;
          if (HOST === 'down') {
            throw new Error('The host did not answer.');
          }

          return { categories: {}, stored: {} };
        },
      }
    : base;

const registration: ShellRegistration = {
  plugin: { name: 'Acme' },
  rail: STATIC_RAIL,
  sidebar: {
    label: 'Acme resources',
    title: 'Resources',
    nodes: [
      {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        children: [{ id: 'entry', label: 'Entry', icon: 'box', count: 89 }],
      },
    ],
    open: ['group'],
    current: 'entry',
  },
  scope: [
    { label: 'Connection', icon: 'server', text: 'north' },
    { label: 'Scope', icon: 'folder-tree', text: 'Everything' },
  ],
};

/** The page behind the sheet: a few controls of its own, so that a modal that lets the focus go through is seen to. */
function Behind() {
  return (
    <div data-fixture="behind">
      <p>A page of the window.</p>
      <Button data-fixture="behind-button">Behind</Button>
      <input aria-label="Behind field" defaultValue="behind" />
    </div>
  );
}

const tabs = staticTabs([{ title: 'Entries', icon: 'box', path: ['Acme', 'north', 'Entries'] }]);
const request = JSON.parse(params.get('request') ?? 'null') as SettingsRequest | null;
const windows = fakeWindows(request ?? { requestId: 0, target: '/settings', visible: false });
Reflect.set(window, '__windows', windows);
const onState = windows.client.onState;
Object.assign(windows.client, {
  onState: (listener: (request: SettingsRequest) => void) => {
    const stop = onState(listener);
    stops.state.push(stop);
    return stop;
  },
});

// The control is the window's one, made once and outside any render, as the host makes it: the real lazy chunk of the sheet and the host in memory as its client.
const control =
  CASE === 'sheet'
    ? createSettingsControl({ load: async () => import('../settings/surface'), client })
    : undefined;
Reflect.set(window, '__control', control);

// The views of plugins as this fixture loads them: the fixture plugin's own module, or a bundle that does not load.
const views = createPluginViews({
  load: async () =>
    params.get('views') === 'fail'
      ? Promise.reject(new Error('The bundle did not load.'))
      : fixtureViews,
  timeoutMs: 4000,
});
// The policy for agents in memory: what the host says after two connections blocked in an earlier release took new ids.
const toolsAt = (reach: AgentReach): AgentTool[] => [
  {
    name: 'read',
    title: 'Resource read',
    reach: reach === 'never' ? 'never' : 'read',
    asks: false,
  },
  {
    name: 'logs',
    title: 'Resource logs',
    reach: reach === 'never' ? 'never' : 'read',
    asks: false,
  },
  {
    name: 'write',
    title: 'Resource write',
    reach: reach === 'change' ? 'change' : 'never',
    asks: true,
  },
  {
    name: 'action',
    title: 'Resource action',
    reach: reach === 'change' ? 'change' : 'never',
    asks: true,
  },
];
const clusters = (['production', 'staging', 'development', 'sandbox', 'tools'] as const).map(
  (name) => {
    const reach: AgentReach =
      name === 'production' ? 'never' : name === 'development' ? 'change' : 'read';
    return agentRow({
      pluginID: 'acme',
      pluginName: 'Acme Resources',
      connectionID: `${name}-7f3a`,
      connectionName: name,
      reach,
      tools: toolsAt(reach),
      ...(name === 'production'
        ? {
            access: 'blocked',
            effectiveAccess: false,
            blockedFrom: 'production',
            blockedFromClaimed: true,
          }
        : {}),
      ...(name === 'tools'
        ? {
            changingTools: 1,
            tools: toolsAt('read').map((tool) =>
              tool.name === 'action' ? { ...tool, reach: 'change' as const } : tool,
            ),
          }
        : {}),
      ...(name === 'development' ? { preset: 'all', effectivePreset: 'all' } : {}),
    });
  },
);
let held: readonly AgentAccessRow[] = [
  ...clusters,
  agentRow({
    pluginID: 'acme',
    pluginName: 'Acme Resources',
    connectionID: '',
    connectionName: '',
    reach: 'never',
    effectiveAccess: false,
    access: 'blocked',
    tools: [{ name: 'sync', title: 'Sync catalog', reach: 'never', asks: true }],
  }),
  agentRow({
    pluginID: 'acme',
    pluginName: 'Acme Resources',
    connectionID: 'old-lab',
    connectionName: 'old-lab',
    access: 'blocked',
    effectiveAccess: false,
    gone: true,
  }),
  // A plugin that is off for agents, and what it lends.
  agentRow({
    pluginID: 'vault',
    pluginName: 'Vault',
    connectionID: 'main',
    connectionName: 'main',
    reach: 'never',
    effectiveAccess: false,
    pluginOff: true,
  }),
  agentRow({
    pluginID: 'acme',
    pluginName: 'Acme Resources',
    ownerID: 'vault',
    ownerName: 'Vault',
    connectionID: 'shared-2c1d',
    connectionName: 'shared',
    reach: 'never',
    effectiveAccess: false,
    ownerOff: true,
    tools: toolsAt('never'),
  }),
];
const agents: AgentAccessClient = {
  list: async () => held,
  setPluginEnabled: async (pluginID, enabled) => {
    const reach: AgentReach = enabled ? 'read' : 'never';
    held = held.map((other) => ({
      ...other,
      ...(other.pluginID === pluginID
        ? {
            pluginOff: !enabled,
            reach,
            changingTools: 0,
            effectiveAccess: enabled,
            tools: toolsAt(reach),
          }
        : {}),
      ...(other.ownerID === pluginID
        ? { ownerOff: !enabled, reach, effectiveAccess: enabled, tools: toolsAt(reach) }
        : {}),
    }));
  },
  remove: async (row) => {
    held = held.filter((other) => other.connectionID !== row.connectionID);
  },
  setReach: async (row, reach) => {
    const next: AgentReach = reach === 'default' ? 'read' : reach;
    held = held.map((other) =>
      other.connectionID === row.connectionID
        ? {
            ...other,
            reach: next,
            tools: toolsAt(next),
            blockedFrom: '',
            access: reach === 'default' ? '' : 'allowed',
            preset: '',
          }
        : other,
    );
  },
  onChanged: () => () => undefined,
};
// The agent server in memory: what the host says of one that is off, and turns it on when asked.
let server: AgentServerState = {
  enabled: false,
  running: false,
  endpoint: 'http://127.0.0.1:9590/mcp',
  error: '',
  port: 9590,
  defaultReach: 'read',
  defaultChangingTools: 0,
  graphReads: true,
  widerConnections: 1,
  looserToolChoices: 1,
  resetChangesPreset: true,
  contextSharing: 'page',
  contextUnanswered: false,
};
const serverListeners = new Set<() => void>();
const changeServer = (next: Partial<AgentServerState>): void => {
  server = { ...server, ...next };
  for (const listener of serverListeners) {
    listener();
  }
};

const agentServer: AgentServerClient = {
  read: async () => server,
  setEnabled: async (enabled) => {
    changeServer({ enabled, running: enabled });
  },
  setPort: async (port) => {
    changeServer({ port, endpoint: `http://127.0.0.1:${port}/mcp` });
  },
  setDefaultReach: async (defaultReach) => {
    changeServer({ defaultReach });
  },
  copy: async () => undefined,
  rotateToken: async () => undefined,
  resetTools: async () => {
    changeServer({
      graphReads: false,
      widerConnections: 0,
      looserToolChoices: 0,
      resetChangesPreset: false,
    });
  },
  setContextSharing: async (contextSharing) => {
    changeServer({ contextSharing });
  },
  setGraphReadsOff: async () => {
    changeServer({ graphReads: false });
  },
  onChanged: (listener) => {
    serverListeners.add(listener);
    return () => {
      serverListeners.delete(listener);
    };
  },
};
const slots = createHostSlots(views, agents, undefined, agentServer);

const root = createRoot(document.getElementById('root')!);
const draw = (): void => {
  root.render(
    <ThemeProvider themeId={theme}>
      <MenuHost>
        {CASE === 'window' ? (
          <SettingsSlots value={slots}>
            <SettingsWindow client={client} windows={windows.client} />
          </SettingsSlots>
        ) : (
          <Shell
            registration={registration}
            tabs={tabs}
            renderPage={() => <Behind />}
            empty={null}
            settings={control}
          />
        )}
      </MenuHost>
      <TooltipHost />
    </ThemeProvider>,
  );
};

draw();
Reflect.set(window, '__redraw', draw);
