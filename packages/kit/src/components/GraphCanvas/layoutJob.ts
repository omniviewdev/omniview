import { layoutGraph, tidyGraph, type FlowOptions, type GraphLayout, type PlacedEdge, type PlacedNode } from './layout';
import type { GraphModel } from './model';
import { shapeOpened, type ShapedGraph, type ShapeInput } from './shape';
import type { CanvasNode } from './types';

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
      return shapeOpened(job.input);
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

/**
 * A seed or previous layout crosses once; after that the worker holds it under its token. A layout that the page only relabelled (`relabel` in `drawing.ts`) keeps the
 * ranks and lines of the one under `base`, so only what a relabelling changes crosses.
 */
export type WireLayout =
  | { readonly token: number; readonly layout?: GraphLayout }
  | { readonly token: number; readonly base: number; readonly relabelled: Required<Pick<GraphLayout, 'nodes' | 'groups' | 'groupPaths'>> };

export type WireJob =
  | { readonly op: 'layout'; readonly model: GraphModel; readonly steps: number; readonly flow: FlowOptions; readonly seed: WireLayout | undefined }
  | { readonly op: 'tidy'; readonly model: GraphModel; readonly flow: FlowOptions; readonly previous: WireLayout }
  | WireShape;

/**
 * The originals of a shaping cross as one string: at 4,096 nodes and 13,884 lines WebKit takes 1 ms to write it and 11 ms to clone the same objects. JSON has
 * no Infinity, NaN or -0, which mean something to the shaper (a `stackAt` of Infinity never stacks), so a node that holds one crosses in `exact` as well, cloned
 * whole, by its index. Lines and frames hold no numbers. The choices hold sets, which JSON has not either.
 */
export type WireShape = { readonly op: 'shape'; readonly originals: string; readonly exact: ReadonlyArray<readonly [index: number, node: CanvasNode]>; readonly choices: Omit<ShapeInput, 'nodes' | 'edges' | 'groups'> };

/** Whether JSON gives the number back as it was. */
function plain(value: number | undefined): boolean {
  return value === undefined || (Number.isFinite(value) && !Object.is(value, -0));
}

export function wireShape({ input: { nodes, edges, groups, ...choices } }: ShapeJob): WireShape {
  const exact: Array<readonly [number, CanvasNode]> = [];
  for (let i = 0; i < nodes.length; i += 1) {
    const node = nodes[i]!;
    if (!plain(node.step) || !plain(node.tier) || !plain(node.hiddenConnections) || !plain(node.fold?.stackAt) || !plain(node.findings?.count)) {
      exact.push([i, node]);
    }
  }

  return { op: 'shape', originals: JSON.stringify({ nodes, edges, groups }), exact, choices };
}

export type ToWorker = { readonly type: 'run'; readonly id: number; readonly job: WireJob } | { readonly type: 'drop'; readonly tokens: readonly number[] };

/**
 * An answer's list against the list it was made from, which the page holds: for each item, its index there, or -1 for one that was made (a stack, a bundle, a card
 * that moved), which crosses in `made`. The page puts its own objects back, because a copy through the worker is not the object the page has: what did not change
 * is the same object, and is not drawn again.
 */
export type WireList<T> = { readonly from: Int32Array; readonly made: readonly T[] };

/** The routing state stays in the worker with the layout: only the next layout reads it. A page without its worker routes the lines afresh and moves no card. */
export type WireAnswer = Omit<GraphLayout, 'nodes' | 'byId' | 'edges' | 'routing'> & { readonly nodes: WireList<PlacedNode>; readonly edges: WireList<PlacedEdge> };

export type WireShaped = Omit<ShapedGraph, 'nodes' | 'edges' | 'groups'> & {
  readonly nodes: WireList<ShapedGraph['nodes'][number]>;
  readonly edges: WireList<ShapedGraph['edges'][number]>;
  readonly groups: WireList<ShapedGraph['groups'][number]>;
};

export type FromWorker =
  | { readonly type: 'done'; readonly id: number; readonly layout: WireAnswer }
  | { readonly type: 'shaped'; readonly id: number; readonly shaped: WireShaped }
  | { readonly type: 'failed'; readonly id: number; readonly name: string; readonly message: string; readonly stack: string | undefined };

