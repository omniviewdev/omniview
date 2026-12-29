import type { NoticesStore, Route, TabId, TabsStore } from '../../../shell';
import {
  movedOn,
  navigationOrigin,
  pressedAt,
  type ExtensionViewRoute,
  type OpenResult,
  type PressedAt,
  type TabResult,
  type TabRoute,
} from '../../../shell/core/tabs';
import type { ExtensionBinding } from '../extensions/extensionAuthority';
import { connectionOf, objectOf, readsNoConnection } from '../context/contributions';
import { type PluginSource } from '../../loader/pluginSource';
import { sameLoad, type PluginEntry } from '../../loader/pluginStore';
import { NO_WINDOWS } from '../window/windows';
import type { AskDiscard } from '../window/useViewNavigation';
import type { ConnectionsStore } from './store';
import { labelIn } from '../../../shell/connections/labels';
import type { ConnectOutcome } from '../../../shell/connections/types';
import { addListener } from '../../../listen';

// What choosing a connection does (HM1): the one place the chip's picker, Home and the palette meet, so that all three say the same thing and fail the same way. A connection that is not connected is started FIRST, by the host, with
// the store saying "connecting" while it runs and why it failed when it did (`store.ts`); only a connection that is connected is routed to. A page is never left to start the connection it finds stopped: the person has said which one
// they want, and the window says what became of it where they said it.
//
//   `switchTab`  the tab on screen goes to another connection of ITS plugin: the same page when the page is a list or an overview (the page of a scope: the new connection has its own), the list the page belongs to when it is an object's page (the object is the old connection's), and
//                the change replaces the tab's history entry, as a change of scope does (ch16 S60). The tab keeps its place, its pin, and its panel sessions: sessions of the host's tools belong to the host (A21). A place is one tab (ch16 S26): when another tab already shows
//                where it would go, that tab is shown and this one keeps its own connection, as `go` does (N4 of the review of HM3b: there were two tabs on one place, named alike).
//                The start takes its time, and the change belongs to the page it was asked on: every move of the person, to another tab or in this one, ends it, though it is to the same page or they come back (what the page does to its own parameters is no move), and so does a newer choice, of the connection the tab is in too. What ends late leaves the tab
//                as it is and a notice says so. Until then `pending` says to what the page is changing.
//   `go`         from anywhere (Home): the plugin's own first page in that connection, in a tab, by the open model's rules (a tab that already shows it is shown).
//   `goOrSwitch` from the palette: `switchTab` when the tab on screen is the connection's plugin's, else `go`.

type Ready = Extract<PluginEntry, { readonly phase: 'ready' }>;
type OpenOptions = NonNullable<Parameters<TabsStore['open']>[1]>;

/** What an action came to: done, or why not, in a sentence a person reads (the palette says it, the picker's row already says what the store knows). */
export type ActionResult =
  | { readonly ok: true }
  | {
      readonly ok: false;
      readonly reason: string;
      readonly cancelled?: true;
      /** A notice said it. */ readonly told?: true;
    };

/** Where an open that a plugin's page asked for says it came from, in the tab model's record of where an open came from (`Home` says `home`, the palette `palette`). */
export const PAGE_SOURCE = 'landing';

export type ConnectionActions = {
  /**
   * The tab goes to another connection of its plugin. Resolves when it has, or when it could not. A later choice for the same tab supersedes this one: the earlier answers `ok` and changes nothing.
   * `seen` answers whether the list the choice was made in is still open to say why the start failed: where it is not, a notice does, and a notice says every other refusal, which that list knows nothing of. Without it the caller says what this answers.
   */
  readonly switchTab: (tab: TabId, key: string, seen?: () => boolean) => Promise<ActionResult>;
  /** The change of connection that a tab waits for: the key it goes to, while the person has not left the page it was asked on. */
  readonly pending: {
    readonly of: (tab: TabId) => string | undefined;
    readonly subscribe: (listener: () => void) => () => void;
  };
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
  /** Says what a start that ended after the person had left came to. */
  readonly notify?: NoticesStore['notify'] | undefined;
};

const NOT_AVAILABLE = 'This plugin is not available.';
const UNSAVED = 'This tab has unsaved changes.';
const LEFT = 'You went to another page first.';

