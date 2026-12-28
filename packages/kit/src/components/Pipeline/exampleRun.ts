import type { PipelineStage, TimelineRow } from '@omniviewdev/kit';

export type RunShape = ReadonlyArray<
  ReadonlyArray<{
    readonly id: string;
    readonly label?: string;
    readonly seconds: number;
    readonly from?: readonly string[];
    readonly fail?: boolean;
  }>
>;

export const maxBytes = 8192;

const fields = ['id', 'label', 'seconds', 'from', 'fail'];

/** Check the entire draft before replacing a run. Each dependency goes back exactly one column, so cycles are impossible. */
export function parseShape(text: string): { shape: RunShape } | { error: string } {
  if (text.length > maxBytes || new TextEncoder().encode(text).length > maxBytes) {
    return { error: `Use at most ${maxBytes} bytes.` };
  }

  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return { error: 'Invalid JSON. Check the brackets, commas and double quotes.' };
  }

  if (!Array.isArray(value) || !value.length || value.length > 6) {
    return { error: 'Use an array of 1–6 columns.' };
  }

  const used = new Set<string>();
  let previous = new Set<string>();
  for (const [index, column] of value.entries()) {
    if (!Array.isArray(column) || !column.length || column.length > 4) {
      return { error: `Column ${index + 1} needs 1–4 stages.` };
    }

    const inputs = previous;
    const ids = new Set<string>();
    for (const [row, stage] of column.entries()) {
      const where = `Column ${index + 1}, stage ${row + 1}: `;
      if (typeof stage !== 'object' || stage === null || Array.isArray(stage)) {
        return { error: where + 'Use an object.' };
      }

      if (Object.keys(stage).some((key) => !fields.includes(key))) {
        return { error: where + 'Unknown field. Use id, label, seconds, from or fail.' };
      }

      const { id, label, seconds, from, fail }: Record<string, unknown> = stage;
      if (typeof id !== 'string' || !/^[a-zA-Z0-9_-]{1,24}$/.test(id)) {
        return { error: where + 'Use 1–24 letters, digits, underscores or hyphens for id.' };
      }

      if (used.has(id)) {
        return { error: where + `Use a unique id. “${id}” already exists.` };
      }

      if (
        label !== undefined &&
        (typeof label !== 'string' || !label.trim() || label.length > 40)
      ) {
        return { error: where + 'Use a label of 1–40 characters.' };
      }

      if (
        typeof seconds !== 'number' ||
        !Number.isInteger(seconds) ||
        seconds < 1 ||
        seconds > 30
      ) {
        return { error: where + 'Give seconds as a whole number from 1 to 30.' };
      }

      if (fail !== undefined && typeof fail !== 'boolean') {
        return { error: where + 'Use true or false for fail.' };
      }

      if (
        from !== undefined &&
        (!Array.isArray(from) ||
          from.some((id) => !inputs.has(id)) ||
          new Set(from).size !== from.length)
      ) {
        return { error: where + 'Use an array of distinct ids from the previous column for from.' };
      }

      ids.add(id);
      used.add(id);
    }

    previous = ids;
  }

  return { shape: value as RunShape };
}

