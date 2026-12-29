import { openSession, SESSION_VERSION, type LoadedSession } from '../shell/session';
import type {
  ContributionV1,
  ContextV1,
  ListPageV1,
  ListPageViewV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { HOME_PAGE } from './host/context/contributions';
import type { InstalledPlugin } from './host/window/inventory';
import type { EventSource } from './loader/lifecycle';
import type { PluginEntry } from './loader/pluginStore';
import { railOf } from '../shell/pluginRail';

// Test support: a good contribution of an invented plugin (Acme, widgets), built the way a bundle builds its own. Nothing but tests imports this.

export type Widget = { readonly key: string; readonly name: string };

export const WIDGETS: readonly Widget[] = [
  { key: 'a', name: 'alpha' },
  { key: 'b', name: 'beta' },
];

/** A page whose data hook is `use`; its title is `title`. */
export function widgetPage(
  title: string,
  use: (context: ContextV1) => ListPageViewV1<Widget>,
): ListPageV1<Widget> {
  return {
    kind: 'list',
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
      ],
      lines: 1,
      getRowKey: (row) => row.key,
      searchText: (row) => row.name,
    },
    usePage: use,
  };
}

/** The hook of a page that answers `rows` as a finished read. */
export const answering =
  (rows: readonly Widget[], crumb = 'Widgets') =>
  (context: ContextV1): ListPageViewV1<Widget> => ({
    frame: {
      tab: { title: crumb, icon: 'box' },
      path: ['Acme', crumb],
      // The lane is there either way; a page that has no connection says so under another label, because the host says the text of the face labelled Connection as the connection (this page is written as a plugin was before the marker, C1g).
      scope: [
        {
          label: context.route.connection === undefined ? 'Scope' : 'Connection',
          icon: 'server',
          text: context.route.connection ?? 'none',
        },
      ],
    },
    source: {
      state: { kind: 'ready' },
      rows,
      complete: true,
      refreshing: false,
      refresh: async () => undefined,
    },
  });

export function acme(patch: Partial<ContributionV1> = {}): ContributionV1 {
  return {
    plugin: { name: 'Acme', accent: 'blue' },
    rail: true,
    sidebar: {
      label: 'Acme navigation',
      title: 'Acme',
      nodes: [
        {
          id: 'group',
          label: 'Group',
          icon: 'layers',
          children: [
            { id: 'widgets', label: 'Widgets', icon: 'box' },
            { id: 'gadgets', label: 'Gadgets', icon: 'box' },
          ],
        },
      ],
    },
    pages: {
      widgets: widgetPage('Widgets', answering(WIDGETS)),
      gadgets: widgetPage('Gadgets', answering([{ key: 'g', name: 'gizmo' }], 'Gadgets')),
    },
    home: 'widgets',
    ...patch,
  };
}

/**
 * The window as a previous run left it: one tab on the first plugin of the declared order, at the plugin's home page, and nothing else. Since step S3a no page opens by itself (decision A17: the
 * window is empty unless a session brings its tabs back), so a test that is about a tab on screen starts from a session that holds one. `undefined` when there is no plugin to hold a tab of.
 */
export function startedOn(entries: readonly PluginEntry[]): LoadedSession | undefined {
  const first = railOf(entries)[0]?.id ?? entries[0]?.id;
  const entry = entries.find((candidate) => candidate.id === first);
  if (entry === undefined) {
    return undefined;
  }

  const route = {
    plugin: entry.id,
    contribution: entry.phase === 'ready' ? entry.contribution.home : HOME_PAGE,
    params: {},
  };
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active: 'started',
      tabs: [
        {
          id: 'started',
          route,
          key: `${entry.id}:${route.contribution}`,
          pinned: false,
          preview: false,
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

/**
 * One entry of `PluginManager.ListPlugins` as the real host sends it. `declared` is the manifest's list, in `metadata.capabilities`. The top-level `capabilities` is what the plugin's process detected (`loader.go`): the declared kinds without `ui`, with
 * `settings` that every process serves, once the plugin runs; `null` before its process started and after it stopped. A fixture that puts `ui` at the top level, or reads the manifest there, passes where the real host fails (the rail lost the plugins that run).
 */
export function listedPlugin(
  id: string,
  declared: readonly string[] | null,
  patch: Partial<InstalledPlugin> = {},
): InstalledPlugin {
  const phase = patch.phase ?? 'Running';
  const served = declared?.filter((capability) => capability !== 'ui') ?? [];
  const detected = phase === 'Running' && served.length > 0 ? [...served, 'settings'] : null;
  return {
    id,
    origin: 'external',
    enabled: true,
    phase,
    metadata: { name: `Name of ${id}`, capabilities: declared },
    capabilities: detected,
    ...patch,
  };
}

type EventHandler = (event: { readonly data?: unknown }) => void;

export type FakeEvents = {
  /** What the listener under test is given. */
  readonly source: EventSource;
  /** The host says something to the window: every handler of the name is called with the data. */
  readonly emit: (name: string, data?: unknown) => void;
  /** The handlers on now, whatever the name. */
  readonly held: () => number;
  /** The names that have a handler on, sorted. */
  readonly names: () => string[];
};

/**
 * The runtime's `Events`, as a table of handlers a test calls: what the host says to the window (`plugin/unloaded`, `plugin/state_change`) is `emit`ted by the test, and `held` counts the handlers that
 * are on now, so a test sees a listener that is never removed. No runtime, no host.
 */
export function fakeEvents(): FakeEvents {
  const handlers = new Map<string, Set<EventHandler>>();
  const source: EventSource = {
    On: (name, callback) => {
      const set = handlers.get(name) ?? new Set<EventHandler>();
      handlers.set(name, set);
      set.add(callback);
      return () => {
        set.delete(callback);
      };
    },
  };
  return {
    source,
    emit: (name, data) => {
      for (const handler of [...(handlers.get(name) ?? [])]) {
        handler({ data });
      }
    },
    held: () => [...handlers.values()].reduce((total, set) => total + set.size, 0),
    names: () =>
      [...handlers.entries()]
        .filter(([, set]) => set.size > 0)
        .map(([name]) => name)
        .sort(),
  };
}
