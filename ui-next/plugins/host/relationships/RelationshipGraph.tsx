import {
  GraphCanvas,
  isStatusRole,
  ListRows,
  Notice,
  type CanvasNode,
  type GraphFlowDirection,
  type GraphView,
  type ListRow,
} from '@omniviewdev/kit';
import {
  idOfEdge,
  NAME_FACT,
  openResource,
  projectGraph,
  useGraphBinding,
  type GraphProjection,
  type SceneEdge,
  type SceneNode,
} from '@omniviewdev/runtime/api';
import type { GraphNode } from '@omniviewdev/runtime/models';
import { addressKey, unobservedSet, type GraphShowResultV1 } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useMemo, useState } from 'react';
import { SCENE_WORDS } from '../../../graph/words';
import { AROUND } from './lenses';
import { idOf, trustedOf, type Row } from './model';
import type { RelationshipGraphData } from './read';
import type { Refreshes } from './refreshes';
import styles from './RelationshipsSection.module.css';
import { GRAPH, ROW_MARKS, STATES } from './words';

/** What a card says of the state of its resource: only what the read holds of one that is there, and no meaning that the kit has no sign for. */
function statusOf({ state, unresolved, attributes }: GraphNode): CanvasNode['status'] {
  const role = attributes?.statusRole;
  return state === 'live' && !unresolved && typeof role === 'string' && isStatusRole(role)
    ? { label: STATES[role], role }
    : undefined;
}

export type Statuses = ReadonlyMap<string, CanvasNode['status']>;
const NO_STATUSES: Statuses = new Map();

/** The states of the resources, read apart from the relationships: a read that fails or lags says nothing here, and takes nothing from the graph. */
export function useStatuses(
  states: RelationshipGraphData['states'],
  refreshes: Refreshes,
): Statuses {
  const { data, state, refresh } = useGraphBinding(states);
  useEffect(
    () =>
      refreshes.subscribe(() => {
        void refresh().catch(() => undefined);
      }),
    [refreshes, refresh],
  );

  // An answer that nothing keeps current says how things were, not how they are. One that lost to a newer version is read again at once.
  const isCurrent =
    (state.phase === 'ready' && state.freshness === 'live') ||
    state.error?.reason === 'population_changed';
  return useMemo(() => {
    if (!isCurrent || data === undefined) {
      return NO_STATUSES;
    }

    const missing = unobservedSet(trustedOf(data.coverage).coverage.unobserved);
    return new Map(
      data.nodes
        .filter(
          ({ stub, resource }) => stub === undefined && !missing.holds(resource.reference.address),
        )
        .map((node) => [idOf(node), statusOf(node)]),
    );
  }, [data, isCurrent]);
}

/**
 * The cards of a projection as the rows say them. A live walk can cite a name without checking it: only the row knows whether that means “Only referenced” or “Not found”, and whether it can be opened. A kind is said by the catalog of the plugin of the
 * resource, as its row says it: two plugins that share a token have two kinds, so the card names its own.
 */
export function cardsOf(
  projection: Pick<GraphProjection, 'nodes' | 'kinds'>,
  rows: ReadonlyMap<string, Row>,
  statuses: Statuses,
  fold: CanvasNode['fold'],
): Pick<GraphProjection, 'nodes' | 'kinds'> {
  const kinds = { ...projection.kinds };
  const nodes = projection.nodes.map((node) => {
    const row = rows.get(node.id);
    const held = projection.kinds[node.kind];
    const kind =
      row === undefined || held === undefined || held.label === row.kind
        ? node.kind
        : `${node.kind}\u0000${row.kind}`;
    if (row !== undefined && held !== undefined && kind !== node.kind) {
      kinds[kind] = { ...held, label: row.kind };
    }

    return {
      ...node,
      live: row?.resource !== undefined,
      stateLabel: row?.states.length
        ? row.states.map((state) => ROW_MARKS[state].label).join(', ')
        : node.stateLabel,
      kind,
      status: statuses.get(node.id) ?? node.status,
      fold: { ...node.fold, ...fold },
    };
  });
  return { nodes, kinds };
}

