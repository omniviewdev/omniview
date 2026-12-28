import type { Route, TabId, TabsStore } from '../../../shell';
import { navigationOrigin, type ExtensionViewRoute, type OpenResult, type TabResult, type TabRoute } from '../../../shell/core/tabs';
import type { ExtensionBinding } from '../extensions/extensionAuthority';
import { connectionOf, objectOf, readsNoConnection, type PluginSource } from '../context/contributions';
import { sameLoad, type PluginEntry } from '../../loader/pluginStore';
import { NO_WINDOWS } from '../window/windows';
import type { AskDiscard } from '../window/useViewNavigation';
import type { ConnectionsStore } from './store';
import type { ConnectOutcome } from './types';

// What choosing a connection does (HM1): the one place the chip's picker, Home and the palette meet, so that all three say the same thing and fail the same way. A connection that is not connected is started FIRST, by the host, with
// the store saying "connecting" while it runs and why it failed when it did (`store.ts`); only a connection that is connected is routed to. A page is never left to start the connection it finds stopped: the person has said which one
// they want, and the window says what became of it where they said it.
//
//   `switchTab`  the tab on screen goes to another connection of ITS plugin: the same page when the page is a list or an overview (the page of a scope: the new connection has its own), the list the page belongs to when it is an object's page (the object is the old connection's), and
//                the change replaces the tab's history entry, as a change of scope does (ch16 S60). The tab keeps its place, its pin, and its panel sessions: sessions of the host's tools belong to the host (A21). A place is one tab (ch16 S26): when another tab already shows
//                where it would go, that tab is shown and this one keeps its own connection, as `go` does (N4 of the review of HM3b: there were two tabs on one place, named alike).
//   `go`         from anywhere (Home): the plugin's own first page in that connection, in a tab, by the open model's rules (a tab that already shows it is shown).
//   `goOrSwitch` from the palette: `switchTab` when the tab on screen is the connection's plugin's, else `go`.

type Ready = Extract<PluginEntry, { readonly phase: 'ready' }>;
type OpenOptions = NonNullable<Parameters<TabsStore['open']>[1]>;

/** What an action came to: done, or why not, in a sentence a person reads (the palette says it, the picker's row already says what the store knows). */
export type ActionResult = { readonly ok: true } | { readonly ok: false; readonly reason: string; readonly cancelled?: true };

/** Where an open that a plugin's page asked for says it came from, in the tab model's record of where an open came from (`Home` says `home`, the palette `palette`). */
export const PAGE_SOURCE = 'landing';

/** The opens that are links: a name on the plugin's page, and the same name in its sidebar. */
const LINK_SOURCES: ReadonlySet<string | undefined> = new Set([PAGE_SOURCE, 'sidebar']);

export type ConnectionActions = {
  /** The tab goes to another connection of its plugin. Resolves when it has, or when it could not. A later choice for the same tab supersedes this one: the earlier answers `ok` and changes nothing. */
  readonly switchTab: (tab: TabId, key: string) => Promise<ActionResult>;
  /** The plugin's first page in the connection, opened in a tab by the open model. */
  readonly go: (plugin: string, key: string, options: OpenOptions) => Promise<ActionResult>;
  /** The palette's row: the tab on screen goes there when it is the plugin's, else a tab opens. */
  readonly goOrSwitch: (plugin: string, key: string) => Promise<ActionResult>;
};

export type ConnectionActionsDeps = {
  readonly tabs: TabsStore;
  readonly plugins: PluginSource;
  readonly connections: ConnectionsStore;
  /** Re-read this mounted leaf's declaration, admission and collisions. Never resolve it as an ordinary page. */
  readonly viewBinding?: ((route: ExtensionViewRoute) => ExtensionBinding | undefined) | undefined;
  readonly askDiscard?: AskDiscard | undefined;
};

const NOT_AVAILABLE = 'This plugin is not available.';
const UNSAVED = 'This tab has unsaved changes.';

