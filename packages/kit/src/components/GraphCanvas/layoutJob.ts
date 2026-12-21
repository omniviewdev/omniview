import { layoutGraph, tidyGraph, type FlowOptions, type GraphLayout } from './layout';
import type { GraphModel } from './model';

/** A flow layout that a worker can make: a pure function of plain data (see `layoutGraph` and `tidyGraph`). */
export type LayoutJob =
  | { readonly op: 'layout'; readonly model: GraphModel; readonly steps: number; readonly flow: FlowOptions; readonly seed: GraphLayout | undefined }
  | { readonly op: 'tidy'; readonly model: GraphModel; readonly flow: FlowOptions; readonly previous: GraphLayout };

export function runJob(job: LayoutJob): GraphLayout {
  return job.op === 'tidy' ? tidyGraph(job.model, job.previous, job.flow) : layoutGraph(job.model, 'flow', job.steps, job.seed, job.flow);
}

/** The same request: the canvas matches an answer to what it still draws by the identity of the inputs. */
export function sameJob(a: LayoutJob, b: LayoutJob): boolean {
  if (a.op !== b.op || a.model !== b.model || a.flow !== b.flow) {
    return false;
  }

  return a.op === 'tidy' ? a.previous === (b as typeof a).previous : a.steps === (b as typeof a).steps && a.seed === (b as typeof a).seed;
}

/** A seed or previous layout crosses once; after that the worker holds it under its token. */
export type WireLayout = { readonly token: number; readonly layout?: GraphLayout };

export type WireJob =
  | { readonly op: 'layout'; readonly model: GraphModel; readonly steps: number; readonly flow: FlowOptions; readonly seed: WireLayout | undefined }
  | { readonly op: 'tidy'; readonly model: GraphModel; readonly flow: FlowOptions; readonly previous: WireLayout };

export type ToWorker = { readonly type: 'run'; readonly id: number; readonly job: WireJob } | { readonly type: 'drop'; readonly tokens: readonly number[] };

export type FromWorker = { readonly type: 'done'; readonly id: number; readonly layout: GraphLayout } | { readonly type: 'failed'; readonly id: number; readonly message: string };

/**
 * The worker's side of the protocol. It keeps every layout it made, and every seed it was sent whole, under its token, so that a seed crosses once;
 * the page drops a token when it lets the layout go (`layoutClient.ts`).
 */
export function serveLayouts(post: (message: FromWorker) => void): (message: ToWorker) => void {
  const held = new Map<number, GraphLayout>();
  const resolve = (wire: WireLayout): GraphLayout => {
    if (wire.layout !== undefined) {
      held.set(wire.token, wire.layout);
      return wire.layout;
    }

    const layout = held.get(wire.token);
    if (layout === undefined) {
      throw new Error(`GraphCanvas layout worker: no layout under token ${wire.token}`);
    }

    return layout;
  };

  return (message) => {
    if (message.type === 'drop') {
      for (const token of message.tokens) {
        held.delete(token);
      }

      return;
    }

    const { id, job } = message;
    let answer: FromWorker;
    try {
      const layout = job.op === 'tidy'
        ? runJob({ ...job, previous: resolve(job.previous) })
        : runJob({ ...job, seed: job.seed === undefined ? undefined : resolve(job.seed) });
      held.set(id, layout);
      answer = { type: 'done', id, layout };
    } catch (error) {
      answer = { type: 'failed', id, message: error instanceof Error ? error.message : String(error) };
    }

    post(answer);
  };
}
