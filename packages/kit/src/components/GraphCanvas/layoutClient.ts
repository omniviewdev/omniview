import type { GraphLayout } from './layout';
import { restoreLayout, restoreShaped, runJob, wireShape, type EngineJob, type FromWorker, type JobResult, type ShapeJob, type ToWorker, type WireJob, type WireLayout } from './layoutJob';
import type { ShapedGraph } from './shape';

/** What the client needs of a `Worker`; a test passes a fake. */
export type LayoutWorker = {
  onmessage: ((event: { readonly data: FromWorker }) => void) | null;
  onerror: ((event: unknown) => void) | null;
  onmessageerror: ((event: unknown) => void) | null;
  postMessage(message: ToWorker): void;
  terminate(): void;
};

export type LayoutAnswer<R = GraphLayout | ShapedGraph> = { readonly done: (result: R) => void; readonly fail: (error: Error) => void };

/** One canvas's requests: at most one in the worker and one waiting, the newest. */
export type LayoutChannel = {
  /** Returns a cancel: a waiting request is never sent, and the answer of a sent one is dropped. */
  request<J extends EngineJob>(job: J, answer: LayoutAnswer<JobResult<J>>): () => void;
};

export type LayoutEngine = { open(): LayoutChannel };

type Entry = LayoutAnswer & { readonly job: EngineJob; readonly channel: Channel; cancelled: boolean };

type Channel = LayoutChannel & { sent: Entry | undefined; waiting: Entry | undefined };

/**
 * Lays out flows in a worker (see DECISIONS.md, "A flow is laid out in a worker"). The worker keeps each layout it made or was sent under a token, so a
 * seed crosses once; the page drops the token when it lets the layout go. A worker that cannot start or fails turns every request into the same call on
 * the page's thread, from the objects the client still holds.
 */
export function createLayoutEngine(spawn: () => LayoutWorker): LayoutEngine {
  const tokens = new WeakMap<GraphLayout, number>();
  // The layout the worker holds with these ranks. A layout relabelled on the page keeps them, and crosses as what the relabelling changed.
  const bases = new WeakMap<NonNullable<GraphLayout['flow']>, number>();
  const sent = new Map<number, Entry>();
  let next = 1;
  let worker: LayoutWorker | undefined;
  let broken = false;
  const post = (message: ToWorker) => {
    worker!.postMessage(message);
  };

  const registry = new FinalizationRegistry<number>((token) => {
    if (!broken) {
      post({ type: 'drop', tokens: [token] });
    }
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
    return base === undefined ? { token, layout } : { token, base, relabelled: { nodes: layout.nodes, groups: layout.groups!, groupPaths: layout.groupPaths! } };
  };

  /** The channel's turn is over: with an answer, or with none for a request that was cancelled. */
  const settle = (entry: Entry, outcome?: { readonly result: GraphLayout | ShapedGraph } | { readonly error: Error }) => {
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

  const start = (): LayoutWorker | undefined => {
    if (worker === undefined && !broken) {
      try {
        const started = spawn();
        started.onmessage = ({ data }) => {
          const entry = sent.get(data.id);
          if (entry === undefined) {
            return;
          }

          sent.delete(data.id);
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
            const { job } = entry;
            const layout = restoreLayout(data.layout, job.op === 'tidy' ? job.previous : job.op === 'layout' ? job.seed : undefined);
            hold(layout, data.id);
            settle(entry, { result: layout });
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
    const message: WireJob = job.op === 'shape' ? wireShape(job) : job.op === 'tidy'
      ? { op: 'tidy', model: job.model, flow: job.flow, previous: wire(job.previous) }
      : { op: 'layout', model: job.model, steps: job.steps, flow: job.flow, seed: job.seed === undefined ? undefined : wire(job.seed) };
    sent.set(id, entry);
    post({ type: 'run', id, job: message });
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

  shared ??= createLayoutEngine(() => new Worker(new URL('./layout.worker.ts', import.meta.url), { type: 'module', name: 'graph-layout' }) as unknown as LayoutWorker);
  return shared;
}