// Membership comes from the rows, not a traversal. In particular, the hub may include an owner for indentation that has no relationship to the centre, or a stub outside this caller's reach.
function drawingOf(
  { answer, centre, groups, names, called }: RelationshipGraphData,
  statuses: Statuses,
) {
  const missing = unobservedSet(answer.coverage.unobserved);
  const ids: Array<string | undefined> = [];
  const nodes: SceneNode[] = [];
  const rows = new Map<string, Row>();
  const include = (index: number, node: GraphNode) => {
    const { resource, depth, state, unresolved } = node;
    const id = idOf(node);
    ids[index] = id;
    nodes.push({
      id,
      resource,
      attributes: { [NAME_FACT]: called.get(id) },
      depth,
      state,
      unresolved,
      unobserved: missing.holds(resource.reference.address),
    });
    return id;
  };

  const centreId = include(0, centre);
  for (const group of groups) {
    for (const row of group.rows) {
      if (ids[row.nodeIndex] === undefined) {
        const id = include(row.nodeIndex, answer.nodes[row.nodeIndex]);
        rows.set(id, row);
      }
    }
  }

  // Only the relationships of the centre, as the rows have them. One between two neighbours would put them in different columns, and the line of the farther one to the centre would go round the outside.
  // Source and target already reflect inverse declarations. Preserve the read's sense, strength and age for the shared projection.
  const edges: SceneEdge[] = [];
  const seen = new Set<string>();
  for (const edge of answer.edges) {
    const source = ids[edge.source];
    const target = ids[edge.target];
    if (
      source === undefined ||
      target === undefined ||
      source === target ||
      (source !== centreId && target !== centreId)
    ) {
      continue;
    }

    const id = idOfEdge(edge, source, target);
    if (!seen.has(id)) {
      seen.add(id);
      edges.push({ id, edge, source, target });
    }
  }

  const projection = projectGraph(nodes, edges, {
    layout: 'flow',
    lens: AROUND,
    kindName: (type) => names.get(type) ?? type,
    words: SCENE_WORDS,
  });
  // What the object refers to stands beside it on cards of its own: docked on the object, three names would share the width of one card. Many of one kind stand on one card. Their owner may not be drawn, so they stack by the object, which is all that they are connected to here.
  const cards = cardsOf(projection, rows, statuses, { dock: false, stackOnNeighbour: true });
  return { drawing: { ...projection, ...cards, centreId }, rows };
}

/** The page can have a saved authority; the binding refreshes it. Nothing else about the granted object may change. */
export function canContinue({
  request,
  centre,
}: Pick<RelationshipGraphData, 'request' | 'centre'>): boolean {
  const { resource } = centre;
  const { address, incarnation } = request.reference;
  return (
    centre.state === 'live' &&
    !centre.unresolved &&
    request.plugin === resource.pluginID &&
    request.connection === resource.route.connection &&
    (!incarnation || incarnation === resource.reference.incarnation) &&
    addressKey({ ...address, authority: resource.reference.address.authority }) ===
      resource.addressKey
  );
}

type Props = {
  readonly data: RelationshipGraphData;
  readonly refreshes: Refreshes;
  readonly direction: GraphFlowDirection | undefined;
  readonly onDirectionChange: (direction: GraphFlowDirection) => void;
  readonly onViewChange: (view: GraphView) => void;
  readonly openInGraph: (() => GraphShowResultV1) | undefined;
  readonly rowOf: (row: Row) => ListRow;
};

export function RelationshipGraph({
  data,
  refreshes,
  direction,
  onDirectionChange,
  onViewChange,
  openInGraph,
  rowOf,
}: Props) {
  const statuses = useStatuses(data.states, refreshes);
  const { drawing, rows } = useMemo(() => drawingOf(data, statuses), [data, statuses]);
  const [selectedId, setSelectedId] = useState<string>();
  const [selectedEdgeId, setSelectedEdgeId] = useState<string>();
  const [refusal, setRefusal] = useState<string>();
  const selected = selectedId === undefined ? undefined : rows.get(selectedId);
  const openElsewhere =
    openInGraph !== undefined && canContinue(data)
      ? {
          label: GRAPH.open,
          onOpen: () => {
            const result = openInGraph();
            setRefusal(result.ok ? undefined : result.reason);
          },
        }
      : undefined;

  return (
    <>
      <div className={styles.graph} data-graph-seat="">
        <GraphCanvas
          {...drawing}
          state="ready"
          layout="flow"
          label={GRAPH.label(
            data.called.get(idOf(data.centre)) ?? data.centre.resource.reference.address.id,
            drawing.nodes.length,
            drawing.edges.length,
          )}
          nouns={GRAPH.nouns}
          direction={direction ?? drawing.direction}
          onDirectionChange={onDirectionChange}
          view="graph"
          viewToggle="external"
          onViewChange={onViewChange}
          selectedId={selectedId}
          onSelect={setSelectedId}
          selectedEdgeId={selectedEdgeId}
          onSelectEdge={setSelectedEdgeId}
          onActivate={(id) => {
            const resource = rows.get(id)?.resource;
            if (resource !== undefined && openResource(resource) === 'unavailable') {
              // The selected row's ResourceRef shows the same “No page” mark as in the list.
              setSelectedId(id);
            }
          }}
          openElsewhere={openElsewhere}
        />
      </div>
      {openElsewhere !== undefined && refusal !== undefined ? (
        <Notice tone="warning" live="alert" title={GRAPH.open}>
          {refusal}
        </Notice>
      ) : null}
      {selected === undefined ? null : <ListRows label={GRAPH.selected} rows={[rowOf(selected)]} />}
    </>
  );
}
