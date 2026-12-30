import type { GraphLayout } from './layout';
import {
  keepWords,
  restoreLayout,
  restoreShaped,
  runJob,
  wireOriginals,
  wordsOfJob,
  type EngineJob,
  type FromWorker,
  type JobResult,
  type LayoutJob,
  type ShapeJob,
  type ToWorker,
  type WireLayout,
  type WirePart,
} from './layoutJob';
import { nextTask } from './nextTask';
import type { ShapedGraph } from './shape';

/** What the client needs of a `Worker`; a test passes a fake. */
export type LayoutWorker = {
  onmessage: ((event: { readonly data: FromWorker }) => void) | null;
  onerror: ((event: unknown) => void) | null;
  onmessageerror: ((event: unknown) => void) | null;
  postMessage(message: ToWorker): void;
  terminate(): void;
};

export type LayoutAnswer<R = GraphLayout | ShapedGraph> = {
  readonly done: (result: R) => void;
  readonly fail: (error: Error) => void;
};

/** One canvas's requests: at most one in the worker and one waiting, the newest. */
export type LayoutChannel = {
  /** Returns a cancel: a waiting request is never sent, and the answer of a sent one is dropped. */
  request<J extends EngineJob>(job: J, answer: LayoutAnswer<JobResult<J>>): () => void;
};

export type LayoutEngine = { open(): LayoutChannel };

type Entry = LayoutAnswer & {
  readonly job: EngineJob;
  readonly channel: Channel;
  cancelled: boolean;
};

type Channel = LayoutChannel & { sent: Entry | undefined; waiting: Entry | undefined };

/** The time the page writes a shaping's originals for before it lets input and paint go first. */
const WRITE_MS = 4;

/**
 * Lays out flows in a worker (see DECISIONS.md, "A flow is laid out in a worker"). The worker keeps each layout it made or was sent under a token, so a
 * seed crosses once; the page drops the token when it lets the layout go. A worker that cannot start or fails turns every request into the same call on
 * the page's thread, from the objects the client still holds. `later` runs its argument in a task of its own, and `now` is the clock that says when to: a test
 * passes its own.
 */