export function createConnectionActions({
  tabs,
  plugins,
  connections,
  viewBinding,
  askDiscard,
  notify,
}: ConnectionActionsDeps): ConnectionActions {
  const readyEntry = (plugin: string): Ready | undefined => {
    const entry = plugins.getSnapshot().find((candidate) => candidate.id === plugin);
    return entry?.phase === 'ready' ? entry : undefined;
  };

  /** The plugin's own first page, in the connection. */
  const homeIn = (entry: Ready, key: string): Route => ({
    plugin: entry.id,
    contribution: entry.contribution.home,
    params: { connection: key },
  });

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
      return list !== undefined && Object.hasOwn(pages, list)
        ? { plugin: entry.id, contribution: list, params: { connection: key } }
        : homeIn(entry, key);
    }

    return { plugin: entry.id, contribution: from.contribution, params: { connection: key } };
  };

  /** A start that failed, said to who pressed: one that a person cancelled says so, and is no error to show. */
  const notStarted = (
    outcome: Extract<ConnectOutcome, { readonly status: 'failed' }>,
  ): ActionResult => ({
    ok: false,
    reason: outcome.reason,
    ...(outcome.cancelled === true ? { cancelled: true as const } : {}),
  });

  const answerOf = (result: {
    readonly status: string;
    readonly message?: string;
  }): ActionResult => {
    if (result.status === 'refused') {
      return { ok: false, reason: result.message ?? NOT_AVAILABLE };
    }

    return result.status === 'confirm' ? { ok: false, reason: UNSAVED } : { ok: true };
  };

  const afterDiscard = (
    result: OpenResult | TabResult,
    retry: () => ActionResult,
  ): ActionResult | Promise<ActionResult> => {
    if (result.status !== 'confirm' || !askDiscard) {
      return answerOf(result);
    }

    return new Promise<ActionResult>((resolve) => {
      askDiscard(
        result,
        () => {
          resolve(retry());
        },
        () => {
          resolve({ ok: false, reason: 'Navigation cancelled.', cancelled: true });
        },
      );
    });
  };

  // One that waits for a person counts: it is gone to as it is, and its page tells them.
  const connected = (plugin: string, key: string) => {
    const list = connections.getSnapshot();
    return (
      list.loaded &&
      !list.failed &&
      list.connections.some(
        (row) =>
          row.plugin === plugin &&
          row.key === key &&
          ((row.state === 'connected' && row.busy === undefined) || row.moved !== undefined),
      )
    );
  };

  /** The newest choice of each tab that is not done, and where the person made it. */
  type Change = { readonly key: string; readonly at: PressedAt };
  const latest = new Map<TabId, Change>();
  const listeners = new Set<() => void>();
  const tell = (): void => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const nameIn = (plugin: string, key: string): string =>
    labelIn(connections.getSnapshot().connections, plugin, key) ?? 'another connection';

  /** Where nobody is: of a press that a later one overtook. */
  const NOWHERE: PressedAt = { tab: '', moves: 0, visit: -1 };

  // The connection last asked for on screen: an earlier press of another one is left behind.
  let linked: string | undefined;

  const switchTab: ConnectionActions['switchTab'] = async (tab, key, seen) => {
    const { face, location } = tabs.getSnapshot().tabs[tab] ?? {};
    const from = location?.route;
    if (face === undefined || from === undefined) {
      return { ok: false, reason: 'This tab is closed.' };
    }

    const origin =
      from.kind === 'extension-view' ? navigationOrigin(tabs.getSnapshot()) : undefined;
    const witness = from.kind === 'extension-view' ? viewBinding?.(from) : undefined;
    const stays = from.kind !== 'extension-view' && connectionOf(from) === key;
    const undone = (reason: string, severity: 'info' | 'warning'): ActionResult => {
      const name = nameIn(from.plugin, key);
      notify?.({
        severity,
        title: stays ? `Couldn't connect to ${name}` : `${face.title} did not change to ${name}`,
        detail: reason,
        initiator: 'user',
      });
      return { ok: false, reason, told: true };
    };

    const refused = (reason: string): ActionResult =>
      seen === undefined ? { ok: false, reason } : undone(reason, 'warning');
    if (from.kind === 'extension-view') {
      const list = connections.getSnapshot();
      if (
        origin?.id !== tab ||
        !witness ||
        !list.loaded ||
        list.failed ||
        !list.connections.some((row) => row.plugin === from.plugin && row.key === key)
      ) {
        return refused('View unavailable.');
      }
    }

    const change: Change = { key, at: pressedAt(tabs.getSnapshot()) };
    // The person who moves ends it, which `pending` says then.
    const stop = tabs.subscribe(tell);
    latest.set(tab, change);
    tell();
    try {
      const outcome = await connections.connect(from.plugin, key);
      // A newer choice for this tab supersedes the first, including while it asks to discard.
      if (latest.get(tab) !== change) {
        return { ok: true };
      }

      const left = movedOn(tabs.getSnapshot(), change.at);
      // A connection that waits for a person is gone to all the same: its page tells them.
      if (outcome.status === 'failed' && outcome.moved !== true) {
        return outcome.cancelled !== true && (left || seen?.() === false)
          ? undone(outcome.reason, 'warning')
          : notStarted(outcome);
      }

      if (stays) {
        return { ok: true };
      }

      if (left) {
        // A tab that was closed has nothing left to change.
        return tabs.getSnapshot().tabs[tab] === undefined ? { ok: true } : undone(LEFT, 'info');
      }

      const entry = readyEntry(from.plugin);
      if (!entry) {
        return refused(NOT_AVAILABLE);
      }

      let route: TabRoute;
      if (from.kind === 'extension-view') {
        // Its parameters named things of the connection it leaves, as a page's do: the view opens in the other at its start.
        const { params: _left, ...view } = from;
        route = { ...view, connection: key };
        if (!connected(from.plugin, key) || viewBinding?.(route) !== witness) {
          return refused('View unavailable.');
        }
      } else {
        route = targetOf(entry, from, key);
      }

      // Reuse an open destination without discarding the departing tab's draft.
      const options = { history: 'replace' as const, source: 'connection', reuse: true, origin };
      const result = tabs.navigate(tab, { route }, options);
      const answer = await afterDiscard(result, () => {
        if (latest.get(tab) !== change) {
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
      return answer.ok || answer.cancelled ? answer : refused(answer.reason);
    } finally {
      stop();
      if (latest.get(tab) === change) {
        latest.delete(tab);
        tell();
      }
    }
  };

  const go: ConnectionActions['go'] = async (plugin, key, options) => {
    // A window the app cannot open is refused BEFORE the connection is started: nothing is asked of a connection for a window that will not open. The tab store has `windows` only where the app has them (`withWindows`).
    if (options.how === 'window' && tabs.windows === undefined) {
      return { ok: false, reason: NO_WINDOWS };
    }

    // Where it was pressed, read before the connection starts: a person may be elsewhere by the time it has.
    const pressed = pressedAt(tabs.getSnapshot());
    const press = JSON.stringify([plugin, key]);
    if (options.how !== 'background') {
      linked = press;
    }

    const outcome = await connections.connect(plugin, key);
    if (outcome.status === 'failed' && outcome.moved !== true) {
      if (
        outcome.cancelled === true ||
        !movedOn(tabs.getSnapshot(), pressed) ||
        (linked !== press && options.how !== 'background')
      ) {
        return notStarted(outcome);
      }

      notify?.({
        severity: 'warning',
        title: `Couldn't open ${nameIn(plugin, key)}`,
        detail: outcome.reason,
        initiator: 'user',
      });
      return { ok: false, reason: outcome.reason, told: true };
    }

    const entry = readyEntry(plugin);
    if (!entry) {
      return { ok: false, reason: NOT_AVAILABLE };
    }

    const route = homeIn(entry, key);
    // Whether the person is still where they pressed, and what becomes of that page, is the model's to say. A press that a later one overtook was left, wherever it was made.
    const link = {
      ...options,
      follow: linked === press || options.how === 'background' ? pressed : NOWHERE,
    };
    const result = tabs.open({ route }, link);
    const origin =
      result.status === 'confirm'
        ? (options.origin ?? navigationOrigin(tabs.getSnapshot()))
        : undefined;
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

  return {
    switchTab,
    pending: {
      of: (tab) => {
        const change = latest.get(tab);
        return change === undefined || movedOn(tabs.getSnapshot(), change.at)
          ? undefined
          : change.key;
      },
      subscribe: (listener) => addListener(listeners, listener),
    },
    go,
    goOrSwitch,
  };
}
