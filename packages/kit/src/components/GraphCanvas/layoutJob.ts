import {
  layoutGraph,
  tidyGraph,
  type FlowOptions,
  type GraphLayout,
  type PlacedEdge,
  type PlacedNode,
} from './layout';
import type { GraphModel } from './model';
import { flowWordPlaces, type WordPlaces } from './scene';
import { shapeOpened, type ShapedGraph, type ShapeInput } from './shape';
import type { CanvasEdge, CanvasNode, GraphSlot } from './types';

/**
 * Work a worker can do: pure functions of plain data (`shapeGraph`, `layoutGraph` and `tidyGraph`). `slots` are only what the words of the lines keep clear of, so a
 * change of them asks for no new layout.
 */
export type LayoutJob = { readonly slots?: readonly GraphSlot[] | undefined } & (
  | {
      readonly op: 'layout';
      readonly model: GraphModel;
      readonly steps: number;
      readonly flow: FlowOptions;
      readonly seed: GraphLayout | undefined;
    }
  | {
      readonly op: 'tidy';
      readonly model: GraphModel;
      readonly flow: FlowOptions;
      readonly previous: GraphLayout;
    }
);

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
      return (
        x.nodes === y.nodes &&
        x.edges === y.edges &&
        x.groups === y.groups &&
        x.centreId === y.centreId &&
        x.selectedId === y.selectedId &&
        x.selectedEdgeId === y.selectedEdgeId &&
        x.protectedIds === y.protectedIds &&
        x.expanded === y.expanded &&
        x.expandedGroups === y.expandedGroups &&
        x.budget === y.budget
      );
    }

    case 'tidy':
      return (
        b.op === 'tidy' && a.model === b.model && a.flow === b.flow && a.previous === b.previous
      );
    case 'layout':
      return (
        b.op === 'layout' &&
        a.model === b.model &&
        a.flow === b.flow &&
        a.steps === b.steps &&
        a.seed === b.seed
      );
  }
}

/**
 * A seed or previous layout crosses once; after that the worker holds it under its token. A layout that the page only relabelled (`relabel` in `drawing.ts`) keeps the
 * ranks and lines of the one under `base`, so only what a relabelling changes crosses.
 */
export type WireLayout =
  | { readonly token: number; readonly layout?: GraphLayout }
  | {
      readonly token: number;
      readonly base: number;
      readonly relabelled: Required<Pick<GraphLayout, 'nodes' | 'groups' | 'groupPaths'>>;
    };

export type WireJob =
  | {
      readonly op: 'layout';
      readonly model: GraphModel;
      readonly steps: number;
      readonly flow: FlowOptions;
      readonly seed: WireLayout | undefined;
      readonly slots: LayoutJob['slots'];
    }
  | {
      readonly op: 'tidy';
      readonly model: GraphModel;
      readonly flow: FlowOptions;
      readonly previous: WireLayout;
      readonly slots: LayoutJob['slots'];
    }
  | WireShape;

/** What a shaping needs besides its nodes and lines, which cross before it (`WirePart`). The choices hold sets, which JSON has not. */
export type WireShape = {
  readonly op: 'shape';
  readonly rest: Omit<ShapeInput, 'nodes' | 'edges'>;
};

/**
 * The nodes and lines of a shaping cross as strings: at 4,096 nodes and 13,884 lines WebKit takes 1 ms to write them and 11 ms to clone the same objects. They are
 * written in parts, so that the page can stop between two of them. JSON has no Infinity, NaN or -0, which mean something to the shaper (a `stackAt` of Infinity never
 * stacks), so a node that holds one crosses in `exact` as well, cloned whole, by its index. Lines hold no numbers.
 */
export type WirePart =
  | {
      readonly nodes: string;
      readonly exact: ReadonlyArray<readonly [index: number, node: CanvasNode]>;
    }
  | { readonly edges: string };

/** The nodes or lines of one part: a small share of a millisecond to write. */
const PART = 256;