export function createConnectionActions({ tabs, plugins, connections, viewBinding, askDiscard }: ConnectionActionsDeps): ConnectionActions {
  const readyEntry = (plugin: string): Ready | undefined => {
    const entry = plugins.getSnapshot().find((candidate) => candidate.id === plugin);
    return entry?.phase === 'ready' ? entry : undefined;
  };

  /** The plugin's own first page, in the connection. */
  const homeIn = (entry: Ready, key: string): Route => ({ plugin: entry.id, contribution: entry.contribution.home, params: { connection: key } });

  /**
   * Where a tab of the plugin goes when its connection changes: the page it is on, in the new connection, when that page is a list, an overview or a custom page of a connection (the page of a scope, which the new connection has as well); the list an object's page belongs to when it is the page of one
   * object, a detail page or a custom page that names it (the object is the old connection's, and the new one has no page for it); the plugin's first page when the tab is on a page the plugin no longer has, and when it is on a page that is read in no connection (the landing: there is no connection to change, and the person chose one).
   */
  const targetOf = (entry: Ready, from: Route, key: string): Route => {
    const { pages } = entry.contribution;
    if (!Object.hasOwn(pages, from.contribution) || readsNoConnection(pages[from.contribution])) {
      return homeIn(entry, key);
    }

    const object = objectOf(pages[from.contribution]);
    if (object !== undefined) {
      const list = object.list?.page;
      return list !== undefined && Object.hasOwn(pages, list) ? { plugin: entry.id, contribution: list, params: { connection: key } } : homeIn(entry, key);
    }

    return { plugin: entry.id, contribution: from.contribution, params: { connection: key } };
  };

  /** A start that failed, said to who pressed: one that a person cancelled says so, and is no error to show. */
  const notStarted = (outcome: Extract<ConnectOutcome, { readonly status: 'failed' }>): ActionResult => ({ ok: false, reason: outcome.reason, ...(outcome.cancelled === true ? { cancelled: true as const } : {}) });

  const answerOf = (result: { readonly status: string; readonly message?: string }): ActionResult => {
    if (result.status === 'refused') {
      return { ok: false, reason: result.message ?? NOT_AVAILABLE };
    }

    return result.status === 'confirm' ? { ok: false, reason: UNSAVED } : { ok: true };
  };

  const afterDiscard = (result: OpenResult | TabResult, retry: () => ActionResult): ActionResult | Promise<ActionResult> => {
    if (result.status !== 'confirm' || !askDiscard) {
      return answerOf(result);
    }

    return new Promise<ActionResult>(resolve => {
      askDiscard(result, () => {
        resolve(retry());
      }, () => {
        resolve({ ok: false, reason: 'Navigation cancelled.', cancelled: true });
      });
    });
  };

  // One that waits for a person counts: it is gone to as it is, and its page tells them.
  const connected = (plugin: string, key: string) => {
    const list = connections.getSnapshot();
    return list.loaded && !list.failed && list.connections.some(row => row.plugin === plugin && row.key === key && (row.state === 'connected' && row.busy === undefined || row.moved !== undefined));
  };

  const latest = new Map<TabId, symbol>();

  const onScreen = (): { readonly tab: TabId; readonly key: string } | undefined => {
    const { active, tabs: all } = tabs.getSnapshot();
    const key = active === null ? undefined : all[active]?.location.key;
    return active === null || key === undefined ? undefined : { tab: active, key };
  };

  // The connection of the last link pressed: an earlier press of another one is left behind.
  let linked: string | undefined;

  const switchTab: ConnectionActions['switchTab'] = async (tab, key) => {
    const from = tabs.getSnapshot().tabs[tab]?.location.route;
    if (from === undefined) {
      return { ok: false, reason: 'This tab is closed.' };
    }

    const origin = from.kind === 'extension-view' ? navigationOrigin(tabs.getSnapshot()) : undefined;
    const witness = from.kind === 'extension-view' ? viewBinding?.(from) : undefined;
    if (from.kind === 'extension-view') {
      const list = connections.getSnapshot();
      if (origin?.id !== tab || !witness || !list.loaded || list.failed || !list.connections.some(row => row.plugin === from.plugin && row.key === key)) {
        return { ok: false, reason: 'View unavailable.' };
      }
    }

    const token = Symbol(key);
    latest.set(tab, token);
    try {
      const outcome = await connections.connect(from.plugin, key);
      // A newer choice for this tab supersedes the first, including while it asks to discard.
      if (latest.get(tab) !== token) {
        return { ok: true };
      }

      // A connection that waits for a person is gone to all the same: its page tells them.
      if (outcome.status === 'failed' && outcome.moved !== true) {
        return notStarted(outcome);
      }

      // Apply the change to the latest place in this plugin after the connection starts.
      const now = tabs.getSnapshot().tabs[tab]?.location.route;
      if (now?.plugin !== from.plugin) {
        return { ok: true };
      }

      const entry = readyEntry(from.plugin);
      if (!entry) {
        return { ok: false, reason: NOT_AVAILABLE };
      }

      let route: TabRoute;
      if (from.kind === 'extension-view') {
        // Its parameters named things of the connection it leaves, as a page's do: the view opens in the other at its start.
        const { params: _left, ...view } = from;
        route = { ...view, connection: key };
        if (!connected(from.plugin, key) || viewBinding?.(route) !== witness) {
          return { ok: false, reason: 'View unavailable.' };
        }
      } else {
        if (now.kind === 'extension-view' || connectionOf(now) === key) {
          return { ok: true };
        }

        route = targetOf(entry, now, key);
      }

      // Reuse an open destination without discarding the departing tab's draft.
      const options = { history: 'replace' as const, source: 'connection', reuse: true, origin };
      const result = tabs.navigate(tab, { route }, options);
      return await afterDiscard(result, () => {
        if (latest.get(tab) !== token) {
          return { ok: true };
        }

        if (!sameLoad(readyEntry(from.plugin), entry) || !connected(from.plugin, key)) {
          return { ok: false, reason: NOT_AVAILABLE };
        }

        if (route.kind === 'extension-view' && viewBinding?.(route) !== witness) {
          return { ok: false, reason: 'View unavailable.' };
        }

        return answerOf(tabs.navigate(tab, { route }, { ...options, confirmed: true }));
      });
    } finally {
      if (latest.get(tab) === token) {
        latest.delete(tab);
      }
    }
  };

  const go: ConnectionActions['go'] = async (plugin, key, options) => {
    // A window the app cannot open is refused BEFORE the connection is started: nothing is asked of a connection for a window that will not open. The tab store has `windows` only where the app has them (`withWindows`).
    if (options.how === 'window' && tabs.windows === undefined) {
      return { ok: false, reason: NO_WINDOWS };
    }

    // Where a link was pressed, read before the connection starts: a person may be elsewhere by the time it has.
    const pressed = LINK_SOURCES.has(options.source) ? onScreen() : undefined;
    const press = JSON.stringify([plugin, key]);
    if (pressed !== undefined) {
      linked = press;
    }

    const outcome = await connections.connect(plugin, key);
    if (outcome.status === 'failed' && outcome.moved !== true) {
      return notStarted(outcome);
    }

    const entry = readyEntry(plugin);
    if (!entry) {
      return { ok: false, reason: NOT_AVAILABLE };
    }

    const route = homeIn(entry, key);
    // Whether the person is still where they pressed, and what becomes of that page, is the model's to say. A press that a later one overtook was left, wherever it was made.
    const link = pressed === undefined ? options : { ...options, follow: linked === press ? pressed : { tab: '', key: '' } };
    const result = tabs.open({ route }, link);
    const origin = result.status === 'confirm' ? options.origin ?? navigationOrigin(tabs.getSnapshot()) : undefined;
    return afterDiscard(result, () => {
      if (!sameLoad(readyEntry(plugin), entry) || !connected(plugin, key)) {
        return { ok: false, reason: NOT_AVAILABLE };
      }

      return answerOf(tabs.open({ route }, { ...link, origin, confirmed: true }));
    });
  };

  const goOrSwitch: ConnectionActions['goOrSwitch'] = async (plugin, key) => {
    const { active, tabs: all } = tabs.getSnapshot();
    if (active !== null && all[active]?.location.route.plugin === plugin) {
      return switchTab(active, key);
    }

    return go(plugin, key, { how: 'smart', source: 'palette' });
  };

  return { switchTab, go, goOrSwitch };
}
