import type { NoticesStore, RunRow, RunSource } from '../../core/notices';
import type { ToldRuns } from '../../notices/host';
import type { ActivityFeed, NoticeTurns } from '../../panel/activity';
import type { Operation, Operations } from '../../panel/operations/types';
import { ANSWER } from '../../panel/operations/words';
import { OPERATIONS_PAGE } from '../page/route';
import { isOpenFailure } from '../model';
import { classOf, isMember, listedAs, NOTICE_TIMES, said, saidOf, type NoticeClass } from './model';
import { sourceOf } from '../unseen';

export type RunTellerDeps = {
  readonly operations: Pick<
    Operations,
    'getSnapshot' | 'subscribe' | 'markRead' | 'clear' | 'restore' | 'answer'
  >;
  readonly notices: Pick<NoticesStore, 'drawRuns' | 'toastRun' | 'subscribe' | 'getSnapshot'>;
  /** Absent: the window tells of no run. */
  readonly take: ActivityFeed['takeNotices'];
  /** So many runs could not be cleared, or brought back. */
  readonly refused: (count: number, what: 'clear' | 'undo') => void;
  /** Whether the run is on screen in this window. */
  readonly inSight: (row: Operation) => boolean;
};

export type RunTeller = ToldRuns & {
  /** Follows the runs until the returned function is called. */
  readonly attach: () => () => void;
  /** Whether this window tells of a run of `plugin` that a person began since `since` and that failed. Answers when that is known. */
  readonly tells: (plugin: string, since: number) => Promise<boolean>;
  /** Whether this window has the run as failed, by the id of its record. Answers when its end is here, or does not come. */
  readonly tellsEnd: (id: string) => Promise<boolean>;
};

/** What a run is told of: its end, its open question, or that it stalled. */
const MATTERS = ['end', 'question', 'stall'] as const;
type Matter = (typeof MATTERS)[number];

/** A run whose toast is not settled. */
type Pending = {
  readonly of: Matter;
  /** By the clock that nobody can set. */ due: number;
  tries: number;
  /** The host is being asked. */ out: boolean;
};

const idOf = (row: Operation): string => row.attempt?.id ?? row.id;
const NOBODY: ReadonlySet<string> = new Set();
const sameSet = (a: ReadonlySet<string>, b: ReadonlySet<string>): boolean =>
  a.size === b.size && [...a].every((id) => b.has(id));

/**
 * The runs as the toasts and the bell's list draw them (`NoticesStore.drawRuns`). The activity service has them, with their read mark, and nothing of them is kept here: what failed, or asks, is a row for as long as it does, in every window and after a restart.
 * A toast is for what happens while the window follows it, so what had ended before, also before a reload, has none. Which window raises it is the host's to say (`take`), once for each end, each question and the first time that it stalls.
 */