/** Whether JSON gives the number back as it was. */
function plain(value: number | undefined): boolean {
  return value === undefined || (Number.isFinite(value) && !Object.is(value, -0));
}

export function* wireOriginals({ nodes, edges }: ShapeInput): Generator<WirePart, void> {
  for (let start = 0; start < nodes.length; start += PART) {
    const exact: Array<readonly [number, CanvasNode]> = [];
    const part = nodes.slice(start, start + PART);
    for (const [i, node] of part.entries()) {
      if (
        !plain(node.step) ||
        !plain(node.tier) ||
        !plain(node.hiddenConnections) ||
        !plain(node.fold?.stackAt) ||
        !plain(node.findings?.count)
      ) {
        exact.push([start + i, node]);
      }
    }

    yield { nodes: JSON.stringify(part), exact };
  }

  for (let start = 0; start < edges.length; start += PART) {
    yield { edges: JSON.stringify(edges.slice(start, start + PART)) };
  }
}

/** `part` belongs to the shaping that a `run` with the same id asks for. `drop` lets layouts go, and the parts of a shaping that is not asked for after all. */
export type ToWorker =
  | { readonly type: 'part'; readonly id: number; readonly part: WirePart }
  | { readonly type: 'run'; readonly id: number; readonly job: WireJob }
  | { readonly type: 'drop'; readonly tokens: readonly number[] };

/**
 * An answer's list against the list it was made from, which the page holds: for each item, its index there, or -1 for one that was made (a stack, a bundle, a card
 * that moved), which crosses in `made`. The page puts its own objects back, because a copy through the worker is not the object the page has: what did not change
 * is the same object, and is not drawn again.
 */
export type WireList<T> = { readonly from: Int32Array; readonly made: readonly T[] };

/** The routing state stays in the worker with the layout: only the next layout reads it. A page without its worker routes the lines afresh and moves no card. */
export type WireAnswer = Omit<GraphLayout, 'nodes' | 'byId' | 'edges' | 'routing'> & {
  readonly nodes: WireList<PlacedNode>;
  readonly edges: WireList<PlacedEdge>;
};

export type WireShaped = Omit<ShapedGraph, 'nodes' | 'edges' | 'groups'> & {
  readonly nodes: WireList<ShapedGraph['nodes'][number]>;
  readonly edges: WireList<ShapedGraph['edges'][number]>;
  readonly groups: WireList<ShapedGraph['groups'][number]>;
};

export type FromWorker =
  | {
      readonly type: 'done';
      readonly id: number;
      readonly layout: WireAnswer;
      readonly words: WordPlaces;
    }
  | { readonly type: 'shaped'; readonly id: number; readonly shaped: WireShaped }
  | {
      readonly type: 'failed';
      readonly id: number;
      readonly name: string;
      readonly message: string;
      readonly stack: string | undefined;
    };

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
  return Array.from(from, (at) => (at < 0 ? made[next++]! : input[at]!));
}

/** The shaped graph with the caller's own nodes, lines and frames in it. */
export function restoreShaped(shaped: WireShaped, input: ShapeInput): ShapedGraph {
  return {
    ...shaped,
    nodes: restore(shaped.nodes, input.nodes),
    edges: restore(shaped.edges, input.edges),
    groups: restore(shaped.groups, input.groups ?? []),
  };
}

/** The layout with the cards and lines of `previous`, the layout the job was seeded with, wherever the worker kept them. */
export function restoreLayout(answer: WireAnswer, previous: GraphLayout | undefined): GraphLayout {
  const nodes = restore(answer.nodes, previous?.nodes ?? []);
  return {
    ...answer,
    nodes,
    byId: indexNodes(nodes),
    edges: restore(answer.edges, previous?.edges ?? []),
  };
}

/**
 * The places the worker found for the words of a layout's lines, and what else they were found from. A drawing of the layout with anything else finds them again.
 * Never the job: it holds the layout before, which is a key here too, so each layout would keep every one before it.
 */
