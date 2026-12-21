import type { GraphLayout } from './layout';
import { rebind, runJob, type EngineJob, type FromWorker, type JobResult, type ToWorker, type WireJob, type WireLayout } from './layoutJob';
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
    registry.register(layout, token);
  };

  const wire = (layout: GraphLayout): WireLayout => {
    const known = tokens.get(layout);
    if (known !== undefined) {
      return { token: known };
    }

    const token = next++;
    hold(layout, token);
    return { token, layout };
  };

  const settle = (entry: Entry, outcome: { readonly result: GraphLayout | ShapedGraph } | { readonly error: Error }) => {
    const { channel } = entry;
    channel.sent = undefined;
    if (!entry.cancelled) {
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
            settle(entry, { result: entry.cancelled || job.op !== 'shape' ? data.shaped : rebind(data.shaped, data.origins, job.input) });
          } else if (entry.cancelled) {
            post({ type: 'drop', tokens: [data.id] });
            settle(entry, { result: data.layout });
          } else {
            hold(data.layout, data.id);
            settle(entry, { result: data.layout });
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
      settle(entry, { error: new Error('cancelled') });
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
    const message: WireJob = job.op === 'shape' ? job : job.op === 'tidy'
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
