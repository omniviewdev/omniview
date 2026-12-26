import type { RunNotices } from '../../notices/host';
import type { ActivityFeed, NoticeTurns } from '../../panel/activity';
import type { Operation, Operations } from '../../panel/operations/types';
import type { OpenSubject } from '../../panel/subject';
import { OPERATIONS_PAGE } from '../page/route';
import { classOf, lineOf, NOTICE_TIMES, noticeOf, type RunNotice } from './model';

export type RunNoticesDeps = {
  readonly operations: Pick<Operations, 'getSnapshot' | 'subscribe' | 'markRead' | 'answer'>;
  /** Absent: the window tells of no run. */
  readonly take: ActivityFeed['takeNotices'];
  /** The plugins whose notices the person has muted. What a person started with one is still told: they wait for it. */
  readonly muted: { readonly has: (plugin: string) => boolean; readonly subscribe: (listener: () => void) => () => void };
  /** Whether the run is on screen in this window. */
  readonly inSight: (row: Operation) => boolean;
  readonly open: OpenSubject;
};

export type RunNoticesStore = RunNotices & {
  /** Follows the runs until the returned function is called. */
  readonly attach: () => () => void;
  /** Whether this window tells of a run of `plugin` that a person began since `since` and that failed. Answers when that is known. */
  readonly tells: (plugin: string, since: number) => Promise<boolean>;
};

/** What a run is told of: its end, its open question, or that it stalled. */
const MATTERS = ['end', 'question', 'stall'] as const;
type Matter = (typeof MATTERS)[number];
const matterOf = (row: Operation): Matter => (row.asks === true ? 'question' : row.active ? 'stall' : 'end');

/** A run whose notice is not settled. */
type Pending = { readonly of: Matter; /** By the clock that nobody can set. */ due: number; tries: number; /** The host is being asked. */ out: boolean };

const keyOf = (row: Operation): string => row.attempt?.id ?? row.id;
const NOBODY: ReadonlySet<string> = new Set();
/** How long the bar goes on to only count a run whose notice was closed, or opened, while the word that it was seen comes back. */
const SETTLES = 3000;

const sameNotice = (a: RunNotice | undefined, b: RunNotice | undefined): boolean => a === b ||
  (a !== undefined && b !== undefined && a.class === b.class && lineOf(a) === lineOf(b) && a.rows.length === b.rows.length && a.rows.every((row, index) => row === b.rows[index]));
const sameSet = (a: ReadonlySet<string>, b: ReadonlySet<string>): boolean => a.size === b.size && [...a].every((id) => b.has(id));

/**
 * The one notice of this window. A run is told of when it ends while the window follows it, so what had ended before, also before a reload, is never news. Which window tells is the host's to say (`take`), once for each end and each question.
 */
