import type { SearchAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { ToolBadge } from '../../../shell/panel/badge';
import { badgeOf, UNSEARCHED } from '../../../shell/panel/problems/model';
import type { Fixes, Severity } from '../../../shell/panel/problems/types';
import type { Subject } from '../../../shell/panel/subject';
import type { ProblemsApi } from './api';
import { reading, withLimit } from './reading';

// What a window needs of the host's list of problems before anybody opens it: the badge of the tool's tab, and the publication of what only the window knows (a plugin whose interface did not load, the activity
// service it cannot observe, extensions it refused). The list itself (`./list.ts`) is loaded with the tool's body.

/** The sources a window may publish. */
export type WindowSource = 'plugins' | 'activity' | 'extensions';

/** One row a window says, before the host lists it. */
export type Published = {
  readonly key: string;
  readonly severity: Severity;
  readonly label: string;
  readonly title: string;
  readonly source: { readonly id: string; readonly name: string };
  readonly target: string | undefined;
  readonly subject: Subject | undefined;
};

/** What each answer of the host says of its whole list. */
export type Counted = Pick<
  SearchAnswer,
  'open' | 'worst' | 'resolved' | 'unread' | 'lost' | 'lostConnections'
>;

/** How long a connection is lost before the tab says so: a short restart does not flash. */
const LOST_AFTER_MS = 5000;

export type HostProblems = {
  /** What the tool's tab carries, whether something resolved and whether something was not read, and, exactly while the tab has its quiet dot, the connections that are lost, each as its plugin and its key with a line break between; the same object until it says another thing. */
  readonly getSnapshot: () => {
    readonly badge: ToolBadge | undefined;
    readonly resolved?: boolean | undefined;
    readonly unread?: boolean | undefined;
    readonly lost?: readonly string[] | undefined;
  };
  /** Called after each change of what the tab carries. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Reads the badge and follows the host's changes until the function it answers is called. */
  readonly attach: () => () => void;
  /** Replaces what this window says of one of its sources. */
  readonly publish: (source: WindowSource, rows: readonly Published[]) => void;
  /** The commands offered for firing alerts, by the id of each alert's record. */
  readonly fixes: (byRecord: ReadonlyMap<string, Fixes>) => void;
  /** A name changed, of a plugin or a connection: what names one is made again. */
  readonly renamed: () => void;

  // What the list is made from.
  readonly api: ProblemsApi | undefined;
  readonly nameOfPlugin: (plugin: string) => string;
  /** What the window calls a connection, or nothing where it has no name for it. */
  readonly nameOfConnection: (plugin: string, connection: string) => string | undefined;
  /** The connections that are being made: what will be found of them is not known yet. */
  readonly connecting: () => ReadonlyArray<{
    readonly plugin: string;
    readonly connection: string;
  }>;
  readonly offered: () => ReadonlyMap<string, Fixes>;
  /** Calls `changed` when the host's list may be another, and `made` when only what the window adds to its rows is. While `counts` says yes, the follower's own answers count for the tab (`counted`), and nothing else is asked for it. */
  readonly follow: (changed: () => void, made: () => void, counts?: () => boolean) => () => void;
  /** What an answer says of the whole list, whatever it was asked: the tab and the list then say one number, at one time. */
  readonly counted: (found: Counted) => void;
  /** The list was not read, so its answers no longer count for the tab: the host is asked for it. */
  readonly recount: () => void;
};

/** The bounds in bytes of what a window publishes, which the host would else refuse whole. */
const MAX = { rows: 500, key: 256, label: 256, title: 2048, name: 128 } as const;

const encoder = new TextEncoder();

/** The start of `text` that is at most `bytes` long. */
function within(text: string, bytes: number): string {
  // A unit of UTF-16 is at most three bytes of UTF-8.
  if (text.length * 3 <= bytes) {
    return text;
  }

  const room = new Uint8Array(bytes);
  return text.slice(0, encoder.encodeInto(text, room).read);
}

/** The body of one publication of a window. */
export function publication(source: WindowSource, rows: readonly Published[]): string {
  return JSON.stringify({
    source,
    rows: rows.slice(0, MAX.rows).map((row) => {
      const { subject } = row;
      return {
        key: within(row.key, MAX.key),
        severity: row.severity,
        label: within(row.label, MAX.label),
        title: within(row.title, MAX.title),
        sourceName: within(row.source.name, MAX.name),
        targetName: within(row.target ?? '', MAX.name),
        subject:
          subject === undefined || subject.kind === 'resource'
            ? {}
            : subject.kind === 'host'
              ? { kind: 'page', page: subject.page }
              : subject,
      };
    }),
    gone: [],
  });
}

/** With no `api` the window has no problems service: nothing is read or told, and the tool says nothing. */
export function createHostProblems(
  api: ProblemsApi | undefined,
  nameOfPlugin: (plugin: string) => string,
  nameOfConnection: HostProblems['nameOfConnection'],
  connecting: HostProblems['connecting'] = () => [],
): HostProblems {
  const listeners = new Set<() => void>();
  const followers = new Set<{
    readonly changed: () => void;
    readonly made: () => void;
    readonly counts: (() => boolean) | undefined;
  }>();
  let snapshot: ReturnType<HostProblems['getSnapshot']> = { badge: undefined };
  let attached = false;
  let offered: ReadonlyMap<string, Fixes> = new Map();

  /** The latest answer, the loss that it told, and whether that has lasted long enough for the tab to say it. */
  let answered: Counted | undefined;
  let lost: string | undefined;
  let lasted = false;
  let lasting: ReturnType<typeof setTimeout> | undefined;

  function counted(found: Counted): void {
    answered = found;
    const since = found.lost === '' ? undefined : found.lost;
    if (since !== lost) {
      lost = since;
      clearTimeout(lasting);
      // From the beginning that the host tells, so that a window that was loaded again does not begin anew. One that lies ahead, as after a clock was set back, is waited for once, from now.
      const wait =
        since === undefined
          ? 0
          : Math.min(Date.parse(since) + LOST_AFTER_MS - Date.now(), LOST_AFTER_MS);
      lasted = since !== undefined && wait <= 0;
      if (wait > 0) {
        lasting = setTimeout(() => {
          lasted = true;
          say();
        }, wait);
      }
    }

    say();
  }

  function say(): void {
    const found = answered;
    if (found === undefined) {
      return;
    }

    const after = {
      badge: badgeOf(found.open, found.worst, lasted),
      resolved: found.resolved,
      unread: found.unread,
      lost: lasted
        ? found.lostConnections?.map((one) => `${one.plugin}\n${one.connection}`)
        : undefined,
    };
    if (JSON.stringify(after) === JSON.stringify(snapshot)) {
      return;
    }

    snapshot = after;
    for (const listener of [...listeners]) {
      listener();
    }
  }

  const isCounted = (): boolean => [...followers].some((follower) => follower.counts?.() === true);
  const badge = reading(async () => {
    if (!attached || api === undefined || isCounted()) {
      return;
    }

    const found = await api.search(JSON.stringify({ query: UNSEARCHED, limit: 1, causes: true }));
    // The list can have answered meanwhile: its answer is the later one.
    if (found !== null && !isCounted()) {
      counted(found);
    }
  });

  /** What each source of this window says, and what the host was last told of it. */
  const said = new Map<
    WindowSource,
    { latest: string; told: string | undefined; telling: boolean }
  >();
  /** How often the window reached its host again: a publication answered across that was told to a host that is gone. */
  let reconnects = 0;

  async function tell(source: WindowSource): Promise<void> {
    const state = said.get(source);
    if (state === undefined || state.telling || !attached || api === undefined) {
      return;
    }

    state.telling = true;
    while (state.latest !== state.told && attached) {
      const body = state.latest;
      const to = reconnects;
      try {
        await withLimit(api.publish(body));
        if (to === reconnects) {
          state.told = body;
        }
      } catch (error) {
        // It is told again with the next change, of the list or of what the window says.
        console.error('[problems] could not publish what the window knows', error);
        break;
      }
    }

    state.telling = false;
  }

  function changed(): void {
    void badge();
    for (const follower of [...followers]) {
      follower.changed();
    }

    for (const source of said.keys()) {
      void tell(source);
    }
  }

  function made(): void {
    for (const follower of [...followers]) {
      follower.made();
    }
  }

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    attach: () => {
      attached = true;
      // A host that the window reconnected to may be another one, which holds nothing the window said.
      const stop = api?.onChange(changed, () => {
        reconnects += 1;
        for (const state of said.values()) {
          state.told = undefined;
        }

        changed();
      });
      changed();
      return () => {
        attached = false;
        clearTimeout(lasting);
        lost = undefined;
        lasted = false;
        stop?.();
      };
    },
    publish: (source, rows) => {
      const latest = publication(source, rows);
      const state = said.get(source);
      if (state === undefined) {
        // A source that has nothing to say has nothing to take back.
        if (rows.length === 0) {
          return;
        }

        said.set(source, { latest, told: undefined, telling: false });
      } else {
        state.latest = latest;
      }

      void tell(source);
    },
    fixes: (byRecord) => {
      offered = byRecord;
      made();
    },
    renamed: made,
    api,
    nameOfPlugin,
    nameOfConnection,
    connecting,
    offered: () => offered,
    counted,
    recount: () => {
      void badge();
    },
    follow: (onChanged, onMade, counts) => {
      const follower = { changed: onChanged, made: onMade, counts };
      followers.add(follower);
      return () => {
        followers.delete(follower);
        // Its last read may not have ended, and was the only one that was to count.
        if (counts !== undefined) {
          void badge();
        }
      };
    },
  };
}
