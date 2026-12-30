import { widenFlow, type FlowArrangement } from './flow';
import type { Cuts } from './flowFrames';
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
export function routePlaced(
  model: GraphModel,
  options: FlowOptions,
  arranged: FlowArrangement,
  nodes: readonly PlacedNode[],
  byId: ReadonlyMap<string, PlacedNode>,
  previous: GraphLayout | undefined,
  tidy: boolean,
): RoutedFlow {
  const { flow, groups, steady } = arranged;
  const edges =
    byId.size === model.byId.size
      ? model.edges
      : model.edges.filter(({ from, to }) => byId.has(from) && byId.has(to));
  let wider: ReturnType<typeof widenFlow> | undefined;
  const changed = new Set(steady?.changed);
  const widen = (cuts: Cuts) => {
    wider = widenFlow(wider ?? arranged, wider?.nodes ?? nodes, cuts, options.direction === 'down');
    wider.changed.forEach((id) => changed.add(id));
    return wider;
  };

  // Opening a gap or an aisle translates what lies beyond it. Only an explicit layout or Tidy may do that.
  const routing = routeFlow(
    { edges, byId, flow, options, groups },
    previous?.routing,
    steady?.changed,
    previous === undefined || tidy ? widen : undefined,
  );
  if (wider === undefined) {
    return { nodes, edges, flow, groups, steady, routing };
  }

  return {
    nodes: wider.nodes,
    edges,
    flow: wider.flow,
    groups: wider.groups,
    steady: steady === undefined ? undefined : { ...steady, changed },
    routing,
  };
}
