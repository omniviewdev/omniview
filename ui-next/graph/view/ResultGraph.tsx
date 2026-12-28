import {
  Button,
  formatUnit,
  GraphCanvas,
  GraphViewToggle,
  Stack,
  StatusSummary,
  type GraphLegend,
  type StatusSummaryItem,
} from '@omniviewdev/kit';
import type { Envelope } from '@omniviewdev/runtime/api';
import { visualSource, type VisualReader } from '@omniviewdev/runtime/ui/v2';
import { useLayoutEffect, useMemo, useState } from 'react';
import {
  drawnTarget,
  expansionLane,
  mergeResult,
  projectResult,
  resultGraph,
  resultKinds,
  typeKeysOf,
  type ResultGraph,
} from '../core/resultGraph';
import type { HistoryPort, Selection } from '../core/types';
import { BANNER, CANVAS, LANDMARK, RESULT_GRAPH, SCHEMA, STATUS_LINE, TOOLBAR } from '../words';
import { useGraphPacks } from './useGraphPacks';
import { useNarrow } from './useNarrow';
import { STRUCTURE_ROOM, useStructure, useStructureCanvas } from './useStructure';

const ENTRIES: GraphLegend['entries'] = [
  { kind: 'node', state: 'present', label: CANVAS.keyExists },
  { kind: 'edge', state: 'present', label: SCHEMA.key.joined },
  { kind: 'node', state: 'group', label: RESULT_GRAPH.group },
];
const RING_LEGEND: GraphLegend = {
  title: CANVAS.key,
  entries: [...ENTRIES, { kind: 'more', label: SCHEMA.key.itself }],
};
const FLOW_LEGEND: GraphLegend = {
  title: CANVAS.key,
  entries: [...ENTRIES, { kind: 'node', state: 'unknown', label: CANVAS.keyUnresolved }],
};

type Props = {
  readonly envelope: Envelope;
  readonly at: string;
  readonly kindName: (type: string) => string;
  readonly read: HistoryPort['neighbourhood'];
  readonly selection: Selection;
  readonly onSelect: (kind: 'node' | 'edge', id: string | undefined) => void;
  /** The answer keeps an expansion when the person visits another result view. */
  readonly expanded: ResultGraph | undefined;
  readonly onExpand: (graph: ResultGraph | undefined) => void;
  /** The packs a flow reads its hints from, which it follows. The window's, unless a test says otherwise. */
  readonly visuals?: VisualReader | undefined;
};

