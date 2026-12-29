import { line } from './core/notices/text';

type Outcome = 'done' | 'failed' | 'cancelled';

/** Report host-authored labels, counts and public diagnostic summaries only. Never pass an exception, a request or a resource payload. */
export type ActivityHandle = {
  /** Each stage supplies its own progress. Omit the total for work of unknown size. */
  readonly update: (stage: string, completed?: number, total?: number) => void;
  /** Terminal, including for a caller that leaves before a late reply arrives. */
  readonly finish: (outcome: Outcome, detail?: string) => void;
};

export type RunningActivity = {
  readonly id: number;
  /** What the work is on, in which connection. Two runs of one title and key are the same work. */
  readonly key: string;
  readonly title: string;
  /** It only reads, and no person started it by a press on it. */
  readonly reads: boolean;
  /** Wall time for correlation with logs; monotonic time for elapsed durations. */
  readonly startedAt: number;
  readonly started: number;
  readonly stage: string;
  readonly completed?: number | undefined;
  readonly total?: number | undefined;
};

export type RecentActivity = RunningActivity & {
  readonly outcome: Outcome;
  readonly detail: string;
  readonly elapsed: number;
  /** A failure a person cleared, or that a later run of the same work repaired. */
  readonly dealt: boolean;
  /** It was in sight of a person. */
  readonly seen: boolean;
};

export type WindowActivity = {
  /** Includes work beyond the display limit. Its handle can still report progress or an outcome. */
  readonly count: number;
  readonly running: readonly RunningActivity[];
  readonly recent: readonly RecentActivity[];
};

const LIMIT = 24;

function prepend<T>(row: T, rows: readonly T[]): readonly T[] {
  const next = [row, ...rows];
  if (next.length > LIMIT) {
    next.length = LIMIT;
  }

  return next;
}

/** The newest, and before any other row that is older a failure nobody has dealt with. */
function keep(rows: readonly RecentActivity[]): readonly RecentActivity[] {
  if (rows.length <= LIMIT) {
    return rows;
  }

  const spare = rows.findLastIndex((row) => row.outcome !== 'failed' || row.dealt);
  return rows.toSpliced(spare === -1 ? rows.length - 1 : spare, 1);
}

// A second gate against accidentally reporting credentials, URLs or raw diagnostics. Do not keep even a prefix of such a line.
const PRIVATE =
  /:\/\/|\b(?:bearer|basic)\s+\S|(?:authorization|cookie|password|passwd|secret|token|api[-_ ]?key)["']?\s*[:=]|-----BEGIN |[\r\n]/iu;
function summary(value: string, limit: number): string {
  if (PRIVATE.test(value)) {
    return 'Details withheld';
  }

  const text = line(value, limit);
  return PRIVATE.test(text) ? 'Details withheld' : text;
}

/** The window's short-lived background work, distinct from the durable operations in the panel. No persistence, polling or timers. */
export function createActivity() {
  let snapshot: WindowActivity = { count: 0, running: [], recent: [] };
  let sequence = 0;
  const listeners = new Set<() => void>();
  function publish(next: WindowActivity) {
    snapshot = next;
    for (const listener of listeners) {
      listener();
    }
  }

  function deal(which: (row: RecentActivity) => boolean): readonly RecentActivity[] {
    return snapshot.recent.some((row) => row.outcome === 'failed' && !row.dealt && which(row))
      ? snapshot.recent.map((row) =>
          row.outcome === 'failed' && which(row) ? { ...row, dealt: true } : row,
        )
      : snapshot.recent;
  }

  /** `key` names what the work is on, with its connection: it is compared and never shown. `reads`: it only reads, and no person started it by a press on it. */
  function start(
    title: string,
    key: string,
    { reads = false }: { readonly reads?: boolean } = {},
  ): ActivityHandle {
    const id = ++sequence;
    let row: RunningActivity = {
      id,
      key,
      title: summary(title, 80) || 'Background task',
      reads,
      startedAt: Date.now(),
      started: performance.now(),
      stage: '',
    };
    let finished = false;
    publish({ ...snapshot, count: snapshot.count + 1, running: prepend(row, snapshot.running) });
    return {
      update(stage, completed, total) {
        if (finished) {
          return;
        }

        const label = summary(stage, 120);
        const done =
          completed !== undefined && Number.isSafeInteger(completed) && completed >= 0
            ? completed
            : undefined;
        const size =
          done !== undefined &&
          total !== undefined &&
          Number.isSafeInteger(total) &&
          total > 0 &&
          total >= done
            ? total
            : undefined;
        if (row.stage === label && row.completed === done && row.total === size) {
          return;
        }

        const index = snapshot.running.indexOf(row);
        row = { ...row, stage: label, completed: done, total: size };
        const running =
          index === -1 ? prepend(row, snapshot.running) : snapshot.running.with(index, row);
        publish({ ...snapshot, running });
      },
      finish(outcome, detail) {
        if (finished) {
          return;
        }

        finished = true;
        const result: RecentActivity = {
          ...row,
          outcome,
          detail: detail === undefined ? '' : summary(detail, 240),
          elapsed: performance.now() - row.started,
          dealt: false,
          seen: false,
        };
        // A run that began before the failure proves nothing of it.
        const earlier = (old: RecentActivity) =>
          old.title === row.title && old.key === row.key && old.id < row.id;
        // A failure takes the place of the last one of the same work.
        const recent =
          outcome === 'done'
            ? deal(earlier)
            : outcome === 'failed'
              ? snapshot.recent.filter(
                  (old) => old.outcome !== 'failed' || old.dealt || !earlier(old),
                )
              : snapshot.recent;
        publish({
          count: snapshot.count - 1,
          running: snapshot.running.filter((item) => item !== row),
          recent: keep([result, ...recent]),
        });
      },
    };
  }

  return {
    start,
    /** A person has dealt with this failure. */
    clear(id: number) {
      publish({ ...snapshot, recent: deal((row) => row.id === id) });
    },
    /** Takes `clear` back. */
    restore(id: number) {
      publish({
        ...snapshot,
        recent: snapshot.recent.map((row) => (row.id === id ? { ...row, dealt: false } : row)),
      });
    },
    /** A person has had these in sight. */
    see(ids: ReadonlySet<number>) {
      const isNew = (row: RecentActivity) => !row.seen && ids.has(row.id);
      if (snapshot.recent.some(isNew)) {
        publish({
          ...snapshot,
          recent: snapshot.recent.map((row) => (isNew(row) ? { ...row, seen: true } : row)),
        });
      }
    },
    getSnapshot: () => snapshot,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

/** Each window has its own JS realm. Work survives a change of tab, never a reload or a new window. */
export const activity = createActivity();