export const clock = (seconds: number) =>
  `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;

type Scheduled = {
  id: string;
  label: string;
  from: readonly string[];
  start: number;
  end: number;
  outcome: 'Complete' | 'Failed' | 'Skipped';
};

export type RunSchedule = {
  readonly columns: ReadonlyArray<readonly Scheduled[]>;
  readonly changes: ReadonlyArray<{ at: number; text: string }>;
  readonly duration: number;
};

/** A failed input blocks its dependants immediately. Independent branches can still finish. */
export function schedule(shape: RunShape): RunSchedule {
  const events = new Map<number, string[]>();
  function record(at: number, message: string) {
    const batch = events.get(at);
    if (batch) {
      batch.push(message);
    } else {
      events.set(at, [message]);
    }
  }

  const columns: Scheduled[][] = [];
  for (const inputs of shape) {
    const previous = columns.at(-1) ?? [];
    columns.push(
      inputs.map(({ id, label = id, seconds, from, fail }): Scheduled => {
        const parents =
          from === undefined ? previous : previous.filter((parent) => from.includes(parent.id));
        let ready = 0;
        let blocked = Infinity;
        for (const parent of parents) {
          if (parent.outcome === 'Complete') {
            ready = Math.max(ready, parent.end);
          } else {
            blocked = Math.min(blocked, parent.end);
          }
        }

        const skipped = blocked !== Infinity;
        const start = skipped ? blocked : ready;
        const end = skipped ? blocked : ready + seconds;
        const outcome = skipped ? 'Skipped' : fail ? 'Failed' : 'Complete';
        if (!skipped) {
          record(start, `${label} started`);
        }

        record(end, `${label} ${outcome.toLowerCase()}`);
        return { id, label, from: from ?? parents.map((parent) => parent.id), start, end, outcome };
      }),
    );
  }

  const changes = Array.from(events, ([at, messages]) => ({ at, text: messages.join(' · ') })).sort(
    (a, b) => a.at - b.at,
  );
  return { columns, changes, duration: changes.at(-1)!.at };
}

const roles = {
  Queued: 'progress',
  Running: 'progress',
  Failed: 'error',
  Complete: 'healthy',
  Skipped: 'stopped',
} as const;

export type Stage = PipelineStage & {
  readonly from: readonly string[];
  readonly role: (typeof roles)[keyof typeof roles];
  readonly issue: boolean;
  children?: Stage[];
};

/** One sample for all views. The newest running stage leads; on completion, prefer a failure to the last success. */
export function frameAt(run: RunSchedule, time: number) {
  const byId = new Map<string, Stage>();
  const tree: Stage[] = [];
  const timeline: TimelineRow[] = [];
  let active: Scheduled | undefined;
  let failed: string | undefined;
  let last: string | undefined;
  const columns = run.columns.map((column) =>
    column.map((task) => {
      const { id, label, from, start, end, outcome } = task;
      const status = time < start ? 'Queued' : time < end ? 'Running' : outcome;
      const queued = status === 'Queued';
      const running = status === 'Running';
      const worked = !queued && status !== 'Skipped';
      const elapsed = worked ? clock(Math.min(time, end) - start) : undefined;
      const stage: Stage = {
        id,
        label,
        status,
        role: roles[status],
        queued,
        elapsed,
        from,
        issue: status === 'Failed',
      };
      if (running && (!active || start > active.start)) {
        active = task;
      }

      if (stage.issue) {
        failed ??= id;
      }

      if (end === run.duration && status === 'Complete') {
        last = id;
      }

      // A join has no single parent: show it once at the top level, not a copy under each input.
      const parent = from.length === 1 ? byId.get(from.at(0)!) : undefined;
      if (parent) {
        (parent.children ??= []).push(stage);
      } else {
        tree.push(stage);
      }

      byId.set(id, stage);
      timeline.push({
        id,
        label,
        status: stage.role,
        queued,
        value: status,
        duration: elapsed,
        spans: worked
          ? [
              {
                from: start,
                to: Math.min(time, end),
                label: `${label} ${elapsed}`,
                open: running,
                tone: running ? 'blue' : stage.issue ? 'error' : 'success',
              },
            ]
          : undefined,
        marks: stage.issue
          ? [{ at: end, label: 'Failed', icon: 'close', tone: 'error' }]
          : undefined,
      });
      return stage;
    }),
  );
  const event = run.changes.findLast((change) => change.at <= time)!;
  const next = run.changes.find((change) => change.at > time)?.at;
  return {
    columns,
    tree,
    timeline,
    byId,
    currentId: active?.id ?? failed ?? last!,
    event,
    next,
    failed,
  };
}