export function createRunNotices({ operations, take, muted, inSight, open }: RunNoticesDeps): RunNoticesStore {
  const listeners = new Set<() => void>();
  /** Whether each run was going on when it was last seen. */
  let active = new Map<string, boolean>();
  const pending = new Map<string, Pending>();
  /** The runs whose question was open when they were last seen. */
  const asked = new Set<string>();
  /** The runs that have stalled, whether they go on or not: a run is told of as stalled once. */
  const stalled = new Set<string>();
  /** What the notice is of. */
  const standing = new Map<string, Matter>();
  /** The ends that this window told of, on screen or by its notice. */
  const mine = new Set<string>();
  /** Told when `mine` may have more. */
  const waiting = new Set<() => void>();
  let notice: RunNotice | undefined;
  let told = NOBODY;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let expiry: ReturnType<typeof setTimeout> | undefined;
  /** What has the notice now. */
  const holders = new Set<'pointer' | 'focus'>();
  /** Runs that the person has just dealt with here. */
  const settling = new Map<string, ReturnType<typeof setTimeout>>();
  let isAttached = false;

  const rowsByKey = (): Map<string, Operation> => new Map(operations.getSnapshot().rows.map((row) => [keyOf(row), row]));

  const isVisible = (): boolean => document.visibilityState !== 'hidden';

  /** A success has its whole time each time that it is let go of, or that the window comes back in sight. */
  const wind = (): void => {
    clearTimeout(expiry);
    if (notice === undefined || notice.stays || holders.size > 0 || !isVisible()) {
      return;
    }

    expiry = setTimeout(() => {
      standing.clear();
      publish();
    }, NOTICE_TIMES.shown);
  };

  const isSeen = (row: Operation): boolean => {
    const kind = classOf(row);
    return kind === undefined || ((kind === 'failed' || kind === 'unknown') && row.unread === undefined);
  };

  const isSilent = (row: Operation): boolean => row.own && muted.has(row.source.id);

  function publish(): void {
    const rows = rowsByKey();
    for (const [key, matter] of standing) {
      const row = rows.get(key);
      if (row === undefined || isSeen(row) || isSilent(row) || matter !== matterOf(row)) {
        standing.delete(key);
      }
    }

    const next = noticeOf([...standing.keys()].flatMap((key) => rows.get(key) ?? []));
    const shown = new Set(next?.rows.map(keyOf));
    for (const key of standing.keys()) {
      if (!shown.has(key)) {
        standing.delete(key); // A success beside what a person has to look at is not told later either.
      }
    }

    const names = new Set(next?.rows.map((row) => row.id));
    for (const [key, { of, tries }] of pending) {
      const row = rows.get(key);
      if (of === 'end' && tries <= 1 && row !== undefined) {
        names.add(row.id);
      }
    }

    for (const key of settling.keys()) {
      const row = rows.get(key);
      if (row !== undefined && !isSeen(row)) {
        names.add(row.id);
      }
    }

    const isSame = sameNotice(notice, next);
    if (isSame && sameSet(told, names)) {
      return;
    }

    if (!isSame) {
      const isAnother = notice?.stays !== false || next?.stays !== false || notice.rows[0] !== next.rows[0];
      notice = next;
      if (isAnother) {
        wind();
      }
    }

    told = sameSet(told, names) ? told : names;
    for (const listener of [...listeners]) {
      listener();
    }
  }

  const schedule = (): void => {
    clearTimeout(timer);
    timer = undefined;
    const due = Math.min(...[...pending.values()].map((one) => one.due));
    if (isAttached && due !== Infinity) {
      timer = setTimeout(() => {
        void ask();
      }, Math.max(0, due - performance.now()));
    }
  };

  async function turnsOf(ids: readonly string[], question: boolean, inView: boolean): Promise<NoticeTurns> {
    if (take === undefined) {
      return { mine: [], later: [] };
    }

    const parts = Array.from({ length: Math.ceil(ids.length / NOTICE_TIMES.most) }, (_, index) => ids.slice(index * NOTICE_TIMES.most, (index + 1) * NOTICE_TIMES.most));
    const answers = await Promise.all(parts.map(async (part) => take(part, question, inView, inView && document.hasFocus()).catch((error: unknown): NoticeTurns => {
      console.warn('The host did not say which window tells of a run', error);
      return { mine: [], later: part };
    })));
    return { mine: answers.flatMap((answer) => answer.mine), later: answers.flatMap((answer) => answer.later) };
  }

  /** Forgets what is no news any more. */
  function sweep(): void {
    const rows = rowsByKey();
    for (const key of [...pending.keys()]) {
      const row = rows.get(key);
      if (row === undefined || isSeen(row) || isSilent(row)) {
        pending.delete(key);
      }
    }
  }

  async function ask(): Promise<void> {
    const now = performance.now();
    sweep();

    const isDue = [...pending.values()].some((one) => one.of === 'end' && one.due <= now);
    const inView = isVisible();
    await Promise.all(MATTERS.map(async (matter) => {
      // What ended since the first of them is told with it.
      const ids = [...pending].filter(([, one]) => one.of === matter && (one.due <= now || (matter === 'end' && isDue && !one.out && one.tries === 0))).map(([key]) => key);
      if (ids.length === 0) {
        return;
      }

      for (const key of ids) {
        const one = pending.get(key);
        if (one !== undefined) {
          one.due = Infinity;
          one.out = true;
        }
      }

      const turns = await turnsOf(ids, matter === 'question', inView);
      const later = new Set(turns.later);
      const own = new Set(turns.mine);
      const rows = rowsByKey();
      for (const key of ids) {
        const one = pending.get(key);
        if (one?.of !== matter) {
          continue;
        }

        const row = rows.get(key);
        const wait = NOTICE_TIMES.again[one.tries];
        if (later.has(key) && row !== undefined && (inView ? wait !== undefined : classOf(row) !== 'ended')) {
          one.out = false;
          one.tries += 1;
          // Out of sight it waits for the window to come back, which `onVisible` tells.
          one.due = !inView && !isVisible() ? Infinity : performance.now() + (wait ?? 0);
          continue;
        }

        pending.delete(key);
        if (own.has(key) && row !== undefined) {
          if (matter === 'end') {
            mine.add(key);
          }

          if (!inSight(row)) {
            standing.set(key, matter);
          }
        }
      }
    }));
    changed();
  }

  function changed(): void {
    publish();
    schedule();
    for (const wake of [...waiting]) {
      wake();
    }
  }

  function read(): void {
    const next = new Map<string, boolean>();
    const now = performance.now();
    for (const row of operations.getSnapshot().rows) {
      if (row.batch?.kind === 'child' && !row.batch.outlived) {
        continue;
      }

      const key = keyOf(row);
      next.set(key, row.active);
      const waits = pending.get(key);
      if (row.asks) {
        if (!asked.has(key)) {
          asked.add(key);
          if (!isSilent(row)) {
            pending.set(key, { of: 'question', due: now + NOTICE_TIMES.asks, tries: 0, out: false });
          }
        }

        continue;
      }

      asked.delete(key);
      if (waits?.of === 'question') {
        pending.delete(key);
      }

      if (classOf(row) === 'look') {
        if (!stalled.has(key)) {
          stalled.add(key);
          if (!isSilent(row)) {
            pending.set(key, { of: 'stall', due: now + NOTICE_TIMES.stalled, tries: 0, out: false });
          }
        }
      } else if (waits?.of === 'stall') {
        // It went on before anybody was told.
        pending.delete(key);
        stalled.delete(key);
      }

      if (active.get(key) === true && !row.active && classOf(row) !== undefined && !isSilent(row)) {
        pending.set(key, { of: 'end', due: now + NOTICE_TIMES.gather, tries: 0, out: false });
      }
    }

    for (const key of [...pending.keys(), ...asked, ...stalled, ...mine]) {
      if (!next.has(key)) {
        pending.delete(key);
        asked.delete(key);
        stalled.delete(key);
        mine.delete(key);
      }
    }

    active = next;
    changed();
  }

  const drop = (of: RunNotice): void => {
    for (const row of of.rows) {
      standing.delete(keyOf(row));
    }

    publish();
  };

  const onVisible = (): void => {
    wind();
    if (isVisible()) {
      for (const one of pending.values()) {
        if (one.due === Infinity && !one.out) {
          one.due = performance.now();
          one.tries = 1;
        }
      }

      schedule();
    }
  };

  /** The bar does not name for a moment what the person has just dealt with. */
  const settle = (rows: readonly Operation[]): void => {
    for (const key of rows.map(keyOf)) {
      clearTimeout(settling.get(key));
      settling.set(key, setTimeout(() => {
        settling.delete(key);
        publish();
      }, SETTLES));
    }
  };

  return {
    getSnapshot: () => notice,
    told: () => told,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    attach: () => {
      if (take === undefined) {
        return () => undefined;
      }

      isAttached = true;
      const stop = operations.subscribe(read);
      // What a mute takes away does not come back with its end.
      const stopMuted = muted.subscribe(() => {
        sweep();
        changed();
      });
      document.addEventListener('visibilitychange', onVisible);
      read();
      return () => {
        isAttached = false;
        stop();
        stopMuted();
        document.removeEventListener('visibilitychange', onVisible);
        clearTimeout(timer);
        clearTimeout(expiry);
        settling.forEach(clearTimeout);
        settling.clear();
      };
    },
    open: (of, event) => {
      const [first, second] = of.rows;
      settle(of.rows);
      drop(of);
      open({ kind: 'host', page: OPERATIONS_PAGE, params: first === undefined || second !== undefined ? undefined : { id: first.id } }, event);
    },
    answer: ({ rows: [first] }) => {
      if (first !== undefined) {
        void operations.answer(first.id);
      }
    },
    close: (of) => {
      const seen = of.rows.filter((row) => row.unread !== undefined).map(keyOf);
      settle(of.rows);
      drop(of);
      if (seen.length > 0) {
        void operations.markRead(seen);
      }
    },
    hold: (by, on) => {
      if (on) {
        holders.add(by);
      } else {
        holders.delete(by);
      }

      wind();
    },
    tells: async (plugin, since) => {
      const candidates = (): string[] => operations.getSnapshot().rows
        .filter((row) => row.source.id === plugin && row.actorLabel === 'You' && row.batch?.kind !== 'child' && row.startedAt >= since).map(keyOf);
      const isTold = (): boolean => candidates().some((key) => mine.has(key));
      const isSettled = (): boolean => isTold() || !candidates().some((key) => active.get(key) === true || pending.has(key));
      if (take === undefined || isSettled()) {
        return isTold();
      }

      return new Promise((done) => {
        const settle = (): void => {
          waiting.delete(look);
          clearTimeout(end);
          done(isTold());
        };

        const look = (): void => {
          if (isSettled()) {
            settle();
          }
        };

        const end = setTimeout(settle, NOTICE_TIMES.gather + 1000);
        waiting.add(look);
      });
    },
  };
}
