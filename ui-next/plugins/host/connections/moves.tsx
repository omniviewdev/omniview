import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { Button, Notice } from '@omniviewdev/kit';
import type { ConnectionVerbResultV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { useState, type ReactElement } from 'react';
import { SCHEMA_LIST_PAGE } from '../../../../packages/omniviewdev-runtime/src/ui/contract/sidebarTargets';
import { useReportSettled, type Route } from '../../../shell';
import type { TabRoute } from '../../../shell/core/tabs';
import { reroute } from '../../../shell/core/tabs/reroute';
import {
  connectionOf,
  objectOf,
  pageOf,
  shownConnectionOf,
  textParamsOf,
} from '../context/contributions';
import { HOME_PAGE } from '../../../shell/hostPages';
import { HOST_PLUGIN } from '../../../shell/hostPages';
import { SelectionCleared } from '../pages/pageSelection';
import type { PluginEntry } from '../../loader/pluginStore';
import { SCHEMA_OBJECT_PAGE } from '../schemaPages/routes';
import type { ConnectionsApi, SeenMove, SeenMoves } from './api';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import type { ConnectOutcome, HostConnection, MoveNotice } from '../../../shell/connections/types';
import { movedElsewhere, verbFailure } from '../../../shell/connections/words';
import { dropConnectionDrafts } from '../../../shell/core/keptDrafts';
import { labelOf } from '../../../shell/connections/labels';
import type { Moves } from '../../../shell/connections/contracts';

// What a window does about a connection that now reaches another system, loaded the first time the host says one has moved. A window that knew the connection before draws none of its pages until its person dismisses the notice, whoever
// answered the host, and its tabs leave that cluster's objects, so that none of them ever shows, or acts on, the object of the same name on the other.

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

/** What names the system that a connection reaches, to a person: the account where the host calls it one (the label `account_id`), else the server's address. A plugin that does not know it labels none. */
const systemOf = ({ labels, reaches }: HostConnection): string | undefined =>
  reaches === 'account' ? labels?.account_id : addressOf(labels);

/**
 * That the connection points at another cluster (or what the host calls what it reaches), by its name. It may be the same one, and no more is said than that, where the host does not know what it reached before, and where a cluster's address is not known to differ:
 * its certificate can have been renewed, which the host cannot tell from another cluster. Anything else differs where the host says so.
 */
const movedSentence = (connection: HostConnection): string => {
  const { notice, reaches = 'cluster' } = connection;
  const name = labelOf(connection);
  const { from, to } = notice ?? {};
  const mayBeSame =
    reaches === 'cluster' && (from === undefined || to === undefined || from === to);
  return notice?.cause === 'replaced' || (notice?.cause !== 'unchecked' && !mayBeSame)
    ? `${name} now points at another ${reaches}.`
    : `Could not check whether ${name} is the same ${reaches}.`;
};

/** `movedSentence`, with the account or the address: the one it had too, where this window knew it. */
const movedWords = (connection: HostConnection): string => {
  const { notice, reaches } = connection;
  const moved = movedSentence(connection);
  const { from, to } = notice ?? {};
  // Nothing else tells it from the notice that the person has read.
  const again = notice?.again === true ? ' It changed again.' : '';
  if (reaches === 'account') {
    // The label is what the settings name. What signing in found can be another one.
    const now = notice?.cause === 'replaced' ? undefined : to;
    if (from !== undefined && from !== to) {
      return `${moved} Was ${from}${now === undefined ? '' : `, now ${now}`}.${again}`;
    }

    return from === undefined && now !== undefined
      ? `${moved} The account is now ${now}.${again}`
      : `${moved}${again}`;
  }

  if (to === undefined) {
    return `${moved}${again}`;
  }

  if (from !== undefined && from !== to) {
    return `${moved} Was ${from}, now ${to}.`;
  }

  return `${moved} Its address is ${from === undefined ? 'now' : 'still'} ${to}.`;
};

const idOf = (plugin: string, key: string): string => JSON.stringify([plugin, key]);
const partsOf = (id: string): [string, string] => {
  const parts: unknown = JSON.parse(id);
  return Array.isArray(parts) ? [String(parts[0]), String(parts[1])] : ['', ''];
};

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
  // By connection: the move this window's person has seen (none of one that waits), the address it knows as the connection's (or the `account`), and what it still has to tell.
  const moves = new Map<
    string,
    { seen: string; at: string | undefined; account: boolean; notice: MoveNotice | undefined }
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
      ...Object.fromEntries(
        [...moves].map(([id, one]) => [
          id,
          { seen: one.seen, at: one.at, ...(one.account ? { account: true as const } : {}) },
        ]),
      ),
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
    moves.set(idOf(plugin, key), { seen: '', at: undefined, account: false, notice: undefined });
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
          account: was?.account === true,
          notice: undefined,
        }),
      );
    }

    // An address is no name of an account, nor the other way round: what was known by the other word is not said.
    const account = entry.reaches === 'account';
    if (kept.account !== account) {
      kept.account = account;
      kept.at = undefined;
      kept.notice = kept.notice === undefined ? undefined : { ...kept.notice, from: undefined };
    }

    const to = systemOf(entry);
    if (kept.seen === latest) {
      kept.notice = undefined;
      kept.at = to;
    } else if (kept.notice?.id !== latest || kept.notice.to !== to) {
      // What the host knows of a move is said while it waits, and stays with the notice.
      const cause = waiting ? entry.cause : kept.notice?.cause;
      kept.notice = {
        ...kept.notice,
        id: latest,
        from:
          kept.notice === undefined
            ? ((before === undefined
                ? undefined
                : systemOf({ ...before, reaches: entry.reaches })) ?? kept.at)
            : kept.notice.from,
        to,
        cause,
        ...(kept.notice !== undefined &&
        kept.notice.id !== latest &&
        (to === undefined || kept.notice.to === to || cause === 'replaced')
          ? { again: true as const }
          : {}),
      };
    }

    // A connection that waits says why in every list of it.
    const said = waiting
      ? { ...entry, reason: movedElsewhere(entry.reaches), face: MOVED_FACE }
      : entry;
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
      const reaches = list().find((one) => one.plugin === plugin && one.key === key)?.reaches;
      return { status: 'failed', state: 'failed', reason: movedElsewhere(reaches), moved: true };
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
        : { status: 'failed', state: 'failed', reason: movedElsewhere(entry.reaches), moved: true },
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
          of: entry,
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