type FoundWords = {
  readonly model: GraphModel;
  readonly docked: FlowOptions['docked'];
  readonly slots: LayoutJob['slots'];
  readonly words: WordPlaces;
};

const foundWords = new WeakMap<GraphLayout, FoundWords>();

/** What `wordsFound` compares, and the places. */
export function wordsOfJob({ model, flow, slots }: LayoutJob, words: WordPlaces): FoundWords {
  return { model, docked: flow.docked, slots, words };
}

export function keepWords(layout: GraphLayout, found: FoundWords): void {
  foundWords.set(layout, found);
}

export function wordsFound(
  layout: GraphLayout,
  model: GraphModel,
  docked: FlowOptions['docked'],
  slots: LayoutJob['slots'],
): WordPlaces | undefined {
  const found = foundWords.get(layout);
  return found?.model === model && found.docked === docked && found.slots === slots
    ? found.words
    : undefined;
}

function indexNodes(nodes: GraphLayout['nodes']): GraphLayout['byId'] {
  return new Map(nodes.map((node) => [node.id, node]));
}

function wireAnswer(layout: GraphLayout, previous: GraphLayout | undefined): WireAnswer {
  const { nodes, byId: _byId, edges, routing: _routing, ...rest } = layout;
  return {
    ...rest,
    nodes: wireList(nodes, previous?.nodes ?? []),
    edges: wireList(edges, previous?.edges ?? []),
  };
}

/**
 * The worker's side of the protocol. It keeps every layout it made, and every seed it was sent whole, under its token, so that a seed crosses once;
 * the page drops a token when it lets the layout go (`layoutClient.ts`). A shaped graph is not kept.
 */
export function serveLayouts(
  post: (message: FromWorker, transfer: Transferable[]) => void,
): (message: ToWorker) => void {
  const held = new Map<number, GraphLayout>();
  const parts = new Map<number, { readonly nodes: CanvasNode[]; readonly edges: CanvasEdge[] }>();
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
        parts.delete(token);
      }

      return;
    }

    const { id } = message;
    if (message.type === 'part') {
      const { part } = message;
      let originals = parts.get(id);
      if (originals === undefined) {
        originals = { nodes: [], edges: [] };
        parts.set(id, originals);
      }

      if ('edges' in part) {
        originals.edges.push(...(JSON.parse(part.edges) as CanvasEdge[]));
        return;
      }

      originals.nodes.push(...(JSON.parse(part.nodes) as CanvasNode[]));
      for (const [index, node] of part.exact) {
        originals.nodes[index] = node;
      }

      return;
    }

    const { job } = message;
    try {
      if (job.op === 'shape') {
        const input: ShapeInput = { nodes: [], edges: [], ...parts.get(id), ...job.rest };
        parts.delete(id);
        const drawn = shapeOpened(input);
        const shaped: WireShaped = {
          ...drawn,
          nodes: wireList(drawn.nodes, input.nodes),
          edges: wireList(drawn.edges, input.edges),
          groups: wireList(drawn.groups, input.groups ?? []),
        };
        post({ type: 'shaped', id, shaped }, [
          shaped.nodes.from.buffer,
          shaped.edges.from.buffer,
          shaped.groups.from.buffer,
        ]);
        return;
      }

      const wire = job.op === 'tidy' ? job.previous : job.seed;
      const previous = wire === undefined ? undefined : resolve(wire);
      const layout =
        job.op === 'tidy'
          ? runJob({ ...job, previous: previous! })
          : runJob({ ...job, seed: previous });
      held.set(id, layout);
      const answer = wireAnswer(layout, previous);
      const words = flowWordPlaces(job.model, layout, job.flow.docked, job.slots);
      post({ type: 'done', id, layout: answer, words }, [
        answer.nodes.from.buffer,
        answer.edges.from.buffer,
        words.buffer,
      ]);
    } catch (error) {
      const failure = error instanceof Error ? error : new Error(String(error));
      post(
        { type: 'failed', id, name: failure.name, message: failure.message, stack: failure.stack },
        [],
      );
    }
  };
}
