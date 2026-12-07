import { buildRows, type GraphRow } from './describe';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import type { GraphEdge, GraphKind, GraphLayoutKind, GraphNode, GraphSlot, GraphWords } from './types';
import { wordsOf } from './words';

export type GraphRowsInput = {
  readonly nodes: readonly GraphNode[];
  readonly edges: readonly GraphEdge[];
  readonly kinds: Readonly<Record<string, GraphKind>>;
  readonly centreId: string;
  /** Default `rings`; the order of the rows follows the layout, so it has to be the canvas's. */
  readonly layout?: GraphLayoutKind | undefined;
  /** Default 2, as the canvas's `steps`. */
  readonly steps?: number | undefined;
  /** The canvas's slots: each is a note on the row of its node. */
  readonly slots?: readonly GraphSlot[] | undefined;
  readonly words?: Partial<GraphWords> | undefined;
};

/**
 * The rows of a graph's text alternative: one for each node, in the reading order of the canvas (the centre, then each ring as it comes around), each with its kind and state in words and every connection read from it. The canvas
 * and `GraphList` are made from these rows, so a host that shows the nodes and connections in a table of its own gets the same ones the picture draws, and in the same order. The input is the canvas's: the same nodes,
 * connections, kinds, centre, layout, steps and slots.
 */
export function graphRows({ nodes, edges, kinds, centreId, layout = 'rings', steps = 2, slots, words }: GraphRowsInput): GraphRow[] {
  const model = buildModel(nodes, edges, centreId);
  return buildRows(model, layoutGraph(model, layout, steps), kinds, wordsOf(words), slots);
}
