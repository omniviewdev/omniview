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
  readonly title: string;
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
};

type Snapshot = {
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

// A second gate against accidentally reporting credentials, URLs or raw diagnostics. Do not keep even a prefix of such a line.
const PRIVATE = /:\/\/|\b(?:bearer|basic)\s+\S|(?:authorization|cookie|password|passwd|secret|token|api[-_ ]?key)["']?\s*[:=]|-----BEGIN |[\r\n]/iu;
function summary(value: string, limit: number): string {
  if (PRIVATE.test(value)) {
    return 'Details withheld';
  }

  const text = line(value, limit);
  return PRIVATE.test(text) ? 'Details withheld' : text;
}

/** The window's short-lived background work, distinct from the durable operations in the panel. No persistence, polling or timers. */
export function createActivity() {
  let snapshot: Snapshot = { count: 0, running: [], recent: [] };
  let sequence = 0;
  const listeners = new Set<() => void>();
  function publish(next: Snapshot) {
    snapshot = next;
    for (const listener of listeners) {
      listener();
    }
  }

  function start(title: string): ActivityHandle {
    const id = ++sequence;
    let row: RunningActivity = { id, title: summary(title, 80) || 'Background task', startedAt: Date.now(), started: performance.now(), stage: '' };
    let finished = false;
    publish({ ...snapshot, count: snapshot.count + 1, running: prepend(row, snapshot.running) });
    return {
      update(stage, completed, total) {
        if (finished) {
          return;
        }

        const label = summary(stage, 120);
        const done = completed !== undefined && Number.isSafeInteger(completed) && completed >= 0 ? completed : undefined;
        const size = done !== undefined && total !== undefined && Number.isSafeInteger(total) && total > 0 && total >= done ? total : undefined;
        if (row.stage === label && row.completed === done && row.total === size) {
          return;
        }

        const index = snapshot.running.indexOf(row);
        row = { ...row, stage: label, completed: done, total: size };
        const running = index === -1 ? prepend(row, snapshot.running) : snapshot.running.with(index, row);
        publish({ ...snapshot, running });
      },
      finish(outcome, detail) {
        if (finished) {
          return;
        }

        finished = true;
        const result = { ...row, outcome, detail: detail === undefined ? '' : summary(detail, 240), elapsed: performance.now() - row.started };
        publish({ count: snapshot.count - 1, running: snapshot.running.filter(item => item !== row), recent: prepend(result, snapshot.recent) });
      },
    };
  }

  return {
    start,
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