/** Only an explicit walk in rings reads neighbours. Structure and the list redraw the bounded answer and any walks already made. */
export default function GraphResult({
  envelope,
  at,
  read,
  kindName,
  selection,
  onSelect,
  expanded,
  onExpand,
  visuals = visualSource,
}: Props) {
  const original = useMemo(() => resultGraph(envelope), [envelope]);
  const graph = expanded ?? original;
  const binding = useStructure('query');
  const { structure, projection, fit, view, onViewChange } = binding;
  // A pack can arrive, or change, after the answer: the flow is drawn again from the hints it holds then, as the explorer's is.
  const packs = useGraphPacks(
    useMemo(() => typeKeysOf(graph), [graph]),
    visuals,
  );
  const flow = useMemo(
    () =>
      projection.layout === 'flow'
        ? projectResult(graph, { ...projection, kindName, graphVisuals: packs, formatUnit })
        : undefined,
    [graph, kindName, projection, packs],
  );
  const structured = useStructureCanvas(binding, flow);
  const [bar, narrow] = useNarrow<HTMLDivElement>(STRUCTURE_ROOM);
  const selected = drawnTarget(graph, selection, projection.layout);
  const kinds = useMemo(() => flow?.kinds ?? resultKinds(graph, kindName), [flow, graph, kindName]);
  const instant = envelope.meta.asOf || at;
  const lane = useMemo(() => expansionLane(read, instant), [read, instant]);
  useLayoutEffect(() => lane.stop, [lane, envelope]);
  const [activity, setActivity] = useState<{
    readonly of: Envelope;
    readonly id: string;
    readonly kind: 'busy' | 'failed';
  }>();
  const phase = activity?.of === envelope ? activity : undefined;

  const expand = (id: string): void => {
    const node = graph.byId.get(id);
    if (node === undefined || (lane.busy() && lane.key() === id)) {
      return;
    }

    setActivity({ of: envelope, id, kind: 'busy' });
    lane.start(id, node.resource, (outcome) => {
      // A reconnect can change a connection's authority. A walk rooted elsewhere cannot expand this answer.
      if (
        outcome.ok &&
        (outcome.answer.nodes.length === 0 || outcome.answer.nodes[0].resource.addressKey === id)
      ) {
        onExpand(mergeResult(graph, outcome.answer));
        setActivity(undefined);
      } else {
        setActivity({ of: envelope, id, kind: 'failed' });
      }
    });
  };

  const reset = (): void => {
    lane.stop();
    setActivity(undefined);
    if (
      selection !== undefined &&
      !(selection.kind === 'node'
        ? original.byId.has(selection.id) || original.hidden.has(selection.id)
        : original.edgeIds.has(selection.id))
    ) {
      onSelect(selection.kind, undefined);
    }

    onExpand(undefined);
  };

  const resources = RESULT_GRAPH.count(
    graph.byId.size,
    graph.totalNodes,
    STATUS_LINE.resources(graph.totalNodes),
  );
  const relationships = RESULT_GRAPH.count(
    flow?.edges.length ?? graph.connections.length,
    graph.totalEdges,
    STATUS_LINE.relationships(graph.totalEdges),
  );
  const status: StatusSummaryItem[] = [resources, relationships];
  if (graph.cut) {
    status.push({ badge: { icon: 'ellipsis', label: RESULT_GRAPH.cut } });
  }

  if (graph.partial) {
    status.push({ badge: { icon: 'circle-dashed', ...SCHEMA.marks.partial } });
  }

  if (phase?.kind === 'busy') {
    status.push({ status: { role: 'progress', label: STATUS_LINE.marks.updating.label } });
  } else if (phase?.kind === 'failed') {
    status.push({ badge: { icon: 'triangle-alert', label: CANVAS.failed } });
  }

  const counts = RESULT_GRAPH.summary(resources, relationships);
  return (
    <Stack gap={4}>
      <div ref={bar}>
        <GraphViewToggle
          label={TOOLBAR.view}
          view={view}
          onViewChange={onViewChange}
          structure={structure}
          compact={narrow}
        />
      </div>
      <GraphCanvas
        {...structured}
        state="ready"
        label={RESULT_GRAPH.label(counts)}
        status={counts}
        time={envelope.meta.live ? 'live' : 'past'}
        nodes={flow?.nodes ?? graph.nodes}
        edges={flow?.edges ?? graph.edges}
        kinds={kinds}
        nouns={{ node: CANVAS.nodes, edge: CANVAS.edges }}
        view={view}
        onViewChange={onViewChange}
        fit={fit}
        centreId={flow === undefined ? graph.centreId : undefined}
        steps={1}
        ringLabels={flow === undefined ? graph.ringLabels : undefined}
        legend={flow === undefined ? RING_LEGEND : FLOW_LEGEND}
        selectedId={selected?.kind === 'node' ? selected.id : undefined}
        selectedEdgeId={selected?.kind === 'edge' ? selected.id : undefined}
        onSelect={(id) => {
          onSelect('node', id);
        }}
        onSelectEdge={(id) => {
          onSelect('edge', id);
        }}
        onActivate={flow === undefined ? expand : undefined}
      />
      <Stack direction="row" align="center" justify="between" gap={8}>
        <StatusSummary label={LANDMARK.status} items={status} />
        {expanded === undefined && phase === undefined ? null : (
          <Stack direction="row" gap={4}>
            {phase?.kind === 'failed' && flow === undefined ? (
              <Button
                size="row"
                variant="ghost"
                onClick={() => {
                  expand(phase.id);
                }}
              >
                {BANNER.retry}
              </Button>
            ) : null}
            <Button size="row" variant="ghost" onClick={reset}>
              {RESULT_GRAPH.reset}
            </Button>
          </Stack>
        )}
      </Stack>
    </Stack>
  );
}