export function createRunTeller({
  operations,
  notices,
  take,
  refused,
  inSight,
}: RunTellerDeps): RunTeller {
  const drawers = new Set<() => void>();
  const listeners = new Set<() => void>();
  /** Whether each run was going on when it was last seen. */
  let active = new Map<string, boolean>();
  const pending = new Map<string, Pending>();
  /** The runs whose question was open when they were last seen. */
  const asked = new Set<string>();
  /** The runs that have stalled, whether they go on or not: a run is told of as stalled once. */
  const stalled = new Set<string>();
  /** The ends that this window told of, on screen or by a toast. */
  const mine = new Set<string>();
  /** Told when `mine` may have more. */
  const waiting = new Set<() => void>();
  /** What was read here, until the activity service says so. */
  const reading = new Set<string>();
  /** The successes and the stalled runs that have a toast: they have no row without it. */
  const passing = new Set<string>();
  /** The runs with a toast. */
  let shown = NOBODY;
  let told = NOBODY;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let isAttached = false;
  /** When this window began to follow the runs. */
  let since = Infinity;
  /** When each message of the host's own that was taken up here was told last. */
  const toldMessages = new Map<string, number>();
  /** Clear and its Undo reach the activity service one after the other. */
  let writes = Promise.resolve();
  let rows: readonly Operation[] = [];
  let rowById: ReadonlyMap<string, Operation> = new Map();
  const drawn = new WeakMap<Operation, RunRow>();
  /** A message of the host's own: it is told as a run is, by one window. */
  const ownMessage = (id: string): Operation | undefined =>
    operations.getSnapshot().messages.find((message) => message.id === id && message.source.isHost);

  const isVisible = (): boolean => document.visibilityState !== 'hidden';
  const isMuted = (row: Operation): boolean =>
    notices.getSnapshot().muted.some(({ source }) => source === sourceOf(row).toLowerCase());

  function rowsById(): ReadonlyMap<string, Operation> {
    const now = operations.getSnapshot().rows;
    if (now !== rows) {
      rows = now;
      rowById = new Map(rows.map((row) => [idOf(row), row]));
    }

    return rowById;
  }

  /** A run keeps its row while it says the same. */
  function drawnOf(row: Operation, kind: NoticeClass): RunRow {
    const made = drawn.get(row) ?? {
      ...said(row, kind),
      actions: [
        ...(kind === 'asks'
          ? [
              {
                id: 'answer',
                label: ANSWER,
                primary: true,
                run: async () => operations.answer(row.id),
              },
            ]
          : []),
        {
          id: 'open',
          route: { plugin: 'host', contribution: OPERATIONS_PAGE, params: { id: row.id } },
        },
      ],
    };
    drawn.set(row, made);
    return made;
  }

  function messageRow(row: Operation): RunRow {
    const made = drawn.get(row) ?? {
      ...saidOf(row),
      actions: [
        {
          id: 'open',
          route: { plugin: 'host', contribution: OPERATIONS_PAGE, params: { id: row.id } },
        },
      ],
    };
    drawn.set(row, made);
    return made;
  }

  const write = (ids: readonly string[], what: 'clear' | 'undo'): void => {
    writes = writes.then(async () => {
      let timeout: ReturnType<typeof setTimeout> | undefined;
      const { length } = await Promise.race([
        what === 'clear' ? operations.clear(ids) : operations.restore(ids),
        // One that is not answered holds up nothing after it.
        new Promise<readonly string[]>((done) => {
          timeout = setTimeout(() => {
            done(ids);
          }, NOTICE_TIMES.write);
        }),
      ]);
      clearTimeout(timeout);
      if (length > 0) {
        refused(length, what);
      }
    });
  };

  const source: RunSource = {
    rows: () => [
      ...operations.getSnapshot().messages.filter(isOpenFailure).map(messageRow),
      ...[...rowsById()].flatMap(([id, row]) => {
        const kind = listedAs(row) ?? (passing.has(id) ? classOf(row) : undefined);
        return kind === undefined ? [] : [drawnOf(row, kind)];
      }),
    ],
    subscribe: (listener) => {
      drawers.add(listener);
      return () => {
        drawers.delete(listener);
      };
    },
    read: (read) => {
      // A run that goes on has nothing to read yet. A message is no run.
      const ids = read.filter((id) => {
        const run = rowsById().get(id);
        return run === undefined || run.unread !== undefined;
      });
      if (ids.length === 0) {
        return;
      }

      for (const id of ids) {
        reading.add(id);
      }

      // One that the service did not mark is named by the bar again, once its rows had the time to say so.
      void operations.markRead(ids).then(() => {
        setTimeout(() => {
          for (const id of ids) {
            reading.delete(id);
          }

          tellBar();
        }, NOTICE_TIMES.gather);
      });
    },
    clear: (ids) => {
      write(ids, 'clear');
    },
    restore: (ids) => {
      write(ids, 'undo');
    },
  };

  const draw = (): void => {
    for (const drawer of [...drawers]) {
      drawer();
    }
  };

  function tellBar(): void {
    const { items, suspended } = notices.getSnapshot().toasts;
    if (!suspended) {
      const ids = new Set(items.flatMap(({ id, summary }) => summary?.ids ?? [id]));
      shown = new Set([...rowsById().keys()].filter((id) => ids.has(`run:${id}`)));
      const gone = [...passing].filter((id) => !shown.has(id));
      if (gone.length > 0) {
        gone.forEach((id) => passing.delete(id));
        draw();
      }
    }

    const names = new Set<string>();
    for (const [id, row] of rowsById()) {
      const waits = pending.get(id);
      if (row.unread === undefined) {
        reading.delete(id);
      }

      if (shown.has(id) || reading.has(id) || (waits?.of === 'end' && waits.tries <= 1)) {
        names.add(row.id);
      }
    }

    if (!sameSet(told, names)) {
      told = names;
      for (const listener of [...listeners]) {
        listener();
      }
    }
  }

  const schedule = (): void => {
    clearTimeout(timer);
    timer = undefined;
    const due = Math.min(...[...pending.values()].map((one) => one.due));
    if (isAttached && due !== Infinity) {
      timer = setTimeout(
        () => {
          void ask();
        },
        Math.max(0, due - performance.now()),
      );
    }
  };

  async function turnsOf(
    ids: readonly string[],
    question: boolean,
    inView: boolean,
  ): Promise<NoticeTurns> {
    if (take === undefined) {
      return { mine: [], later: [] };
    }

    const parts = Array.from({ length: Math.ceil(ids.length / NOTICE_TIMES.most) }, (_, index) =>
      ids.slice(index * NOTICE_TIMES.most, (index + 1) * NOTICE_TIMES.most),
    );
    const answers = await Promise.all(
      parts.map(async (part) =>
        take(part, question, inView, inView && document.hasFocus()).catch(
          (error: unknown): NoticeTurns => {
            console.warn('The host did not say which window tells of a run', error);
            return { mine: [], later: part };
          },
        ),
      ),
    );
    return {
      mine: answers.flatMap((answer) => answer.mine),
      later: answers.flatMap((answer) => answer.later),
    };
  }

  /** Whether nobody has to be told of it here: it was seen, dealt with, or is the own work of a plugin that is muted. */
  const isSilent = (row: Operation): boolean => {
    if (ownMessage(row.id) !== undefined) {
      return row.unread === undefined;
    }

    const kind = classOf(row);
    return (
      kind === undefined ||
      ((kind === 'failed' || kind === 'unknown') && row.unread === undefined) ||
      isMuted(row)
    );
  };

  /** Forgets what is no news any more. */
  function sweep(): void {
    for (const id of [...pending.keys()]) {
      const row = rowsById().get(id) ?? ownMessage(id);
      if (row === undefined || isSilent(row)) {
        pending.delete(id);
      }
    }
  }

  async function ask(): Promise<void> {
    const now = performance.now();
    sweep();
    const isDue = [...pending.values()].some((one) => one.of === 'end' && one.due <= now);
    const inView = isVisible();
    await Promise.all(
      MATTERS.map(async (matter) => {
        // What ended since the first of them is told with it.
        const ids = [...pending]
          .filter(
            ([, one]) =>
              one.of === matter &&
              (one.due <= now || (matter === 'end' && isDue && !one.out && one.tries === 0)),
          )
          .map(([id]) => id);
        if (ids.length === 0) {
          return;
        }

        for (const id of ids) {
          const one = pending.get(id);
          if (one !== undefined) {
            one.due = Infinity;
            one.out = true;
          }
        }

        const turns = await turnsOf(ids, matter === 'question', inView);
        const later = new Set(turns.later);
        const own = new Set(turns.mine);
        const byId = rowsById();
        const toasts: Operation[] = [];
        for (const id of ids) {
          const one = pending.get(id);
          if (one?.of !== matter) {
            continue;
          }

          const row = byId.get(id) ?? ownMessage(id);
          const wait = NOTICE_TIMES.again[one.tries];
          if (
            later.has(id) &&
            row !== undefined &&
            (inView ? wait !== undefined : classOf(row) !== 'ended')
          ) {
            one.out = false;
            one.tries += 1;
            // Out of sight it waits for the window to come back, which `onVisible` tells.
            one.due = !inView && !isVisible() ? Infinity : performance.now() + (wait ?? 0);
            continue;
          }

          pending.delete(id);
          if (own.has(id) && row !== undefined) {
            if (matter === 'end') {
              mine.add(id);
            }

            if (!inSight(row)) {
              toasts.push(row);
              const kind = classOf(row);
              if (kind === 'ended' || kind === 'look') {
                passing.add(id);
              }
            }
          }
        }

        draw();
        // The newest stands last.
        for (const row of toasts.sort(
          (x, y) => (x.endedAt ?? x.startedAt) - (y.endedAt ?? y.startedAt),
        )) {
          notices.toastRun(idOf(row));
        }
      }),
    );
    changed();
  }

  function changed(): void {
    draw();
    tellBar();
    schedule();
    for (const wake of [...waiting]) {
      wake();
    }
  }

  function read(): void {
    const next = new Map<string, boolean>();
    const now = performance.now();
    for (const [id, row] of rowsById()) {
      if (isMember(row)) {
        continue;
      }

      next.set(id, row.active);
      if (row.asks) {
        if (!asked.has(id)) {
          asked.add(id);
          // Of one that this window did not see begin to ask, only the start of its run is known.
          const left = active.has(id)
            ? NOTICE_TIMES.asks
            : Math.min(
                NOTICE_TIMES.asks,
                Math.max(0, row.startedAt + NOTICE_TIMES.asks - Date.now()),
              );
          pending.set(id, { of: 'question', due: now + left, tries: 0, out: false });
        }

        continue;
      }

      asked.delete(id);
      if (pending.get(id)?.of === 'question') {
        pending.delete(id);
      }

      if (classOf(row) === 'look') {
        if (!stalled.has(id)) {
          stalled.add(id);
          pending.set(id, { of: 'stall', due: now + NOTICE_TIMES.stalled, tries: 0, out: false });
        }
      } else if (pending.get(id)?.of === 'stall') {
        // It went on before anybody was told.
        pending.delete(id);
        stalled.delete(id);
      }

      // A failure that was over before it was seen going on is news too, when its run began while the window followed: it can be refused at once.
      const ended =
        active.get(id) === true ||
        (!active.has(id) &&
          row.startedAt >= since &&
          (classOf(row) === 'failed' || classOf(row) === 'unknown'));
      if (ended && !row.active && !isSilent(row)) {
        pending.set(id, { of: 'end', due: now + NOTICE_TIMES.gather, tries: 0, out: false });
      }
    }

    for (const id of [...pending.keys(), ...asked, ...stalled, ...mine, ...passing, ...reading]) {
      if (!next.has(id) && ownMessage(id) === undefined) {
        pending.delete(id);
        asked.delete(id);
        stalled.delete(id);
        mine.delete(id);
        passing.delete(id);
        reading.delete(id);
      }
    }

    active = next;
    awaitOwnMessages(now);
    changed();
  }

  // A message of the host's own says that what the person asked for did not happen, as a quit that was refused: each time it is told it has a toast, in a window
  // that follows then, as a run that failed has one. A plugin's message has none.
  function awaitOwnMessages(now: number): void {
    for (const message of operations.getSnapshot().messages) {
      const at = message.endedAt ?? message.startedAt;
      if (
        message.source.isHost &&
        message.unread !== undefined &&
        at >= since &&
        at > (toldMessages.get(message.id) ?? 0)
      ) {
        toldMessages.set(message.id, at);
        pending.set(message.id, {
          of: 'end',
          due: now + NOTICE_TIMES.gather,
          tries: 0,
          out: false,
        });
      }
    }
  }

  const onVisible = (): void => {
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

  /** What `isTold` says once `isKnown`, or when that has not come for a while. */
  async function untilKnown(isKnown: () => boolean, isTold: () => boolean): Promise<boolean> {
    if (isKnown()) {
      return isTold();
    }

    return new Promise((done) => {
      const finish = (): void => {
        waiting.delete(look);
        clearTimeout(end);
        done(isTold());
      };

      const look = (): void => {
        if (isKnown()) {
          finish();
        }
      };

      const end = setTimeout(finish, NOTICE_TIMES.gather + 1000);
      waiting.add(look);
    });
  }

  return {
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
      since = Date.now();
      const stops = [
        notices.drawRuns(source),
        operations.subscribe(read),
        // What a mute takes away does not come back with its end.
        notices.subscribe(() => {
          sweep();
          tellBar();
        }),
      ];
      document.addEventListener('visibilitychange', onVisible);
      read();
      return () => {
        isAttached = false;
        for (const stop of stops) {
          stop();
        }

        document.removeEventListener('visibilitychange', onVisible);
        clearTimeout(timer);
      };
    },
    tellsEnd: async (id) => {
      const hasEnded = (): boolean => rowsById().get(id)?.active === false;
      const isTold = (): boolean => {
        const row = rowsById().get(id);
        const kind = row && classOf(row);
        return kind === 'failed' || kind === 'unknown';
      };

      return take === undefined ? false : untilKnown(hasEnded, isTold);
    },
    tells: async (plugin, since) => {
      const candidates = (): string[] =>
        operations
          .getSnapshot()
          .rows.filter(
            (row) =>
              row.source.id === plugin &&
              row.actorLabel === 'You' &&
              row.batch?.kind !== 'child' &&
              row.startedAt >= since,
          )
          .map(idOf);
      const isTold = (): boolean => candidates().some((id) => mine.has(id));
      const isKnown = (): boolean =>
        isTold() || !candidates().some((id) => active.get(id) === true || pending.has(id));
      if (take === undefined || isKnown()) {
        return isTold();
      }

      return untilKnown(isKnown, isTold);
    },
  };
}
