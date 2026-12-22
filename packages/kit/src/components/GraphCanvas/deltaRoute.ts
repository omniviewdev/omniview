import { widenFlow, type FlowArrangement } from './flow';
import type { FlowOptions, GraphLayout, PlacedNode } from './layout';
import type { GraphModel } from './model';
import { routeFlow, type RoutingResult } from './route';

type RoutedFlow = Pick<FlowArrangement, 'flow' | 'groups'> & {
  readonly nodes: readonly PlacedNode[];
  readonly edges: GraphModel['edges'];
  readonly steady: FlowArrangement['steady'];
  readonly routing: RoutingResult;
};

/** Waiting nodes still belong to the model and list, but have neither ports nor obstacles.
 * The previous assignment invalidates shared gaps, changed ports and obstructed paths. */
export function routePlaced(model: GraphModel, options: FlowOptions, arranged: FlowArrangement, nodes: readonly PlacedNode[], byId: ReadonlyMap<string, PlacedNode>, previous: GraphLayout | undefined, tidy: boolean): RoutedFlow {
  const { flow, groups, steady } = arranged;
  const edges = byId.size === model.byId.size ? model.edges : model.edges.filter(({ from, to }) => byId.has(from) && byId.has(to));
  // Opening a gap translates every later band. Only an explicit layout or Tidy may do that.
  const canWiden = previous === undefined || tidy;
  let wider: ReturnType<typeof widenFlow>;
  const routing = routeFlow({ edges, byId, flow, options }, previous?.routing, steady?.changed, canWiden ? (gaps) => wider = widenFlow(arranged, nodes, gaps, options.direction === 'down') : undefined);
  if (wider === undefined) {
    return { nodes, edges, flow, groups, steady, routing };
  }

  // The second pass only needed the moves from widening. Report all moves since the seed.
  if (steady !== undefined) {
    for (const id of steady.changed) {
      wider.changed.add(id);
    }
  }

  return { nodes: wider.nodes, edges, flow: wider.flow, groups: wider.groups, steady: steady === undefined ? undefined : { ...steady, changed: wider.changed }, routing };
}
