import { layoutGraph, tidyGraph, type FlowOptions, type GraphLayout } from './layout';
import type { GraphModel } from './model';
import { shapeGraph, type ShapedGraph, type ShapeInput } from './shape';

/** Work a worker can do: pure functions of plain data (`shapeGraph`, `layoutGraph` and `tidyGraph`). */
export type LayoutJob =
  | { readonly op: 'layout'; readonly model: GraphModel; readonly steps: number; readonly flow: FlowOptions; readonly seed: GraphLayout | undefined }
  | { readonly op: 'tidy'; readonly model: GraphModel; readonly flow: FlowOptions; readonly previous: GraphLayout };

export type ShapeJob = { readonly op: 'shape'; readonly input: ShapeInput };

export type EngineJob = LayoutJob | ShapeJob;

export type JobResult<J extends EngineJob> = J extends ShapeJob ? ShapedGraph : GraphLayout;

export function runJob<J extends EngineJob>(job: J): JobResult<J>;
export function runJob(job: EngineJob): GraphLayout | ShapedGraph {
  switch (job.op) {
    case 'shape':
      return shapeGraph(job.input);
    case 'tidy':
      return tidyGraph(job.model, job.previous, job.flow);
    case 'layout':
      return layoutGraph(job.model, 'flow', job.steps, job.seed, job.flow);
  }
}

/** The same request: the canvas matches an answer to what it still draws by the identity of the inputs. */
export function sameJob(a: EngineJob, b: EngineJob): boolean {
  switch (a.op) {
    case 'shape': {
      if (b.op !== 'shape') {
        return false;
      }

      const [x, y] = [a.input, b.input];
      return x.nodes === y.nodes && x.edges === y.edges && x.groups === y.groups && x.centreId === y.centreId && x.selectedId === y.selectedId
        && x.selectedEdgeId === y.selectedEdgeId && x.protectedIds === y.protectedIds && x.expanded === y.expanded && x.expandedGroups === y.expandedGroups && x.budget === y.budget;
    }

    case 'tidy':
      return b.op === 'tidy' && a.model === b.model && a.flow === b.flow && a.previous === b.previous;
    case 'layout':
      return b.op === 'layout' && a.model === b.model && a.flow === b.flow && a.steps === b.steps && a.seed === b.seed;
  }
}

/** A seed or previous layout crosses once; after that the worker holds it under its token. */
export type WireLayout = { readonly token: number; readonly layout?: GraphLayout };

export type WireJob =
  | { readonly op: 'layout'; readonly model: GraphModel; readonly steps: number; readonly flow: FlowOptions; readonly seed: WireLayout | undefined }
  | { readonly op: 'tidy'; readonly model: GraphModel; readonly flow: FlowOptions; readonly previous: WireLayout }
  | ShapeJob;

export type ToWorker = { readonly type: 'run'; readonly id: number; readonly job: WireJob } | { readonly type: 'drop'; readonly tokens: readonly number[] };

/**
 * For each drawn node, line and frame, the index of the input object it is, or -1 for one the shaper made (a stack, a summary, a bundle, a member moved to
 * another frame). The page puts the caller's own objects back from these, because a copy through the worker is not the object the caller gave.
 */
export type ShapeOrigins = { readonly nodes: Int32Array; readonly edges: Int32Array; readonly groups: Int32Array };

export type FromWorker =
  | { readonly type: 'done'; readonly id: number; readonly layout: GraphLayout }
  | { readonly type: 'shaped'; readonly id: number; readonly shaped: ShapedGraph; readonly origins: ShapeOrigins }
  | { readonly type: 'failed'; readonly id: number; readonly name: string; readonly message: string; readonly stack: string | undefined };

function origins<T>(drawn: readonly T[], input: readonly T[]): Int32Array {
  const index = new Map<T, number>();
  for (let i = 0; i < input.length; i += 1) {
    index.set(input[i]!, i);
  }

  const out = new Int32Array(drawn.length);
  for (let i = 0; i < drawn.length; i += 1) {
    out[i] = index.get(drawn[i]!) ?? -1;
  }

  return out;
}

function restore<T>(drawn: readonly T[], from: Int32Array, input: readonly T[]): readonly T[] {
  if (drawn.length === input.length && from.every((at, i) => at === i)) {
    return input;
  }

  return drawn.map((item, i) => {
    const at = from[i]!;
    return at < 0 ? item : input[at]!;
  });
}

/** One pass over the drawing: every node, line and frame that is an input object becomes the caller's object again. */
export function rebind(shaped: ShapedGraph, from: ShapeOrigins, input: ShapeInput): ShapedGraph {
  return {
    ...shaped,
    nodes: restore(shaped.nodes, from.nodes, input.nodes),
    edges: restore(shaped.edges, from.edges, input.edges),
    groups: restore(shaped.groups, from.groups, input.groups ?? []),
  };
}

/**
 * The worker's side of the protocol. It keeps every layout it made, and every seed it was sent whole, under its token, so that a seed crosses once;
 * the page drops a token when it lets the layout go (`layoutClient.ts`). A shaped graph is not kept.
 */
export function serveLayouts(post: (message: FromWorker, transfer: Transferable[]) => void): (message: ToWorker) => void {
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
    try {
      if (job.op === 'shape') {
        const shaped = shapeGraph(job.input);
        const from = { nodes: origins(shaped.nodes, job.input.nodes), edges: origins(shaped.edges, job.input.edges), groups: origins(shaped.groups, job.input.groups ?? []) };
        post({ type: 'shaped', id, shaped, origins: from }, [from.nodes.buffer, from.edges.buffer, from.groups.buffer]);
        return;
      }

      const layout = job.op === 'tidy'
        ? runJob({ ...job, previous: resolve(job.previous) })
        : runJob({ ...job, seed: job.seed === undefined ? undefined : resolve(job.seed) });
      held.set(id, layout);
      post({ type: 'done', id, layout }, []);
    } catch (error) {
      const failure = error instanceof Error ? error : new Error(String(error));
      post({ type: 'failed', id, name: failure.name, message: failure.message, stack: failure.stack }, []);
    }
  };
}
