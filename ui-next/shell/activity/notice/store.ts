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

/** A run whose notice is not settled: it ended, or its question is open. */
type Pending = { readonly question: boolean; due: number; tries: number };

const keyOf = (row: Operation): string => row.attempt?.id ?? row.id;
const NOBODY: ReadonlySet<string> = new Set();
/** After it was held, or came back in sight, a success has at least this long. */
const GRACE = 2000;

const sameNotice = (a: RunNotice | undefined, b: RunNotice | undefined): boolean => a === b ||
  (a !== undefined && b !== undefined && a.class === b.class && lineOf(a) === lineOf(b) && a.rows.length === b.rows.length && a.rows.every((row, index) => row === b.rows[index]));
const sameSet = (a: ReadonlySet<string>, b: ReadonlySet<string>): boolean => a.size === b.size && [...a].every((id) => b.has(id));

/**
 * The one notice of this window. A run is told of when it ends while the window follows it, so what had ended before, also before a reload, is never news. Which window tells is the host's to say (`take`), once for each end and each question.
 */
export function createRunNotices({ operations, take, inSight, open }: RunNoticesDeps): RunNoticesStore {
  const listeners = new Set<() => void>();
  /** Whether each run was going on when it was last seen. */
  let active = new Map<string, boolean>();
  const pending = new Map<string, Pending>();
  /** The runs whose question was open when they were last seen. */
  const asked = new Set<string>();
  /** What the notice is of, and whether it is of its question. */
  const standing = new Map<string, boolean>();
  /** The ends that this window told of, on screen or by its notice. */
  const mine = new Set<string>();
  /** Told when `mine` may have more. */
  const waiting = new Set<() => void>();
  let notice: RunNotice | undefined;
  let told = NOBODY;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let expiry: ReturnType<typeof setTimeout> | undefined;
  let left = 0;
  let from = 0;
  let isHeld = false;
  let isAttached = false;

  const rowsByKey = (): Map<string, Operation> => new Map(operations.getSnapshot().rows.map((row) => [keyOf(row), row]));

  const stopClock = (): void => {
    if (expiry !== undefined) {
      clearTimeout(expiry);
      expiry = undefined;
      left = Math.max(GRACE, left - (Date.now() - from));
    }
  };

  const runClock = (): void => {
    if (expiry !== undefined || notice === undefined || notice.stays || isHeld || document.visibilityState === 'hidden') {
      return;
    }

    from = Date.now();
    expiry = setTimeout(() => {
      expiry = undefined;
      standing.clear();
      publish();
    }, left);
  };

  function publish(): void {
    const rows = rowsByKey();
    for (const [key, isQuestion] of standing) {
      const row = rows.get(key);
      const kind = row === undefined ? undefined : classOf(row);
      if (row === undefined || kind === undefined || isQuestion !== (kind === 'asks') || ((kind === 'failed' || kind === 'unknown') && row.unread === undefined)) {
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
    for (const [key, { question, tries }] of pending) {
      const row = rows.get(key);
      if (!question && tries === 0 && row !== undefined) {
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
        stopClock();
        left = NOTICE_TIMES.shown;
      }

      runClock();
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
      }, Math.max(0, due - Date.now()));
    }
  };

  async function ask(): Promise<void> {
    const now = Date.now();
    const isDue = [...pending.values()].some((one) => !one.question && one.due <= now);
    await Promise.all([false, true].map(async (question) => {
      // What ended since the first of them is told with it.
      const ids = [...pending].filter(([, one]) => one.question === question && (one.due <= now || (!question && isDue && one.tries === 0))).map(([key]) => key);
      if (ids.length === 0 || take === undefined) {
        return;
      }

      for (const key of ids) {
        const one = pending.get(key);
        if (one !== undefined) {
          one.due = Infinity;
        }
      }

      const turns = await take(ids, question, document.hasFocus()).catch((error: unknown): NoticeTurns => {
        console.warn('The host did not say which window tells of a run', error);
        return { mine: [], later: [] };
      });
      const rows = rowsByKey();
      for (const key of ids) {
        const one = pending.get(key);
        if (one?.question !== question) {
          continue;
        }

        const row = rows.get(key);
        if (turns.later.includes(key) && one.tries + 1 < NOTICE_TIMES.tries) {
          one.tries += 1;
          one.due = Date.now() + NOTICE_TIMES.again;
          continue;
        }

        pending.delete(key);
        if (turns.mine.includes(key) && row !== undefined) {
          if (!question) {
            mine.add(key);
          }

          if (!inSight(row)) {
            standing.set(key, question);
          }
        }
      }
    }));
    for (const wake of [...waiting]) {
      wake();
    }

    publish();
    schedule();
  }

  function read(): void {
    const next = new Map<string, boolean>();
    const now = Date.now();
    for (const row of operations.getSnapshot().rows) {
      if (row.batch?.kind === 'child') {
        continue;
      }

      const key = keyOf(row);
      next.set(key, row.active);
      const waits = pending.get(key);
      if (row.asks) {
        if (!asked.has(key)) {
          asked.add(key);
          pending.set(key, { question: true, due: now + NOTICE_TIMES.asks, tries: 0 });
        }

        continue;
      }

      asked.delete(key);
      if (waits?.question === true) {
        pending.delete(key);
      }

      if (active.get(key) === true && !row.active && classOf(row) !== undefined) {
        pending.set(key, { question: false, due: now + NOTICE_TIMES.gather, tries: 0 });
      }
    }

    for (const key of [...pending.keys(), ...asked, ...mine]) {
      if (!next.has(key)) {
        pending.delete(key);
        asked.delete(key);
        mine.delete(key);
      }
    }

    active = next;
    publish();
    schedule();
  }

  const drop = (of: RunNotice): void => {
    for (const row of of.rows) {
      standing.delete(keyOf(row));
    }

    publish();
  };

  const onVisible = (): void => {
    stopClock();
    runClock();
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
      document.addEventListener('visibilitychange', onVisible);
      read();
      return () => {
        isAttached = false;
        stop();
        document.removeEventListener('visibilitychange', onVisible);
        clearTimeout(timer);
        stopClock();
      };
    },
    open: (of, event) => {
      const [first, second] = of.rows;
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
      drop(of);
      if (seen.length > 0) {
        void operations.markRead(seen);
      }
    },
    hold: (on) => {
      isHeld = on;
      stopClock();
      runClock();
    },
    tells: async (plugin, since) => {
      const candidates = (): string[] => operations.getSnapshot().rows
        .filter((row) => row.source.id === plugin && row.actorLabel === 'You' && row.batch?.kind !== 'child' && row.startedAt >= since).map(keyOf);
      const isTold = (): boolean => candidates().some((key) => mine.has(key));
      if (take === undefined || candidates().length === 0 || isTold()) {
        return isTold();
      }

      return new Promise((done) => {
        const settle = (): void => {
          waiting.delete(look);
          clearTimeout(end);
          done(isTold());
        };

        const look = (): void => {
          if (isTold()) {
            settle();
          }
        };

        const end = setTimeout(settle, NOTICE_TIMES.gather + 1000);
        waiting.add(look);
      });
    },
  };
}
