import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { Button, Notice } from '@omniviewdev/kit';
import type { ConnectionVerbResultV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { useState, type ReactElement } from 'react';
import { SCHEMA_LIST_PAGE } from '../../../../packages/omniviewdev-runtime/src/ui/contract/sidebarTargets';
import { GRAPH_PAGE } from '../../../graph/route';
import { useReportSettled, type Route, type TabsStore } from '../../../shell';
import type { TabRoute } from '../../../shell/core/tabs';
import type { PanelStore } from '../../../shell/core/panel';
import { reroute } from '../../../shell/core/tabs/reroute';
import {
  connectionOf,
  objectOf,
  pageOf,
  readsNoConnection,
  textParamsOf,
} from '../context/contributions';
import { HOME_PAGE } from '../../../shell/hostPage';
import { type PluginSource } from '../../loader/pluginSource';
import { HOST_PLUGIN } from '../../../shell/hostPage';
import { SelectionCleared } from '../pages/pageSelection';
import type { PluginEntry } from '../../loader/pluginStore';
import { SCHEMA_OBJECT_PAGE } from '../schemaPages/routes';
import type { ConnectionsApi, SeenMove, SeenMoves } from './api';
import type { Questions } from './questions';
import type { ConnectionsStore } from './store';
import type { ConnectionsState } from '../../../shell/connections/types';
import type { ConnectOutcome, HostConnection, MoveNotice } from '../../../shell/connections/types';
import { verbFailure } from '../../../shell/connections/words';
import { dropConnectionDrafts } from '../../../shell/core/keptDrafts';
import { labelOf } from '../../../shell/connections/labels';

// What a window does about a connection that now reaches another system, loaded the first time the host says one has moved. A window that knew the connection before draws none of its pages until its person dismisses the notice, whoever
// answered the host, and its tabs leave that cluster's objects, so that none of them ever shows, or acts on, the object of the same name on the other.

const MOVED = 'This connection now points at another cluster.';
const RECONNECT = 'Reconnect';
/** What a person's Reconnect takes with it: it cannot be undone, so it is said before. */
const MOVED_ENDS =
  'Reconnect resets its agent access and data sources. Port forwards on it are stopped.';
const DISCARDED = 'Unsaved changes on it were discarded.';
const DISMISS = 'Dismiss';
const RECONNECT_FAILED = 'The connection was not reconnected.';
const MOVED_FACE = { role: 'attention', word: 'Moved' } as const;

/** The server's address as a connection's plugin labels it, where it does: the label `server`, or one that ends in `.server`. */
const addressOf = (labels: Readonly<Record<string, string>> | undefined): string | undefined =>
  Object.entries(labels ?? {}).find(([name]) => name === 'server' || name.endsWith('.server'))?.[1];

/**
 * That the connection points at another cluster, by its name, where that is known: the host found another system behind the same address, or the address differs from the one this window knew. Where what it reaches differs otherwise (a renewed
 * certificate), where no earlier address is known, or where it could not be compared at all, it may be the same cluster, and no more is said than that.
 */
const movedSentence = (connection: HostConnection): string => {
  const { notice } = connection;
  const name = labelOf(connection);
  const otherAddress =
    notice?.from !== undefined && notice.to !== undefined && notice.from !== notice.to;
  return notice?.cause === 'replaced' || (notice?.cause !== 'unchecked' && otherAddress)
    ? `${name} now points at another cluster.`
    : `Could not check whether ${name} is the same cluster.`;
};

/** `movedSentence`, with its address: the one it had too, where this window knew it. */
const movedWords = (connection: HostConnection): string => {
  const { notice } = connection;
  const moved = movedSentence(connection);
  if (notice?.to === undefined) {
    return moved;
  }

  if (notice.from === undefined) {
    return `${moved} Its address is now ${notice.to}.`;
  }

  return notice.from === notice.to
    ? `${moved} Its address is still ${notice.to}.`
    : `${moved} Was ${notice.from}, now ${notice.to}.`;
};

const idOf = (plugin: string, key: string): string => JSON.stringify([plugin, key]);
const partsOf = (id: string): [string, string] => {
  const parts: unknown = JSON.parse(id);
  return Array.isArray(parts) ? [String(parts[0]), String(parts[1])] : ['', ''];
};

/** The connection whose objects the page at `route` shows: none for a page that is read in none. The host's Graph page names another plugin's in its parameters. */
function shownConnectionOf(
  entries: readonly PluginEntry[],
  route: TabRoute,
): { readonly plugin: string; readonly key: string } | undefined {
  if (route.kind !== 'extension-view' && route.plugin === HOST_PLUGIN) {
    const plugin = route.contribution === GRAPH_PAGE ? textParamsOf(route).plugin : undefined;
    const key = connectionOf(route);
    return plugin === undefined || key === undefined ? undefined : { plugin, key };
  }

  const entry = entries.find((candidate) => candidate.id === route.plugin);
  if (
    route.kind !== 'extension-view' &&
    entry?.phase === 'ready' &&
    readsNoConnection(entry.contribution.pages[pageOf(entry.contribution, route)])
  ) {
    return undefined;
  }

  // A view in a sidebar is read in the connection it names, and in none where it names none.
  const key = connectionOf(route);
  return key === undefined ? undefined : { plugin: route.plugin, key };
}

/**
 * Where a route of a connection that moved goes: an object's page to its list, any other page to itself with nothing it kept. Nothing for a page of a plugin that is still loading, which is asked again once it has; `final` sends it to the
 * plugin's first page instead.
 */
function leftAt(
  entry: PluginEntry | undefined,
  route: TabRoute,
  final: boolean,
): TabRoute | undefined {
  if (route.kind === 'extension-view') {
    const { params: _kept, ...view } = route;
    return view;
  }

  const connection = connectionOf(route);
  const at = (contribution: string, params: Readonly<Record<string, string>> = {}): Route => ({
    plugin: route.plugin,
    contribution,
    params: connection === undefined ? params : { ...params, connection },
  });
  if (route.plugin === HOST_PLUGIN) {
    // The Graph page: the plugin's whole connection, and not the object it was about.
    return at(route.contribution, { plugin: textParamsOf(route).plugin ?? '' });
  }

  if (entry?.phase !== 'ready') {
    return final ? at(HOME_PAGE) : undefined;
  }

  const { contribution } = entry;
  const page = pageOf(contribution, route);
  if (page === SCHEMA_OBJECT_PAGE) {
    return at(SCHEMA_LIST_PAGE, { type: textParamsOf(route).type ?? '' });
  }

  const found = contribution.pages[page];
  const object = objectOf(found);
  if (object !== undefined) {
    return at(object.list?.page ?? contribution.home);
  }

  return found?.kind === 'custom' ? at(route.contribution) : route;
}

type NoticeProps = {
  readonly connection: HostConnection;
  readonly reconnect: (plugin: string, key: string, move: string) => Promise<unknown>;
  readonly dismiss: (plugin: string, key: string) => void;
};

/** What stands in the place of a page whose connection points at another cluster, with the one command there is: Reconnect while the host waits for it, else this window's Dismiss. */
function MovedNotice({ connection, reconnect, dismiss }: NoticeProps) {
  useReportSettled(true);
  const { plugin, key, moved, notice, busy } = connection;
  const [failed, setFailed] = useState<string>();
  return (
    <>
      <SelectionCleared />
      <Notice
        tone="warning"
        live="status"
        actions={
          <Button
            size="compact"
            variant="secondary"
            busy={busy !== undefined}
            onClick={() => {
              if (moved === undefined) {
                dismiss(plugin, key);
              } else {
                setFailed(undefined);
                // An answer the host refused leaves the notice, which then says why, and what moved since.
                reconnect(plugin, key, moved).catch((error: unknown) => {
                  setFailed(verbFailure(error, RECONNECT_FAILED));
                });
              }
            }}
          >
            {moved === undefined ? DISMISS : RECONNECT}
          </Button>
        }
      >
        {[
          movedWords(connection),
          moved === undefined ? undefined : MOVED_ENDS,
          notice?.discarded === true ? DISCARDED : undefined,
          failed,
        ]
          .filter((sentence) => sentence !== undefined)
          .join(' ')}
      </Notice>
    </>
  );
}

/** What a window has of the connections that moved. */
export type Moves = {
  /** A read of the host's list, with what this window has to tell of each connection laid on it. */
  readonly note: (
    answer: readonly HostConnection[],
    previous: readonly HostConnection[],
  ) => readonly HostConnection[];
  /** This window's person dismisses the notice of a move that was answered. Nothing happens while the host still waits. */
  readonly dismiss: (plugin: string, key: string) => void;
  /** A person's Reconnect: the answer about the move they were shown, then this window's notice of that move goes and it connects. Rejects when the host refuses the answer. */
  readonly reconnect: (plugin: string, key: string, move: string) => Promise<ConnectOutcome>;
  /** Why a start of `entry` is not asked of the host: nothing unless it waits for a person. */
  readonly refusal: (entry: HostConnection | undefined) => ConnectOutcome | undefined;
  /** What stands in the place of the page at `route`; nothing for a page that is drawn. The very same element while its connection does not change. */
  readonly page: (
    entries: readonly PluginEntry[],
    known: ConnectionsState,
    route: TabRoute,
  ) => ReactElement | undefined;
  /** The question a plugin's Connect of a connection that waits asks, of `entry` as the store has it; nothing for another. */
  readonly ask: (
    questions: Questions,
    entry: HostConnection | undefined,
  ) => Promise<ConnectionVerbResultV1> | undefined;
  /**
   * Takes the window's tabs off the objects of a connection that moved: when this window first hears of it, and then whatever is opened while the notice stands, so that no tab, history or saved session of it names one when the notice is
   * dismissed.
   */
  readonly watch: (
    store: ConnectionsStore,
    tabs: TabsStore,
    plugins: PluginSource,
    panel?: Pick<PanelStore, 'sayMoved'>,
  ) => void;
};

/** `list` is the host's list as the window has it, `lay` stands another in its place, and `made` is told of this before the read it was made for is taken. */
export function createMoves(
  accept: ConnectionsApi['accept'],
  connect: ConnectionsStore['connect'],
  changed: ConnectionsStore['changed'],
  list: () => readonly HostConnection[],
  lay: (connections: readonly HostConnection[]) => void,
  made?: (moves: Moves) => void,
  /** What this window had seen when it was last open (`saved`; `made`: another window made it, see `SeenRecord`), and the keeping of what it sees now; none where that cannot be read. */
  record?: {
    readonly saved: Readonly<Record<string, SeenMove>>;
    readonly made: boolean;
    readonly write: SeenMoves['write'];
  },
): Moves {
  // By connection: the move this window's person has seen (none of one that waits), the address it knows as the connection's, and what it still has to tell.
  const moves = new Map<
    string,
    { seen: string; at: string | undefined; notice: MoveNotice | undefined }
  >();
  // Whether a tab of the window shows a page of the connection; `watch` says, before the first read is taken.
  let holds: (plugin: string, key: string) => boolean = () => false;
  let written = '';
  const keep = (): void => {
    if (record === undefined) {
      return;
    }

    // An entry of a connection that is neither listed nor shown by a tab says nothing any more.
    const seen = {
      ...Object.fromEntries(Object.entries(record.saved).filter(([id]) => holds(...partsOf(id)))),
      ...Object.fromEntries([...moves].map(([id, one]) => [id, { seen: one.seen, at: one.at }])),
    };
    const text = JSON.stringify(seen);
    if (text !== written) {
      written = text;
      record.write(seen);
    }
  };

  const notices = new WeakMap<HostConnection, ReactElement>();
  // What was listed before the first move had none.
  for (const { plugin, key } of list()) {
    moves.set(idOf(plugin, key), { seen: '', at: undefined, notice: undefined });
  }

  /** `entry` with what this window has to tell of its moves: a window that first reads an answered move has nothing to tell of it, and one that knew the connection before has, whoever answered. */
  const noted = (entry: HostConnection, before: HostConnection | undefined): HostConnection => {
    const id = idOf(entry.plugin, entry.key);
    const latest = entry.latest ?? '';
    const waiting = entry.moved !== undefined;
    let kept = moves.get(id);
    if (kept === undefined) {
      const was = record?.saved[id];
      // A window that comes back with pages of a connection whose move another one answered meanwhile never heard of it: it is told, once.
      const unheard =
        record !== undefined &&
        !record.made &&
        latest !== '' &&
        (was?.seen ?? '') !== latest &&
        holds(entry.plugin, entry.key);
      // A move that waits has an id nobody has seen: what was seen before stays seen, for when it is undone before anyone answers.
      moves.set(
        id,
        (kept = {
          seen: waiting || unheard ? (was?.seen ?? '') : latest,
          at: was?.at,
          notice: undefined,
        }),
      );
    }

    const to = addressOf(entry.labels);
    if (kept.seen === latest) {
      kept.notice = undefined;
      kept.at = to;
    } else if (kept.notice?.id !== latest || kept.notice.to !== to) {
      // What the host knows of a move is said while it waits, and stays with the notice.
      const cause = waiting ? entry.cause : kept.notice?.cause;
      kept.notice = {
        ...kept.notice,
        id: latest,
        from: kept.notice === undefined ? (addressOf(before?.labels) ?? kept.at) : kept.notice.from,
        to,
        cause,
      };
    }

    // A connection that waits says why in every list of it.
    const said = waiting ? { ...entry, reason: MOVED, face: MOVED_FACE } : entry;
    return kept.notice === undefined ? said : { ...said, notice: kept.notice };
  };

  const tell = (id: string, notice: MoveNotice | undefined): void => {
    lay(
      list().map((entry) => (idOf(entry.plugin, entry.key) === id ? { ...entry, notice } : entry)),
    );
  };

  /** This window's person dismisses the notice of a move that was answered. Nothing happens while the host still waits. */
  const dismiss = (plugin: string, key: string): void => {
    const id = idOf(plugin, key);
    const kept = moves.get(id);
    if (
      kept?.notice !== undefined &&
      !list().some((entry) => idOf(entry.plugin, entry.key) === id && entry.moved !== undefined)
    ) {
      kept.seen = kept.notice.id;
      kept.at = kept.notice.to;
      kept.notice = undefined;
      tell(id, undefined);
      keep();
    }
  };

  /** A person's Reconnect: the answer about the move they were shown, then this window's notice goes and it connects. Rejects when the host refuses the answer. */
  const reconnect = async (plugin: string, key: string, move: string): Promise<ConnectOutcome> => {
    try {
      await accept(plugin, key, move);
    } finally {
      // Accepted or moved again meanwhile: the list says which.
      await changed();
    }

    const notice = moves.get(idOf(plugin, key))?.notice;
    if (notice !== undefined && notice.id !== move) {
      // It moved again while the answer was on its way, and nobody has answered for that here.
      return { status: 'failed', state: 'failed', reason: MOVED, moved: true };
    }

    dismiss(plugin, key);
    return connect(plugin, key);
  };

  const moved: Moves = {
    note: (answer, previous) => {
      const before = new Map(previous.map((entry) => [idOf(entry.plugin, entry.key), entry]));
      const taken = answer.map((entry) => noted(entry, before.get(idOf(entry.plugin, entry.key))));
      keep();
      return taken;
    },
    dismiss,
    reconnect,
    refusal: (entry) =>
      entry?.moved === undefined
        ? undefined
        : { status: 'failed', state: 'failed', reason: MOVED, moved: true },
    page: (entries, known, route) => {
      const shown = shownConnectionOf(entries, route);
      const connection =
        shown === undefined
          ? undefined
          : known.connections.find(
              (one) =>
                one.plugin === shown.plugin && one.key === shown.key && one.notice !== undefined,
            );
      if (connection === undefined) {
        return undefined;
      }

      let drawn = notices.get(connection);
      if (drawn === undefined) {
        notices.set(
          connection,
          (drawn = <MovedNotice connection={connection} reconnect={reconnect} dismiss={dismiss} />),
        );
      }

      return drawn;
    },
    ask: (questions, entry): Promise<ConnectionVerbResultV1> | undefined => {
      const move = entry?.moved;
      if (entry === undefined || move === undefined) {
        return undefined;
      }

      const subject = {
        name: labelOf(entry),
        identity: connectionIdentity(entry),
        kind: 'Connection',
        meta: entry.detail,
        status: { role: MOVED_FACE.role, label: MOVED_FACE.word },
      };
      return questions.ask(
        {
          title: RECONNECT,
          icon: 'plug',
          tone: 'neutral',
          subject,
          message: `${movedWords(entry)} ${MOVED_ENDS}`,
          confirmLabel: RECONNECT,
        },
        async () => {
          try {
            const outcome = await reconnect(entry.plugin, entry.key, move);
            return outcome.status === 'connected'
              ? { ok: true }
              : { ok: false, reason: outcome.reason };
          } catch (error) {
            return { ok: false, reason: verbFailure(error, RECONNECT_FAILED) };
          }
        },
      );
    },
    watch: (store, tabs, plugins, panel) => {
      // Every page a tab of the window shows or can go back to: those in its history and in closed tabs too.
      holds = (plugin, key) => {
        const state = tabs.getSnapshot();
        const entries = plugins.getSnapshot();
        return [...Object.values(state.tabs), ...state.closed].some(({ location, history }) =>
          [location.route, ...history.entries].some((route) => {
            const shown = shownConnectionOf(entries, route);
            // A page of the plugin that names no connection may be read in this one.
            return shown === undefined
              ? route.kind !== 'extension-view' &&
                  route.plugin === plugin &&
                  connectionOf(route) === undefined
              : shown.plugin === plugin && shown.key === key;
          }),
        );
      };

      // The moves this window still has to tell, by connection.
      const owed = new Map<
        string,
        { readonly plugin: string; readonly key: string; readonly move: string }
      >();
      // `anew` as a move is first heard of: what a page of the connection kept in itself goes with it, once.
      const leave = (plugin: string, key: string, final: boolean, anew: boolean): void => {
        const entries = plugins.getSnapshot();
        const to = (route: TabRoute): TabRoute | undefined => {
          const shown = shownConnectionOf(entries, route);
          return shown?.plugin === plugin && shown.key === key
            ? leftAt(
                entries.find((entry) => entry.id === route.plugin),
                route,
                final,
              )
            : undefined;
        };

        if (anew) {
          dropConnectionDrafts(plugin, key);
        }

        const id = idOf(plugin, key);
        const kept = moves.get(id);
        if (
          tabs.apply((state, ctx) => reroute(state, ctx, to, anew)).length > 0 &&
          kept?.notice !== undefined &&
          kept.notice.discarded !== true
        ) {
          kept.notice = { ...kept.notice, discarded: true };
          tell(id, kept.notice);
        }
      };

      const again = (): void => {
        for (const { plugin, key } of owed.values()) {
          leave(plugin, key, false, false);
        }
      };

      store.subscribe(() => {
        for (const connection of store.getSnapshot().connections) {
          const { plugin, key, notice } = connection;
          const id = idOf(plugin, key);
          if (owed.get(id)?.move !== notice?.id) {
            if (notice === undefined) {
              owed.delete(id);
            } else {
              owed.set(id, { plugin, key, move: notice.id });
              // The shells and logs that the move ends say why, also once the notice is gone.
              panel?.sayMoved(plugin, key, movedSentence(connection));
            }

            leave(plugin, key, notice === undefined, notice !== undefined);
          }
        }
      });
      tabs.subscribe(again);
      plugins.subscribe(again);
    },
  };
  made?.(moved);
  return moved;
}