function wireList<T>(items: readonly T[], input: readonly T[]): WireList<T> {
  const index = new Map<T, number>();
  for (let i = 0; i < input.length; i += 1) {
    index.set(input[i]!, i);
  }

  const from = new Int32Array(items.length);
  const made: T[] = [];
  for (let i = 0; i < items.length; i += 1) {
    const at = index.get(items[i]!) ?? -1;
    from[i] = at;
    if (at < 0) {
      made.push(items[i]!);
    }
  }

  return { from, made };
}

function restore<T>({ from, made }: WireList<T>, input: readonly T[]): readonly T[] {
  if (from.length === input.length && from.every((at, i) => at === i)) {
    return input;
  }

  let next = 0;
  return Array.from(from, (at) => at < 0 ? made[next++]! : input[at]!);
}

/** The shaped graph with the caller's own nodes, lines and frames in it. */
export function restoreShaped(shaped: WireShaped, input: ShapeInput): ShapedGraph {
  return { ...shaped, nodes: restore(shaped.nodes, input.nodes), edges: restore(shaped.edges, input.edges), groups: restore(shaped.groups, input.groups ?? []) };
}

/** The layout with the cards and lines of `previous`, the layout the job was seeded with, wherever the worker kept them. */
export function restoreLayout(answer: WireAnswer, previous: GraphLayout | undefined): GraphLayout {
  const nodes = restore(answer.nodes, previous?.nodes ?? []);
  return { ...answer, nodes, byId: indexNodes(nodes), edges: restore(answer.edges, previous?.edges ?? []) };
}

function indexNodes(nodes: GraphLayout['nodes']): GraphLayout['byId'] {
  return new Map(nodes.map((node) => [node.id, node]));
}

function wireAnswer(layout: GraphLayout, previous: GraphLayout | undefined): WireAnswer {
  const { nodes, byId: _byId, edges, routing: _routing, ...rest } = layout;
  return { ...rest, nodes: wireList(nodes, previous?.nodes ?? []), edges: wireList(edges, previous?.edges ?? []) };
}

/**
 * The worker's side of the protocol. It keeps every layout it made, and every seed it was sent whole, under its token, so that a seed crosses once;
 * the page drops a token when it lets the layout go (`layoutClient.ts`). A shaped graph is not kept.
 */
export function serveLayouts(post: (message: FromWorker, transfer: Transferable[]) => void): (message: ToWorker) => void {
  const held = new Map<number, GraphLayout>();
  const resolve = (wire: WireLayout): GraphLayout => {
    const under = (token: number): GraphLayout => {
      const layout = held.get(token);
      if (layout === undefined) {
        throw new Error(`GraphCanvas layout worker: no layout under token ${token}`);
      }

      return layout;
    };

    if ('base' in wire) {
      const { nodes } = wire.relabelled;
      const layout = { ...under(wire.base), ...wire.relabelled, byId: indexNodes(nodes) };
      held.set(wire.token, layout);
      return layout;
    }

    if (wire.layout !== undefined) {
      held.set(wire.token, wire.layout);
      return wire.layout;
    }

    return under(wire.token);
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
        const originals = JSON.parse(job.originals) as Pick<ShapeInput, 'edges' | 'groups'> & { readonly nodes: CanvasNode[] };
        for (const [index, node] of job.exact) {
          originals.nodes[index] = node;
        }

        const input: ShapeInput = { ...originals, ...job.choices };
        const drawn = shapeOpened(input);
        const shaped: WireShaped = { ...drawn, nodes: wireList(drawn.nodes, input.nodes), edges: wireList(drawn.edges, input.edges), groups: wireList(drawn.groups, input.groups ?? []) };
        post({ type: 'shaped', id, shaped }, [shaped.nodes.from.buffer, shaped.edges.from.buffer, shaped.groups.from.buffer]);
        return;
      }

      const wire = job.op === 'tidy' ? job.previous : job.seed;
      const previous = wire === undefined ? undefined : resolve(wire);
      const layout = job.op === 'tidy' ? runJob({ ...job, previous: previous! }) : runJob({ ...job, seed: previous });
      held.set(id, layout);
      const answer = wireAnswer(layout, previous);
      post({ type: 'done', id, layout: answer }, [answer.nodes.from.buffer, answer.edges.from.buffer]);
    } catch (error) {
      const failure = error instanceof Error ? error : new Error(String(error));
      post({ type: 'failed', id, name: failure.name, message: failure.message, stack: failure.stack }, []);
    }
  };
}
