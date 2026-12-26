import { GraphCanvas, ListRows, Notice, type GraphFlowDirection, type GraphView, type ListRow } from '@omniviewdev/kit';
import { graphLenses, idOfEdge, openResource, projectGraph, type GraphLens, type SceneEdge, type SceneNode } from '@omniviewdev/runtime/api';
import type { GraphEdge, GraphNode } from '@omniviewdev/runtime/models';
import { addressKey, roleOf, unobservedSet, type GraphShowResultV1 } from '@omniviewdev/runtime/ui/v2';
import { useMemo, useState } from 'react';
import { SCENE_WORDS } from '../../../graph/words';
import type { Row } from './model';
import type { RelationshipGraphData } from './read';
import styles from './RelationshipsSection.module.css';
import { GRAPH, ROW_MARKS } from './words';

/** The frames and folds of ownership, with every relationship in the ranks. Around one object most relationships are not of ownership. Left out of the ranks, they would join cards of one column, and their lines would have to go round the others. */
const AROUND: GraphLens = { ...graphLenses.ownership, spine: ['hierarchy', 'flow', 'reference', 'placement'] };

/** The owners whose neighbours of one kind and place are enough to stand on one card. The canvas stacks siblings by the line to their owner. */
function stackingOwners(answer: RelationshipGraphData['answer'], ids: ReadonlyArray<string | undefined>): (edge: GraphEdge) => boolean {
  const alike = new Map<string, Set<number>>();
  const keyOf = ({ source, target }: GraphEdge) => {
    const { type, scope } = answer.nodes[target].resource.reference.address;
    return JSON.stringify([source, type, scope]);
  };

  const isOwned = ({ type, source, target }: GraphEdge) => ids[source] !== undefined && ids[target] !== undefined && roleOf(type).role === 'hierarchy';
  for (const edge of answer.edges) {
    if (isOwned(edge)) {
      const key = keyOf(edge);
      const owned = alike.get(key) ?? new Set();
      alike.set(key, owned.add(edge.target));
    }
  }

  return (edge) => isOwned(edge) && alike.get(keyOf(edge))!.size >= AROUND.fold.stackAt;
}

// Membership comes from the rows, not a traversal. In particular, the hub may include an owner for indentation that has no relationship to the centre, or a stub outside this caller's reach.
function drawingOf({ answer, centre, groups, names }: RelationshipGraphData) {
  const missing = unobservedSet(answer.coverage.unobserved);
  const ids: Array<string | undefined> = [];
  const nodes: SceneNode[] = [];
  const rows = new Map<string, Row>();
  const include = (index: number, node: GraphNode) => {
    const { resource, depth, state, unresolved } = node;
    // Keep the route and incarnation distinct even when the address, and therefore its visual, is shared.
    const id = JSON.stringify([resource.pluginID, resource.route.connection, resource.addressKey, resource.reference.incarnation]);
    ids[index] = id;
    nodes.push({ id, resource, depth, state, unresolved, unobserved: missing.holds(resource.reference.address) });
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

  // Only the relationships of the centre, as the rows have them. One between two neighbours would put them in different columns, and the line of the farther one to the centre would go round the outside. The lines of an owner stay where they make a stack: many cards of one kind would be too small to read.
  // Source and target already reflect inverse declarations. Preserve the read's sense, strength and age for the shared projection.
  const isStacked = stackingOwners(answer, ids);
  const edges: SceneEdge[] = [];
  const seen = new Set<string>();
  for (const edge of answer.edges) {
    const source = ids[edge.source];
    const target = ids[edge.target];
    if (source === undefined || target === undefined || source === target || (source !== centreId && target !== centreId && !isStacked(edge))) {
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
  // A live walk can cite a name without checking it. Only the row knows whether that means “Only referenced” or “Not found”, and whether it can be opened.
  const cards = projection.nodes.map((node) => {
    const row = rows.get(node.id);
    const live = row?.resource !== undefined;
    const stateLabel = row?.states.length ? row.states.map((state) => ROW_MARKS[state].label).join(', ') : node.stateLabel;
    // A kind is said by the catalog of the plugin of the resource, as its row says it: two plugins that share a token have two kinds, so the card names its own.
    const kind = row === undefined || projection.kinds[node.kind]?.label === row.kind ? node.kind : `${node.kind}\u0000${row.kind}`;
    return live === node.live && stateLabel === node.stateLabel && kind === node.kind ? node : { ...node, live, stateLabel, kind };
  });
  const kinds = { ...projection.kinds };
  for (const [index, card] of cards.entries()) {
    const held = projection.nodes[index];
    if (held !== undefined && card.kind !== held.kind && projection.kinds[held.kind] !== undefined) {
      kinds[card.kind] = { ...projection.kinds[held.kind], label: rows.get(card.id)?.kind ?? projection.kinds[held.kind].label };
    }
  }

  return { drawing: { ...projection, nodes: cards, kinds, centreId }, rows };
}

/** The page can have a saved authority; the binding refreshes it. Nothing else about the granted object may change. */
function canContinue({ request, centre }: RelationshipGraphData): boolean {
  const { resource } = centre;
  const { address, incarnation } = request.reference;
  return centre.state === 'live' && !centre.unresolved
    && request.plugin === resource.pluginID && request.connection === resource.route.connection
    && (!incarnation || incarnation === resource.reference.incarnation)
    && addressKey({ ...address, authority: resource.reference.address.authority }) === resource.addressKey;
}

type Props = {
  readonly data: RelationshipGraphData;
  readonly direction: GraphFlowDirection | undefined;
  readonly onDirectionChange: (direction: GraphFlowDirection) => void;
  readonly onViewChange: (view: GraphView) => void;
  readonly openInGraph: (() => GraphShowResultV1) | undefined;
  readonly rowOf: (row: Row) => ListRow;
};

export function RelationshipGraph({ data, direction, onDirectionChange, onViewChange, openInGraph, rowOf }: Props) {
  const { drawing, rows } = useMemo(() => drawingOf(data), [data]);
  const [selectedId, setSelectedId] = useState<string>();
  const [selectedEdgeId, setSelectedEdgeId] = useState<string>();
  const [refusal, setRefusal] = useState<string>();
  const selected = selectedId === undefined ? undefined : rows.get(selectedId);
  const openElsewhere = openInGraph !== undefined && canContinue(data) ? {
    label: GRAPH.open,
    onOpen: () => {
      const result = openInGraph();
      setRefusal(result.ok ? undefined : result.reason);
    },
  } : undefined;

  return (
    <>
      <div className={styles.graph}>
        <GraphCanvas
          {...drawing}
          state="ready"
          layout="flow"
          label={GRAPH.label(data.centre.resource.reference.address.id, drawing.nodes.length, drawing.edges.length)}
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
      {openElsewhere !== undefined && refusal !== undefined ? <Notice tone="warning" live="alert" title={GRAPH.open}>{refusal}</Notice> : null}
      {selected === undefined ? null : <ListRows label={GRAPH.selected} rows={[rowOf(selected)]} />}
    </>
  );
}