export function createLayoutEngine(
  spawn: () => LayoutWorker,
  later: (work: () => void) => void = nextTask,
  now: () => number = () => performance.now(),
): LayoutEngine {
  const tokens = new WeakMap<GraphLayout, number>();
  // The layout the worker holds with these ranks. A layout relabelled on the page keeps them, and crosses as what the relabelling changed.
  const bases = new WeakMap<NonNullable<GraphLayout['flow']>, number>();
  const sent = new Map<number, Entry>();
  let next = 1;
  let worker: LayoutWorker | undefined;
  let broken = false;
  // A worker that failed holds nothing to drop.
  const post = (message: ToWorker) => {
    worker?.postMessage(message);
  };

  const registry = new FinalizationRegistry<number>((token) => {
    post({ type: 'drop', tokens: [token] });
  });

  const hold = (layout: GraphLayout, token: number) => {
    tokens.set(layout, token);
    if (layout.flow === undefined || bases.has(layout.flow)) {
      registry.register(layout, token);
      return;
    }

    // Until the page lets go of the last layout with these ranks, one of them may still be sent as a change of this one.
    bases.set(layout.flow, token);
    registry.register(layout.flow, token);
  };

  const wire = (layout: GraphLayout): WireLayout => {
    const known = tokens.get(layout);
    if (known !== undefined) {
      return { token: known };
    }

    const base = layout.flow === undefined ? undefined : bases.get(layout.flow);
    const token = next++;
    hold(layout, token);
    // Every layout with ranks has its frames and their names.
    return base === undefined
      ? { token, layout }
      : {
          token,
          base,
          relabelled: {
            nodes: layout.nodes,
            groups: layout.groups!,
            groupPaths: layout.groupPaths!,
          },
        };
  };

  /** The channel's turn is over: with an answer, or with none for a request that was cancelled. */
  const settle = (
    entry: Entry,
    outcome?: { readonly result: GraphLayout | ShapedGraph } | { readonly error: Error },
  ) => {
    const { channel } = entry;
    channel.sent = undefined;
    if (outcome !== undefined && !entry.cancelled) {
      if ('result' in outcome) {
        entry.done(outcome.result);
      } else {
        entry.fail(outcome.error);
      }
    }

    const waiting = channel.waiting;
    channel.waiting = undefined;
    if (waiting !== undefined) {
      send(waiting);
    }
  };

  const fallBack = () => {
    broken = true;
    worker?.terminate();
    worker = undefined;
    const lost = [...sent.values()];
    sent.clear();
    for (const entry of lost) {
      send(entry);
    }
  };

  const receive = (entry: Entry, data: FromWorker) => {
    if (data.type === 'failed') {
      // The engine's error as the worker threw it: its name, message and stack.
      const error = new Error(data.message);
      error.name = data.name;
      if (data.stack !== undefined) {
        error.stack = data.stack;
      }

      settle(entry, { error });
    } else if (data.type === 'shaped') {
      const { job } = entry;
      // A request for a shape is what a shape answers.
      settle(entry, { result: restoreShaped(data.shaped, (job as ShapeJob).input) });
    } else if (entry.cancelled) {
      post({ type: 'drop', tokens: [data.id] });
      settle(entry);
    } else {
      const job = entry.job as LayoutJob;
      const layout = restoreLayout(data.layout, job.op === 'tidy' ? job.previous : job.seed);
      keepWords(layout, wordsOfJob(job, data.words));
      hold(layout, data.id);
      settle(entry, { result: layout });
    }
  };

  const start = (): LayoutWorker | undefined => {
    if (worker === undefined && !broken) {
      try {
        const started = spawn();
        started.onmessage = ({ data }) => {
          const entry = sent.get(data.id);
          if (entry !== undefined) {
            sent.delete(data.id);
            // Reading the message is a task's work by itself, and so is what the canvas makes of it.
            later(() => {
              receive(entry, data);
            });
          }
        };

        started.onerror = fallBack;
        started.onmessageerror = fallBack;
        worker = started;
      } catch {
        broken = true;
      }
    }

    return worker;
  };

  function send(entry: Entry): void {
    entry.channel.sent = entry;
    if (entry.cancelled) {
      settle(entry);
      return;
    }

    if (start() === undefined) {
      let outcome: { readonly result: GraphLayout | ShapedGraph } | { readonly error: Error };
      try {
        outcome = { result: runJob(entry.job) };
      } catch (error) {
        outcome = { error: error instanceof Error ? error : new Error(String(error)) };
      }

      settle(entry, outcome);
      return;
    }

    const id = next++;
    const { job } = entry;
    sent.set(id, entry);
    if (job.op === 'shape') {
      sendShape(id, entry, job, wireOriginals(job.input));
    } else {
      post({
        type: 'run',
        id,
        job:
          job.op === 'tidy'
            ? {
                op: 'tidy',
                model: job.model,
                flow: job.flow,
                previous: wire(job.previous),
                slots: job.slots,
              }
            : {
                op: 'layout',
                model: job.model,
                steps: job.steps,
                flow: job.flow,
                seed: job.seed === undefined ? undefined : wire(job.seed),
                slots: job.slots,
              },
      });
    }
  }

  /** Writes the originals for `WRITE_MS` in each task. A worker that fails meanwhile has taken the entry back (`fallBack`), and a cancelled request is not finished. */
  function sendShape(
    id: number,
    entry: Entry,
    job: ShapeJob,
    parts: Iterator<WirePart, void>,
  ): void {
    if (sent.get(id) !== entry) {
      return;
    }

    if (entry.cancelled) {
      sent.delete(id);
      post({ type: 'drop', tokens: [id] });
      settle(entry);
      return;
    }

    const start = now();
    for (let part = parts.next(); part.done !== true; part = parts.next()) {
      post({ type: 'part', id, part: part.value });
      if (now() - start >= WRITE_MS) {
        later(() => {
          sendShape(id, entry, job, parts);
        });
        return;
      }
    }

    const { nodes: _nodes, edges: _edges, ...rest } = job.input;
    post({ type: 'run', id, job: { op: 'shape', rest } });
  }

  return {
    open() {
      const channel: Channel = {
        sent: undefined,
        waiting: undefined,
        request(job, answer) {
          // The answer of a job is the result its op makes (`JobResult`).
          const entry: Entry = { ...(answer as LayoutAnswer), job, channel, cancelled: false };
          if (channel.sent === undefined) {
            send(entry);
          } else {
            channel.waiting = entry;
          }

          return () => {
            entry.cancelled = true;
            if (channel.waiting === entry) {
              channel.waiting = undefined;
            }
          };
        },
      };
      return channel;
    },
  };
}

let shared: LayoutEngine | undefined;

/** The page's layout worker, or nothing where there is no `Worker` (jsdom, a server render): there the canvas lays out during render. */
export function layoutEngine(): LayoutEngine | undefined {
  if (typeof Worker !== 'function' || typeof FinalizationRegistry !== 'function') {
    return undefined;
  }

  shared ??= createLayoutEngine(
    () =>
      new Worker(new URL('./layout.worker.ts', import.meta.url), {
        type: 'module',
        name: 'graph-layout',
      }) as unknown as LayoutWorker,
  );
  return shared;
}
