import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import {
  Badge,
  Button,
  GraphCanvas,
  GraphControls,
  GraphKey,
  Field,
  HoverCardHost,
  KeyValue,
  Notice,
  Select,
  Stack,
  Status,
  Text,
  Toggle,
  VisualSourceProvider,
  formatSeverity,
  graphPathData,
  type CanvasEdge,
  type GraphCanvasReady,
  type GraphEngine,
  type GraphEngineFrame,
  type GraphFlowDirection,
  type GraphGroup,
  type GraphKind,
  type GraphLegend,
  type CanvasNode,
  type GraphSlot,
  type GraphTime,
  type GraphView,
  type GraphViewport,
  type HoverCardContent,
  type KeyValueRow,
  type Severity,
  type StatusRole,
  type VisualSource,
} from '@omniviewdev/kit';
import styles from './GraphCanvas.examples.module.css';
import {
  FLOW_KINDS,
  SAMPLE_KINDS,
  SAMPLE_NOUNS,
  basicGraph,
  chainGraph,
  compareGraph,
  generatedGraph,
  graphScenarios,
  growingGraph,
  neighbourhoodGraph,
  networkGraph,
  nodeFormsGraph,
  reachGraph,
  statesGraph,
  trustGraph,
  type FlowGraph,
  type SampleGraph,
} from './exampleGraphs';

// A graph written the way a consumer writes it: the nodes, the connections and the kinds are the caller's, and so are the selection and the view. The data is neutral: an application, its releases and instances, the settings
// and the credential it uses, and the host an instance runs on.

const KEY: GraphLegend = {
  title: 'Key',
  entries: [
    { kind: 'node', state: 'present', label: 'Exists' },
    { kind: 'node', state: 'removed', label: 'Removed' },
    { kind: 'node', state: 'last-seen', label: 'Last seen before a gap' },
    { kind: 'node', state: 'unknown', label: 'Not observed' },
    { kind: 'edge', state: 'present', label: 'Connection' },
    { kind: 'edge', state: 'unavailable', label: 'Not shown yet' },
    { kind: 'more', label: 'Connections left out', count: 3 },
  ],
};

const COMPARED_KEY: GraphLegend = {
  title: 'Compared',
  defaultOpen: true,
  entries: [
    { kind: 'node', state: 'present', mark: 'added', label: 'Added' },
    { kind: 'node', state: 'removed', mark: 'removed', label: 'Removed' },
    { kind: 'node', state: 'present', mark: 'changed', label: 'Changed' },
    { kind: 'edge', state: 'present', mark: 'added', label: 'Connection added' },
    { kind: 'edge', state: 'removed', mark: 'removed', label: 'Connection removed' },
  ],
};

const GAP_KEY: GraphLegend = {
  title: 'Key',
  entries: [
    { kind: 'frame', label: 'Time not observed' },
    { kind: 'node', state: 'last-seen', label: 'Last known state' },
    { kind: 'node', state: 'removed', label: 'Removed' },
    { kind: 'node', state: 'unknown', label: 'Not observed' },
  ],
};

const SENSE_KEY: GraphLegend = {
  title: 'Key',
  entries: [
    { kind: 'node', state: 'present', label: 'Exists' },
    { kind: 'edge', state: 'present', label: 'Sense known' },
    { kind: 'edge', state: 'present', directed: false, label: 'Sense not known' },
  ],
};

/** What a caller draws for a time in a gap: what stands is last seen, in its nodes and its connections. */
const lastKnown = (graph: SampleGraph): SampleGraph => ({
  ...graph,
  nodes: graph.nodes.map((node): CanvasNode =>
    node.state === 'present'
      ? { ...node, state: 'last-seen', stateLabel: 'Last known state' }
      : node,
  ),
  edges: graph.edges.map((edge) =>
    edge.state === 'present' ? { ...edge, state: 'last-seen' } : edge,
  ),
});

const centreOf = (graph: SampleGraph): string =>
  graph.nodes.find((node) => node.step === 0)?.id ?? graph.nodes[0]?.id ?? '';

type ExploreProps = {
  readonly graph: SampleGraph;
  readonly label: string;
  readonly kinds?: Readonly<Record<string, GraphKind>> | undefined;
  readonly steps?: number | undefined;
  readonly time?: GraphTime | undefined;
  readonly legend?: GraphLegend | undefined;
  readonly overlay?: ReactNode;
  readonly selected?: string | undefined;
  readonly picked?: string | undefined;
  readonly view?: GraphView | undefined;
  readonly size?: 'stage' | 'tall' | 'narrow' | undefined;
  readonly engine?: GraphEngine | undefined;
  readonly layout?: 'rings' | 'flow' | undefined;
  readonly onLayoutChange?: ((layout: 'rings' | 'flow') => void) | undefined;
  readonly slots?: readonly GraphSlot[] | undefined;
  readonly onEngineFailure?: ((reason: string) => void) | undefined;
};

/** One canvas with the selection and the view held where a host holds them: here, in state. Selecting, activating and expanding report what they did beside the canvas, so an example shows the callbacks. */
function Explore({
  graph,
  label,
  kinds = SAMPLE_KINDS,
  steps,
  time,
  legend,
  overlay,
  selected,
  picked,
  view: initialView = 'graph',
  size = 'stage',
  engine,
  layout,
  onLayoutChange,
  slots,
  onEngineFailure,
}: ExploreProps) {
  const [selectedId, setSelectedId] = useState<string | undefined>(selected);
  const [selectedEdge, setSelectedEdge] = useState<string | undefined>(picked);
  const [view, setView] = useState<GraphView>(initialView);
  const [said, setSaid] = useState('');
  const [nodes, setNodes] = useState<readonly CanvasNode[]>(graph.nodes);
  return (
    <div
      className={
        size === 'tall'
          ? `${styles.stage} ${styles.tall}`
          : size === 'narrow'
            ? `${styles.stage} ${styles.narrow}`
            : styles.stage
      }
    >
      <GraphCanvas
        state="ready"
        label={label}
        nodes={nodes}
        edges={graph.edges}
        kinds={kinds}
        nouns={SAMPLE_NOUNS}
        centreId={centreOf(graph)}
        selectedId={selectedId}
        selectedEdgeId={selectedEdge}
        slots={slots}
        steps={steps}
        time={time}
        legend={legend}
        overlay={overlay}
        view={view}
        engine={engine}
        layout={layout}
        onLayoutChange={onLayoutChange}
        status={said}
        openElsewhere={{
          label: 'Open in the graph page',
          onOpen: () => {
            setSaid('Opening in the graph page');
          },
        }}
        onSelect={setSelectedId}
        onSelectEdge={setSelectedEdge}
        onActivate={(id) => {
          setSaid(`Opening ${id}`);
        }}
        onExpand={(id) => {
          setSaid(`Showing the connections left out of ${id}`);
          setNodes((before) =>
            before.map((node) => (node.id === id ? { ...node, hiddenConnections: 0 } : node)),
          );
        }}
        onViewChange={setView}
        onEngineFailure={onEngineFailure}
      />
    </div>
  );
}

/** The graph around one application, two steps out: select a node, move with the arrow keys, press `N` for its next connection, `L` for the list. */
export const Live = () => (
  <Explore
    graph={neighbourhoodGraph()}
    label="Graph, centred on checkout-api. 2 steps. Showing now."
    legend={KEY}
  />
);

type FlowSample = SampleGraph & Pick<GraphCanvasReady, 'groups' | 'lanes' | 'boundaries'>;

/** One team works in two places. Pass the four order stores individually so the stack can open and the list can name each one. */
function groupedCheckout(): FlowSample {
  const stores = ['orders-db-1', 'orders-db-2', 'orders-db-3', 'orders-db-4'];
  return {
    groups: [
      { id: 'shop', label: 'Shop', kind: 'scope', hue: 'blue', arrange: 'aligned' },
      { id: 'billing', label: 'Billing', kind: 'network', hue: 'green', arrange: 'aligned' },
    ],
    lanes: [
      { tier: 0, label: 'Entry' },
      { tier: 1, label: 'Services' },
      { tier: 2, label: 'Stores' },
    ],
    boundaries: [
      {
        id: 'access',
        label: 'Store access',
        kind: 'network',
        hue: 'amber',
        memberIds: [...stores, 'ledger-db'],
      },
      {
        id: 'checkout',
        label: 'Team Checkout',
        kind: 'ownership',
        hue: 'purple',
        memberIds: ['checkout', 'payments'],
      },
      { id: 'edge', label: 'Public HTTPS', kind: 'scope', hue: 'cyan', memberIds: ['cart'] },
      {
        id: 'region',
        label: 'East zone',
        kind: 'placement',
        hue: 'blue',
        memberIds: ['checkout', ...stores],
      },
      {
        id: 'review',
        label: 'Audit trail',
        kind: 'custom',
        hue: 'green',
        memberIds: ['payments', 'ledger-db'],
      },
    ],
    nodes: [
      {
        id: 'cart',
        kind: 'gateway',
        label: 'cart',
        sublabel: 'HTTPS',
        step: 0,
        tier: 0,
        state: 'present',
      },
      {
        id: 'checkout',
        kind: 'service',
        label: 'checkout',
        groupId: 'shop',
        step: 1,
        tier: 1,
        state: 'present',
        activity: 'healthy',
      },
      {
        id: 'payments',
        kind: 'service',
        label: 'payments',
        groupId: 'billing',
        step: 1,
        tier: 1,
        state: 'present',
        activity: 'healthy',
      },
      {
        id: 'ledger-db',
        kind: 'store',
        label: 'ledger-db',
        groupId: 'billing',
        step: 2,
        tier: 2,
        state: 'present',
        activity: 'progress',
        stateLabel: 'Reconciling charges',
      },
      ...stores.map((id): CanvasNode => ({
        id,
        kind: 'store',
        label: id,
        groupId: 'shop',
        step: 2,
        tier: 2,
        state: 'present',
        activity: 'healthy',
      })),
    ],
    edges: [
      {
        id: 'order',
        from: 'cart',
        to: 'checkout',
        role: 'flow',
        label: 'sends orders to',
        state: 'present',
      },
      {
        id: 'charge',
        from: 'cart',
        to: 'payments',
        role: 'flow',
        label: 'sends charges to',
        state: 'present',
      },
      {
        id: 'record',
        from: 'payments',
        to: 'ledger-db',
        role: 'flow',
        label: 'writes to',
        state: 'present',
      },
      ...stores.map((id): CanvasEdge => ({
        id: `read-${id}`,
        from: 'checkout',
        to: id,
        role: 'flow',
        label: 'reads from',
        state: 'present',
      })),
    ],
  };
}

const SCENARIO_GRAPHS = { ...graphScenarios, grouping: groupedCheckout };
type Scenario = {
  readonly value: keyof typeof SCENARIO_GRAPHS;
  readonly label: string;
  readonly hint?: string;
};

const SCENARIOS = [
  { value: 'dependencies', label: 'Dependency cycle' },
  { value: 'release', label: 'Release tree' },
  { value: 'networkPath', label: 'Network path' },
  {
    value: 'grouping',
    label: 'Grouping',
    hint: 'Team Checkout owns both services. Collapse Shop, then choose List to find all four order stores.',
  },
  { value: 'cluster60', label: 'Cluster · 60' },
  { value: 'cluster250', label: 'Cluster · 250' },
  { value: 'release4096', label: 'Release · 4,096' },
] as const satisfies readonly Scenario[];

/**
 * Trace a cycle, follow a network path or inspect a release. In Grouping, follow Team Checkout across two frames and change the boundaries without moving the cards. Open a stack or summary with Enter, or choose a count to see the original members and connections in the list. Large inputs load only when selected.
 * @layout fill
 * @height 620
 */
export const SmartGraph = () => {
  const [scenario, setScenario] = useState<Scenario>(SCENARIOS[0]);
  const [direction, setDirection] = useState<GraphFlowDirection>('right');
  const graph = useMemo(() => SCENARIO_GRAPHS[scenario.value](), [scenario]);
  const summary = `${graph.nodes.length.toLocaleString('en-US')} resources · ${graph.edges.length.toLocaleString('en-US')} connections`;
  return (
    <div className={styles.playground}>
      <div className={styles.scenarios}>
        <Select
          label="Graph scenario"
          width="normal"
          value={scenario.value}
          options={SCENARIOS}
          onValueChange={(value) => {
            const next = SCENARIOS.find((choice) => choice.value === value);
            if (next) {
              setScenario(next);
            }
          }}
        />
        <span className={styles.summary} role="status">
          {summary}
        </span>
      </div>
      <Flow
        key={scenario.value}
        graph={graph}
        label={`${scenario.label}: ${summary}`}
        direction={direction}
        onDirectionChange={setDirection}
        hint={
          scenario.hint ??
          ((graph.groups?.length ?? 0) > 0
            ? 'Collapse a frame by its name. Press Enter on a summary to reopen it.'
            : 'Select a resource or connection to inspect it. Choose a bundle count to see the individual connections.')
        }
      />
    </div>
  );
};

const PRESETS = [
  { label: 'Full', scale: 1, detail: 'Cards and docked pills' },
  { label: 'Compact', scale: 0.5, detail: 'Names and status marks' },
  { label: 'Overview', scale: 0.23, detail: 'Status blocks and group names' },
] as const;

/**
 * Follow one request from the HTTPS pill to checkout. Compare the two long canary names, inspect the log dot, or open the stack and the Receipt checks summary. The presets change only the camera. List always includes the docked settings and credential.
 * @layout fill
 * @height 620
 */
export const FormsAndZoom = () => {
  const [graph] = useState(nodeFormsGraph);
  return (
    <div className={styles.playground}>
      <Flow
        graph={graph}
        label="Checkout release, revision 42"
        direction="right"
        centreId="checkout"
        presets
        hint="Choose a canary to read its full name. Press Enter on a stack or summary to see its members."
      />
    </div>
  );
};

/** A few nodes only: one step, the connections labelled. The application owns the release, a connection with a head; all that is known of the settings is that they are connected, so that line has none (`directed: false`), and the key says so. The list reads it from either end. */
export const Basic = () => {
  const graph = basicGraph();
  const edges = graph.edges.map((edge) => (edge.id === 'e1' ? { ...edge, directed: false } : edge));
  return (
    <Explore
      graph={{ ...graph, edges }}
      label="Graph, 3 resources and 2 connections, centred on checkout-api."
      steps={1}
      legend={SENSE_KEY}
    />
  );
};

const THEME_KINDS: Readonly<Record<string, GraphKind>> = {
  ...SAMPLE_KINDS,
  task: { label: 'Task', hue: 'red', glyph: 'box' },
};

const THEME_GRAPH: SampleGraph = {
  nodes: [
    { id: 'purple', kind: 'application', label: 'Application', step: 0, state: 'present' },
    { id: 'blue', kind: 'release', label: 'Release', step: 1, state: 'present' },
    { id: 'green', kind: 'route', label: 'Route', step: 1, state: 'present' },
    { id: 'amber', kind: 'host', label: 'Host', step: 1, state: 'present' },
    { id: 'red', kind: 'task', label: 'Task', step: 1, state: 'present' },
    { id: 'cyan', kind: 'instance', label: 'Instance', step: 1, state: 'present' },
    { id: 'gray', kind: 'settings', label: 'Settings', step: 1, state: 'present' },
    { id: 'pending', kind: 'host', label: 'Other host', step: 2, state: 'unavailable' },
  ],
  edges: [
    { id: 'incident', from: 'purple', to: 'blue', label: 'owns', state: 'present' },
    { id: 'normal', from: 'purple', to: 'green', label: 'routes through', state: 'present' },
    { id: 'host', from: 'purple', to: 'amber', label: 'runs on', state: 'present' },
    { id: 'picked', from: 'purple', to: 'red', label: 'schedules', state: 'present' },
    { id: 'instance', from: 'purple', to: 'cyan', label: 'owns', state: 'present' },
    { id: 'dimmed', from: 'purple', to: 'gray', label: 'uses', state: 'present', dimmed: true },
    { id: 'weak', from: 'amber', to: 'pending', state: 'unavailable' },
  ],
};

/** Seven kind hues, the step rings, a selected node and connection, and a connection whose other end is not shown yet. */
export const ThemeRoles = () => {
  const [drawn, setDrawn] = useState(false);
  if (!drawn) {
    return (
      <Button
        onClick={() => {
          setDrawn(true);
        }}
      >
        Draw theme roles
      </Button>
    );
  }

  return (
    <Explore
      graph={THEME_GRAPH}
      kinds={THEME_KINDS}
      label="Graph showing seven kind hues and selected connections."
      selected="blue"
      picked="picked"
      steps={2}
      size="tall"
    />
  );
};

/** Draw three steps around an application: ten resources and seventeen connections. Pan to read names near the edges or choose Fit to see the whole graph. */
export const ThreeSteps = () => {
  const [graph, setGraph] = useState<SampleGraph>();
  if (graph === undefined) {
    return (
      <Button
        onClick={() => {
          setGraph(reachGraph());
        }}
      >
        Draw three steps
      </Button>
    );
  }

  return (
    <Explore
      graph={graph}
      label="Graph, centred on checkout-api. 3 steps. Showing now."
      steps={3}
    />
  );
};

/** Every state of a node and of a connection in one picture, with the key open on request: exists, removed, last seen before a gap, not observed, not shown yet, and connections left out. */
export const AllStates = () => (
  <Explore
    graph={statesGraph()}
    label="Graph with every state of a node and a connection."
    legend={KEY}
    selected="rel"
    size="tall"
  />
);

/** A canvas that shows the past: its own ground and a thin border in the info colour, and a banner the host draws over it says which moment. */
export const PastTime = () => (
  <Explore
    graph={neighbourhoodGraph()}
    label="Graph, centred on checkout-api, as it was on 24 Oct, 14:10."
    time="past"
    overlay={
      <Notice tone="info" live="status">
        Showing 24 Oct, 14:10. The graph is as it was then.
      </Notice>
    }
  />
);

/**
 * A moment that falls in a gap of what was recorded: one signal on the canvas, a hatched band round the frame in the warning colour, and the inside left plain so the labels read. Every resource that stands is drawn as last seen (hatched, its connections
 * dotted) and carries no clock, which would be on every one of them; the node that was removed and the one not observed keep their badges, since they differ from the rest. The banner says what the picture is.
 */
export const LastKnownState = () => (
  <Explore
    graph={lastKnown(statesGraph())}
    label="Graph in a gap: the last known state."
    time="gap"
    legend={GAP_KEY}
    overlay={
      <Notice tone="warning" live="status">
        Nothing was recorded at this moment. Showing the last known state.
      </Notice>
    }
  />
);

/** A comparison is a mode of the canvas: added, removed and changed nodes and connections carry a ring, a sign and a line style besides the colour. */
export const Compare = () => (
  <Explore
    graph={compareGraph()}
    label="Graph comparing two moments: 1 added, 1 removed, 2 changed."
    legend={COMPARED_KEY}
    overlay={
      <Notice tone="info" live="status">
        Comparing 24 Oct, 14:10 with now.
      </Notice>
    }
    size="tall"
  />
);

/** An instance surrounded by its owners and the things it uses. Pick connections by pointer, by `C` or in the list. A pill says that nothing depends on the instance. */
export const Topology = () => (
  <OnRequest what="the instance topology">
    <Explore
      graph={chainGraph()}
      label="Graph, centred on an instance."
      slots={[{ id: 'none', nodeId: 'inst', side: 'below', label: 'No dependants' }]}
      size="tall"
    />
  </OnRequest>
);

/** Read the selected original, not the shortened label or the representative of a bundle. */
function Inspection({
  graph,
  kinds,
  nodeId,
  edgeId,
  hint,
}: {
  readonly graph: SampleGraph;
  readonly kinds: Readonly<Record<string, GraphKind>>;
  readonly nodeId: string | undefined;
  readonly edgeId: string | undefined;
  readonly hint: string;
}) {
  const node = nodeId === undefined ? undefined : graph.nodes.find((item) => item.id === nodeId);
  if (node !== undefined) {
    const kind = kinds[node.kind]?.label ?? node.kind;
    const detail = [kind, node.reason, node.sublabel, node.stateLabel ?? node.activity]
      .filter(Boolean)
      .join(' · ');
    return (
      <>
        <strong>{node.label}</strong>
        <span>{detail}</span>
      </>
    );
  }

  const edge = edgeId === undefined ? undefined : graph.edges.find((item) => item.id === edgeId);
  if (edge !== undefined) {
    const from = graph.nodes.find((item) => item.id === edge.from)?.label ?? edge.from;
    const to = graph.nodes.find((item) => item.id === edge.to)?.label ?? edge.to;
    return (
      <>
        <strong>{`${from} ${edge.label ?? 'connects to'} ${to}`}</strong>
        <span>{`${edge.role ?? 'reference'} · ${edge.strength ?? 'strong'}`}</span>
      </>
    );
  }

  return <span>{hint}</span>;
}

/** A flow on a stage. Start fitted and leave the camera to the canvas until someone asks for a particular scale. */
function Flow({
  graph,
  label,
  kinds = FLOW_KINDS,
  status,
  centreId,
  direction,
  onDirectionChange,
  groups: initialGroups = graph.groups,
  hint,
  inspect,
  presets = false,
  animate = false,
  onExpand,
  renderNodeHover,
  renderEdgeHover,
}: {
  readonly graph: FlowSample;
  readonly label: string;
  readonly kinds?: Readonly<Record<string, GraphKind>>;
  readonly status?: string;
  readonly centreId?: string;
  readonly direction: GraphFlowDirection;
  readonly onDirectionChange?: (direction: GraphFlowDirection) => void;
  readonly groups?: readonly GraphGroup[];
  readonly hint?: string;
  /** What the inspector says of the selection, when the caller reads more of it than the original's name. */
  readonly inspect?: (nodeId: string | undefined, edgeId: string | undefined) => ReactNode;
  readonly presets?: boolean;
  /** Plays the changes of the graph as the canvas does when a host asks for motion. */
  readonly animate?: boolean;
  readonly onExpand?: (id: string) => void;
  readonly renderNodeHover?: ((id: string) => HoverCardContent | undefined) | undefined;
  readonly renderEdgeHover?: ((id: string) => HoverCardContent | undefined) | undefined;
}) {
  const [selectedId, setSelectedId] = useState<string | undefined>(undefined);
  const [selectedEdge, setSelectedEdge] = useState<string | undefined>(undefined);
  const [view, setView] = useState<GraphView>('graph');
  const [groups, setGroups] = useState(initialGroups);
  const stage = useRef<HTMLDivElement>(null);
  const [viewport, setViewport] = useState<GraphViewport>();
  const [requested, setRequested] = useState<number>();
  const controlled = viewport !== undefined;
  // The camera works in the drawing area between the tools and the reduction counts, which is not the stage, and only the graph view has one.
  const drawingArea = '[aria-roledescription="graph"]';
  const inspector =
    inspect !== undefined ? (
      inspect(selectedId, selectedEdge)
    ) : hint === undefined ? undefined : (
      <Inspection
        graph={graph}
        kinds={kinds}
        nodeId={selectedId}
        edgeId={selectedEdge}
        hint={hint}
      />
    );

  // Keep the same point in view when the drawing area changes size after a preset or pan, or when the counts wrap.
  useEffect(() => {
    const pane = view === 'graph' ? stage.current?.querySelector<HTMLElement>(drawingArea) : null;
    if (
      !controlled ||
      pane === null ||
      pane === undefined ||
      typeof ResizeObserver === 'undefined'
    ) {
      return undefined;
    }

    let width = pane.clientWidth;
    let height = pane.clientHeight;
    const observer = new ResizeObserver(() => {
      const dx = (pane.clientWidth - width) / 2;
      const dy = (pane.clientHeight - height) / 2;
      width = pane.clientWidth;
      height = pane.clientHeight;
      if (dx !== 0 || dy !== 0) {
        setViewport((pose) =>
          pose === undefined ? undefined : { ...pose, x: pose.x + dx, y: pose.y + dy },
        );
      }
    });
    observer.observe(pane);
    return () => {
      observer.disconnect();
    };
  }, [controlled, view]);

  // A preset asked for in the list waits for the graph to mount, so that there is a drawing area to measure.
  useEffect(() => {
    const pane =
      requested === undefined || view !== 'graph'
        ? null
        : stage.current?.querySelector<HTMLElement>(drawingArea);
    if (requested !== undefined && pane !== null && pane !== undefined) {
      // Frame the checkout branch in world units, leaving room for the tools and reduction counts.
      setViewport({
        x: pane.clientWidth / 2 - 300 * requested,
        y: pane.clientHeight / 2 - 236 * requested,
        k: requested,
      });
      setRequested(undefined);
    }
  }, [requested, view]);

  return (
    <>
      {presets ? (
        <div className={styles.scenarios}>
          <div className={styles.presets} role="group" aria-label="Zoom presets">
            {PRESETS.map(({ label: name, scale, detail }) => (
              <Button
                key={name}
                size="compact"
                pressed={view === 'graph' && viewport?.k === scale}
                description={`${Math.round(scale * 100)}% · ${detail}`}
                onClick={() => {
                  setRequested(scale);
                  setView('graph');
                }}
              >
                {name}
              </Button>
            ))}
          </div>
          <span className={styles.summary}>
            {view === 'list'
              ? 'Choose a preset to return to the graph.'
              : viewport === undefined
                ? 'Choose a zoom level to centre on checkout.'
                : `${Math.round(viewport.k * 100)}%`}
          </span>
        </div>
      ) : null}
      <div ref={stage} className={`${styles.stage} ${styles.tall}`}>
        <GraphCanvas
          state="ready"
          label={label}
          nodes={graph.nodes}
          edges={graph.edges}
          kinds={kinds}
          nouns={SAMPLE_NOUNS}
          status={status}
          layout="flow"
          animate={animate}
          centreId={centreId}
          direction={direction}
          onDirectionChange={onDirectionChange}
          groups={groups}
          lanes={graph.lanes}
          boundaries={graph.boundaries}
          onCollapse={
            groups === undefined
              ? undefined
              : (id, collapsed) => {
                  setGroups(
                    groups.map((group) => (group.id === id ? { ...group, collapsed } : group)),
                  );
                }
          }
          selectedId={selectedId}
          selectedEdgeId={selectedEdge}
          view={view}
          viewport={viewport}
          onViewportChange={controlled ? setViewport : undefined}
          onSelect={setSelectedId}
          onSelectEdge={setSelectedEdge}
          onViewChange={setView}
          onExpand={onExpand}
          renderNodeHover={renderNodeHover}
          renderEdgeHover={renderEdgeHover}
        />
      </div>
      {inspector === undefined ? null : (
        <div className={styles.inspection} role="group" aria-label="Graph inspector">
          {inspector}
        </div>
      )}
    </>
  );
}

/** A flow drawn when it is asked for, as the large graphs are: the page of parts draws every example at once, and a flow of twenty or thirty nodes would be paid by all of it. */
function OnRequest({ what, children }: { readonly what: string; readonly children: ReactNode }) {
  const [drawn, setDrawn] = useState(false);
  return drawn ? (
    <>{children}</>
  ) : (
    <Button
      onClick={() => {
        setDrawn(true);
      }}
    >
      {`Draw ${what}`}
    </Button>
  );
}

const LIVE_KINDS: Readonly<Record<string, GraphKind>> = {
  ...FLOW_KINDS,
  account: { label: 'Account', hue: 'amber', glyph: 'building-2' },
};

// The two neighbouring hosts bound the live account on both sides. The caller supplies membership,
// not slots: the canvas decides which arrivals fit and which ones have to wait.
const ACCOUNTS = [
  { id: 'preview', label: 'Preview account', host: 'host-a', hue: 'purple', initial: ['h5nv'] },
  {
    id: 'live',
    label: 'Live account',
    host: 'host-b',
    hue: 'blue',
    initial: ['c4pw', 'm8tz', 'x2kq'],
  },
  { id: 'standby', label: 'Standby account', host: 'host-c', hue: 'cyan', initial: ['q9rd'] },
] as const;

const HOSTS: readonly GraphGroup[] = ACCOUNTS.map(({ host, hue }) => ({
  id: host,
  label: host,
  kind: 'placement',
  arrange: 'aligned',
  hue,
}));
type Instance = { readonly id: string; readonly account: (typeof ACCOUNTS)[number]['id'] };
type Watch = {
  readonly instances: readonly Instance[];
  readonly serial: number;
  readonly starting: readonly string[];
  readonly failed: string | undefined;
  readonly message: string;
};

function initialWatch(): Watch {
  return {
    instances: ACCOUNTS.flatMap(({ id, initial }) =>
      initial.map((suffix) => ({ id: `api-7d9f-${suffix}`, account: id })),
    ),
    serial: 0,
    starting: [],
    failed: undefined,
    message: 'Replace an instance, then scale up the live account.',
  };
}

function liveEdges(instances: readonly Instance[]): SampleGraph['edges'] {
  const owns = (from: string, to: string, label: string): SampleGraph['edges'][number] => ({
    id: `${from}>${to}`,
    from,
    to,
    label,
    role: 'hierarchy',
    state: 'present',
  });
  return [
    owns('api', 'api-7d9f', 'publishes'),
    ...ACCOUNTS.map(({ id }) => owns('api-7d9f', id, 'provisions')),
    ...instances.map(({ id, account }) => owns(account, id, 'runs')),
  ];
}

function LiveSimulation() {
  const [watch, setWatch] = useState(initialWatch);
  const [fold, setFold] = useState(false);
  const [animate, setAnimate] = useState(true);
  const [session, setSession] = useState(0);
  const { instances, starting, failed, serial, message } = watch;
  const edges = useMemo(() => liveEdges(instances), [instances]);
  const live = instances.filter((item) => item.account === 'live');
  const standby = instances.filter((item) => item.account === 'standby');
  const target = live.at(1) ?? live.at(0)!;
  const move = standby.length > live.length ? standby.at(-1)! : live.at(-1)!;
  const destination = move.account === 'live' ? ACCOUNTS[2] : ACCOUNTS[1];
  const keepOne =
    live.length === 1 ? 'Scale up before removing the last live instance.' : undefined;
  const full =
    instances.length >= 11 ? 'Remove an instance before adding another batch.' : undefined;
  const reason = keepOne ?? full;

  // One readiness update for the whole burst. Reset, a newer burst and unmount cancel the old tick.
  useEffect(() => {
    if (starting.length === 0) {
      return undefined;
    }

    const timer = window.setTimeout(() => {
      setWatch((before) => ({ ...before, starting: [] }));
    }, 1400);
    return () => {
      window.clearTimeout(timer);
    };
  }, [starting]);

  function change(action: 'scale' | 'remove' | 'replace' | 'reschedule' | 'migrate') {
    const outgoing =
      action === 'scale'
        ? undefined
        : action === 'reschedule' || action === 'migrate'
          ? move
          : target;
    const count = action === 'scale' ? 3 : action === 'remove' || action === 'migrate' ? 0 : 1;
    const incoming = Array.from({ length: count }, (_, index): Instance => ({
      id: `api-7d9f-b${String(serial + index + 1).padStart(3, '0')}`,
      account: action === 'reschedule' ? destination.id : 'live',
    }));
    // A replacement stays in the same family. A transfer joins the end of the other account's queue. A migration is the same instance, which has a new place and no new name.
    const moved: readonly Instance[] =
      action === 'migrate' ? [{ id: move.id, account: destination.id }] : [];
    const next =
      action === 'replace'
        ? instances.flatMap((item) => (item === outgoing ? incoming : item))
        : [
            ...(outgoing === undefined ? instances : instances.filter((item) => item !== outgoing)),
            ...incoming,
            ...moved,
          ];
    let note = 'Added three instances to the live account.';
    if (action === 'remove') {
      note = `Removed ${target.id} from the live account.`;
    } else if (action === 'replace') {
      note = `Replaced ${target.id} with ${incoming.at(0)!.id}.`;
    } else if (action === 'reschedule') {
      note = `Rescheduled ${move.id} on ${destination.host} as ${incoming.at(0)!.id}.`;
    } else if (action === 'migrate') {
      note = `Migrated ${move.id} to ${destination.host}.`;
    }

    setWatch({
      instances: next,
      serial: serial + count,
      starting: [
        ...starting.filter((id) => id !== outgoing?.id),
        ...incoming.map((item) => item.id),
      ],
      failed: failed === outgoing?.id ? undefined : failed,
      message: note,
    });
  }

  const cards: CanvasNode[] = [];
  for (const { id, label, host } of ACCOUNTS) {
    const members = instances.filter((item) => item.account === id);
    let ready = 0;
    let error = false;
    for (const item of members) {
      const activity =
        item.id === failed ? 'error' : starting.includes(item.id) ? 'progress' : 'healthy';
      const stateLabel =
        activity === 'error' ? 'Not ready' : activity === 'progress' ? 'Starting' : 'Ready';
      if (activity === 'healthy') {
        ready += 1;
      } else if (activity === 'error') {
        error = true;
      }

      const role =
        activity === 'error' ? 'error' : activity === 'progress' ? 'progress' : 'healthy';
      cards.push({
        id: item.id,
        label: item.id,
        kind: 'instance',
        groupId: host,
        step: 3,
        state: 'present',
        activity,
        stateLabel,
        status: { role, label: stateLabel },
        form: fold ? undefined : 'card',
      });
    }

    const accountActivity = error ? 'attention' : ready < members.length ? 'progress' : 'healthy';
    const accountWord = `${String(ready)} of ${String(members.length)} ready`;
    cards.push({
      id,
      label,
      kind: 'account',
      groupId: host,
      step: 2,
      state: 'present',
      activity: accountActivity,
      stateLabel: accountWord,
      status: { role: accountActivity, label: accountWord },
    });
  }

  const total = instances.length;
  const ready = total - starting.length - (failed === undefined ? 0 : 1);
  const report = `${String(ready)} of ${String(total)} ready`;
  const activity =
    failed !== undefined ? 'attention' : starting.length > 0 ? 'progress' : 'healthy';
  const nodes: CanvasNode[] = [
    {
      id: 'api',
      label: 'api',
      kind: 'application',
      step: 0,
      state: 'present',
      activity,
      sublabel: report,
    },
    {
      id: 'api-7d9f',
      label: 'api-7d9f',
      kind: 'release',
      step: 1,
      state: 'present',
      activity,
      stateLabel: report,
    },
    ...cards,
  ];
  return (
    <div className={styles.playground}>
      <div className={`${styles.column} ${styles.watchHeader}`}>
        <div className={styles.scenarios} role="group" aria-label="Simulate live changes">
          <div className={styles.presets}>
            <span className={styles.readinessCommand}>
              <Button
                size="compact"
                icon="heart-pulse"
                onClick={() => {
                  setWatch({
                    ...watch,
                    failed: failed === undefined ? target.id : undefined,
                    starting:
                      starting.includes(target.id) && failed === undefined
                        ? starting.filter((id) => id !== target.id)
                        : starting,
                    message:
                      failed === undefined
                        ? `${target.id} failed its readiness check.`
                        : `${failed} is ready again.`,
                  });
                }}
              >
                {failed === undefined ? 'Instance turns unready' : 'Instance recovers'}
              </Button>
            </span>
            <Button
              size="compact"
              icon="replace"
              onClick={() => {
                change('replace');
              }}
            >
              Replace instance
            </Button>
            <Button
              size="compact"
              icon="plus"
              disabledReason={full}
              description="Add three instances to the live account in one update."
              onClick={() => {
                change('scale');
              }}
            >
              Scale up
            </Button>
            <Button
              size="compact"
              icon="minus"
              disabledReason={keepOne}
              onClick={() => {
                change('remove');
              }}
            >
              Remove instance
            </Button>
            <Button
              size="compact"
              disabledReason={standby.length === 1 ? keepOne : undefined}
              description={`Replace ${move.id} on ${destination.host}.`}
              onClick={() => {
                change('reschedule');
              }}
            >
              Reschedule
            </Button>
            <Button
              size="compact"
              disabledReason={standby.length === 1 ? keepOne : undefined}
              description={`Move ${move.id} to ${destination.host}, keeping its name.`}
              onClick={() => {
                change('migrate');
              }}
            >
              Migrate
            </Button>
            <Button
              size="compact"
              pressed={fold}
              onClick={() => {
                setFold(!fold);
                setWatch({
                  ...watch,
                  message: fold
                    ? 'Each instance has its own card.'
                    : 'The canvas can stack matching siblings in families of four or more.',
                });
              }}
            >
              Allow stacks
            </Button>
            <Button
              size="compact"
              pressed={animate}
              description="Play each change as one short sequence. Either reduced-motion setting, the window's or the system's, plays none."
              onClick={() => {
                setAnimate(!animate);
              }}
            >
              Animate
            </Button>
          </div>
          <Button
            size="compact"
            icon="rotate-ccw"
            variant="ghost"
            onClick={() => {
              setWatch(initialWatch());
              setFold(false);
              setSession((value) => value + 1);
            }}
          >
            Reset
          </Button>
        </div>
        <div className={styles.watch}>
          <strong data-ov-activity={activity}>{report}</strong>
          <span>
            {message}
            {reason === undefined ? '' : ` ${reason}`}
          </span>
        </div>
      </div>
      <Flow
        key={session}
        graph={{ nodes, edges }}
        kinds={LIVE_KINDS}
        groups={HOSTS}
        centreId="api"
        direction="right"
        label={`Live API release across three accounts, ${report}`}
        status={`${message} ${report}.`}
        animate={animate}
        hint="Select an account, instance or connection to inspect it. List includes waiting instances. Tidy makes room."
      />
    </div>
  );
}

// ---- the status gallery: one release as an operator reads it, with what was recorded and what is live drawn apart --------------------------------------
// The recorded facts (the name, the state and its words, the work and its verdict) are the history's and never change with what is observed now. The live
// facts (`status` on a resource, `status` on a connection) are what a plugin reads from the running system. They are separate fields on purpose: a recorded
// "Failed to start" and a live "Restarting" are both true at once, and neither overwrites the other. A fact that was not read is not given: it is drawn
// with no mark and no word, and never as healthy, stopped or unknown. The ids are fixed, so an update of the status moves nothing.

const ROLES = [
  ['healthy', 'Healthy'],
  ['running', 'Running'],
  ['progress', 'In progress'],
  ['attention', 'Needs attention'],
  ['error', 'Error'],
  ['stopped', 'Stopped'],
  ['info', 'Information'],
] as const satisfies ReadonlyArray<readonly [StatusRole, string]>;

const ROLE_WORDS: Readonly<Record<StatusRole, string>> = Object.fromEntries(ROLES) as Record<
  StatusRole,
  string
>;

type Observed = NonNullable<CanvasNode['status']>;

const said = (role: StatusRole, label: string): Observed => ({ role, label });

/** The times a plugin read the running system, in the order of the updates. */
const OBSERVED_AT = ['14:02', '14:04', '14:09'] as const;

/** The twelve production instances: one is drained for good and the last one is still starting until the second reading. */
const instances = (step: number): Readonly<Record<string, Observed>> =>
  Object.fromEntries(
    Array.from({ length: 12 }, (_, index) => {
      const number = index + 1;
      const id = `checkout-live-${String(number).padStart(2, '0')}`;
      return [
        id,
        number === 4
          ? said('stopped', 'Drained')
          : number === 12 && step === 0
            ? said('progress', 'Starting')
            : said('healthy', 'Ready'),
      ];
    }),
  );

/**
 * What was read at each time, by the id of the resource. A resource that is not in a table was not read: the token is never read, the archive is read only the last time, and the order queue's
 * word has no role (the plugin has no role for it), so it is drawn as the plugin's own word and nothing else.
 */
const OBSERVED_NODES: ReadonlyArray<Readonly<Record<string, Observed>>> = [
  {
    ...instances(0),
    entry: said('running', 'Listening'),
    checkout: said('attention', 'Degraded'),
    flags: said('info', 'Pinned to revision 7'),
    'canary-a': said('healthy', 'Ready'),
    'canary-b': said('error', 'Cannot start'),
    logs: said('progress', 'Indexing'),
    cache: said('stopped', 'Scaled to zero'),
    queue: { label: 'Reconciling' },
    verify: said('running', 'Verifying'),
    report: said('healthy', 'Written'),
  },
  {
    ...instances(1),
    entry: said('running', 'Listening'),
    checkout: said('attention', 'Degraded'),
    flags: said('info', 'Pinned to revision 7'),
    'canary-a': said('healthy', 'Ready'),
    'canary-b': said('progress', 'Restarting'),
    logs: said('healthy', 'Caught up'),
    cache: said('progress', 'Warming'),
    queue: { label: 'Reconciling' },
    verify: said('attention', 'Retrying'),
    report: said('healthy', 'Written'),
  },
  {
    ...instances(2),
    entry: said('healthy', 'Serving'),
    checkout: said('healthy', 'Serving'),
    flags: said('info', 'Pinned to revision 7'),
    'canary-a': said('healthy', 'Ready'),
    'canary-b': said('healthy', 'Ready'),
    logs: said('healthy', 'Caught up'),
    cache: said('healthy', 'Warm'),
    queue: { label: 'Reconciling' },
    verify: said('healthy', 'Passed'),
    report: said('healthy', 'Written'),
    archive: said('healthy', 'Archived'),
  },
];

/** The connections that were read, by id. Only an error or a needs-attention role is drawn on a line; the others are part of the observation and of the list. */
const OBSERVED_EDGES: ReadonlyArray<Readonly<Record<string, StatusRole>>> = [
  { 'trial-b': 'error', serve: 'healthy' },
  { 'trial-b': 'attention', serve: 'healthy' },
  { serve: 'healthy' },
];

/** The checkout release with what an operator also watches: its cache and its queue. Recorded work that turns is left out, so that nothing in the gallery moves. */
function operatorGraph(): FlowGraph {
  const forms = nodeFormsGraph();
  const stored = {
    kind: 'store',
    sublabel: 'Recorded Dec 3',
    step: 1,
    state: 'present',
    live: true,
    groupId: 'release',
  } as const;
  return {
    groups: forms.groups,
    nodes: [
      ...forms.nodes.map((node): CanvasNode =>
        node.activity === 'progress' ? { ...node, activity: undefined } : node,
      ),
      { ...stored, id: 'cache', label: 'order-cache' },
      { ...stored, id: 'queue', label: 'order-queue' },
    ],
    edges: [
      ...forms.edges,
      {
        id: 'cache-read',
        from: 'checkout',
        to: 'cache',
        label: 'reads',
        role: 'flow',
        state: 'present',
      },
      {
        id: 'queue-write',
        from: 'checkout',
        to: 'queue',
        label: 'enqueues',
        role: 'flow',
        state: 'present',
      },
    ],
  };
}

/** The same graph with what was read at one time: only `status` is added, so the structure, the ids and the recorded facts are the graph's own. */
function withLiveStatus(graph: FlowGraph, step: number): FlowGraph {
  const nodes = OBSERVED_NODES[step] ?? {};
  const edges = OBSERVED_EDGES[step] ?? {};
  return {
    ...graph,
    nodes: graph.nodes.map((node): CanvasNode => {
      const status = nodes[node.id];
      return status === undefined ? node : { ...node, status };
    }),
    edges: graph.edges.map((edge) => {
      const role = edges[edge.id];
      return role === undefined ? edge : { ...edge, status: { role } };
    }),
  };
}

/** The live word of a resource, as it was read. */
function LiveWord({ status, on }: { readonly status: Observed | undefined; readonly on: boolean }) {
  if (!on) {
    return <span>off</span>;
  }

  if (status === undefined) {
    return <span>not read</span>;
  }

  return status.role === undefined ? (
    <span>{`${status.label}, with no status role`}</span>
  ) : (
    <Status role={status.role} motion="still">
      {status.label}
    </Status>
  );
}

/** The inspector of the gallery: what was recorded and what is live, side by side and never merged. */
function StatusInspection({
  graph,
  nodeId,
  edgeId,
  on,
}: {
  readonly graph: SampleGraph;
  readonly nodeId: string | undefined;
  readonly edgeId: string | undefined;
  readonly on: boolean;
}) {
  const node = nodeId === undefined ? undefined : graph.nodes.find((item) => item.id === nodeId);
  if (node !== undefined) {
    const recorded = [
      FLOW_KINDS[node.kind]?.label ?? node.kind,
      node.reason,
      node.sublabel,
      node.stateLabel,
    ]
      .filter(Boolean)
      .join(' · ');
    return (
      <>
        <strong>{node.label}</strong>
        <span>{`Recorded · ${recorded}`}</span>
        <span>
          Live · <LiveWord status={node.status} on={on} />
        </span>
      </>
    );
  }

  const edge = edgeId === undefined ? undefined : graph.edges.find((item) => item.id === edgeId);
  if (edge !== undefined) {
    const from = graph.nodes.find((item) => item.id === edge.from)?.label ?? edge.from;
    const to = graph.nodes.find((item) => item.id === edge.to)?.label ?? edge.to;
    return (
      <>
        <strong>{`${from} ${edge.label ?? 'connects to'} ${to}`}</strong>
        <span>{`Recorded · ${edge.role ?? 'reference'} · ${edge.strength ?? 'strong'}`}</span>
        <span>{`Live · ${!on ? 'off' : edge.status === undefined ? 'not read' : ROLE_WORDS[edge.status.role]}`}</span>
      </>
    );
  }

  return (
    <span>
      Select a resource to read its recorded facts and its live status apart. Open the stack or the
      Receipt checks summary with Enter, or press L for the list.
    </span>
  );
}

function StatusGallery() {
  const [base] = useState(operatorGraph);
  const [on, setOn] = useState(false);
  const [step, setStep] = useState(0);
  const graph = useMemo(() => (on ? withLiveStatus(base, step) : base), [base, on, step]);
  const readAt = OBSERVED_AT[step] ?? '';
  return (
    <div className={styles.gallery}>
      <div className={styles.scenarios}>
        <div className={styles.switch}>
          <Field label="Live status" layout="line">
            <Toggle checked={on} onCheckedChange={setOn} />
          </Field>
        </div>
        <Button
          disabledReason={on ? undefined : 'Turn on live status to update it.'}
          onClick={() => {
            setStep((before) => (before + 1) % OBSERVED_AT.length);
          }}
        >
          Update status
        </Button>
        <span className={styles.summary} role="status">
          {on
            ? `Read at ${readAt}. The recorded facts did not change.`
            : 'Live status is off. The graph draws only what was recorded.'}
        </span>
      </div>
      <div className={styles.roster} role="group" aria-label="Status roles">
        {ROLES.map(([role, word]) => (
          <Status key={role} role={role} motion="still">
            {on
              ? `${word} ${String(graph.nodes.filter((node) => node.status?.role === role).length)}`
              : word}
          </Status>
        ))}
      </div>
      <Flow
        graph={graph}
        groups={graph.groups}
        label={
          on
            ? `Checkout release, revision 42, with live status read at ${readAt}`
            : 'Checkout release, revision 42, as recorded'
        }
        direction="right"
        centreId="checkout"
        presets
        inspect={(nodeId, edgeId) => (
          <StatusInspection graph={graph} nodeId={nodeId} edgeId={edgeId} on={on} />
        )}
      />
    </div>
  );
}

/**
 * Replace an instance in place, then scale up in a single batch. Inspect the waiting instances in List. Fit changes only the camera; Tidy makes room in sibling order; Re-arrange draws the current graph from scratch. Reset replays the same starting data.
 *
 * With Animate on, each batch plays as one sequence of at most 600 ms, and one button plays each event of it. Scale up: a new card enters in its slot and its line draws in from the release. Remove instance: a card leaves and its slot stays a hole.
 * Replace instance: the old card leaves and the new one enters in the same slot. Reschedule: the same, on another host. Migrate: the same instance moves to another host, and a copy of its card travels from the frame of the old host to the new one.
 * A new instance starts (a turning glyph) and becomes ready (its glyph and ink cross-fade) 1.4 seconds later. Instance turns unready: its glyph and ink cross-fade and its border pulses once, and the count of its account changes.
 * Allow stacks, then Scale up: the cards slide into a stack and its count ticks. With the stack, Instance turns unready: the failing instance grows out of it. Close a host's frame and open it again: its cards fade as the frame folds into a card, and the reverse.
 * Tidy and Re-arrange move the cards that stay; a change that arrives while the example runs (a watch update) never does. Nothing plays when Animate is off, when the window's motion setting says reduced, or when the system asks for less motion and the window does not say normal.
 * @layout fill
 * @height 620
 */
export const LiveChanges = () => {
  const [active, setActive] = useState(false);
  return active ? (
    <LiveSimulation />
  ) : (
    <div className={styles.activate}>
      <strong>Live changes</strong>
      <span>Five instances across three accounts. Watch one change without losing your place.</span>
      <Button
        variant="primary"
        onClick={() => {
          setActive(true);
        }}
      >
        Activate
      </Button>
    </div>
  );
};

/**
 * Read one release as an operator does, with its recorded facts and its live status apart. Live status is off: turn it on to draw the status of each resource (all seven roles, and a word with no role), and use Update status to read the system again. An update changes only the status: no
 * resource moves, and the recorded words in the inspector stay what the history kept, so a recorded "Failed to start" and a live "Restarting" are both told. The stack of twelve instances and the folded Receipt checks summary each take the worst role of their members and say how many
 * have a problem (an error, or a need for attention): a member that runs, waits or is stopped is not counted. The token and the archive were not read and are drawn with no mark, never as healthy. The presets change only the camera, and nothing in the gallery moves.
 * @layout fill
 * @height 760
 */
export const LiveStatus = () => (
  <OnRequest what="the live status gallery">
    <StatusGallery />
  </OnRequest>
);

// ---- the facts of a card: chips, the findings badge and the hover card ----------------------------------------------------------------------------
// A card says what the caller read of a resource beside its name: the chips its line has room for, in priority order and at most three, each whole, and "+N" for the rest (every chip, whole, is in the card's name, in its tips, in the list and in the hover
// card), and the open findings as one badge of the severity scale on the corner: how many there are, and the step of the highest. A fact that is not given is not drawn. Nothing here moves a card: every card
// keeps its third line, and a chip or a count repaints in place. The hover card and the inspector say the same, because one function writes the rows of both.

type Reading = 0 | 1;

/** The six instances and their open findings: one step of the severity scale each, quietest to loudest. The count is of all the findings, and says nothing of the step. */
const INSTANCES = [
  ['c4pw', 'trace', 12],
  ['m8tz', 'debug', 1],
  ['h5jl', 'info', 3],
  ['s3qr', 'warning', 2],
  ['q9rd', 'error', 7],
  ['x2kq', 'fatal', 1],
] as const satisfies ReadonlyArray<readonly [string, Severity, number]>;

const fact = (
  id: string,
  kind: string,
  label: string,
  sublabel: string | undefined,
  rest: Partial<CanvasNode> = {},
): CanvasNode => ({ id, kind, label, sublabel, step: 1, state: 'present', live: true, ...rest });
const flowEdge = (
  id: string,
  from: string,
  to: string,
  label: string,
  role: NonNullable<CanvasEdge['role']>,
  rest: Partial<CanvasEdge> = {},
): CanvasEdge => ({ id, from, to, label, role, state: 'present', ...rest });

/**
 * One release with what a plugin read of it. The checkout application has all that a card can say: two of five chips, its open findings, two settings docked on it, connections that are not shown, the pip of a failure below it. The six instances hold
 * one step of the severity scale each. A second reading changes only the facts: no card moves.
 */
function factGraph(reading: Reading, expanded: boolean): FlowSample {
  const instances = INSTANCES.map(([suffix, severity, count], index): CanvasNode =>
    fact(`checkout-7d9f-${suffix}`, 'instance', `checkout-7d9f-${suffix}`, undefined, {
      form: 'card',
      activity: 'healthy',
      findings: { count, severity },
      chips: [
        {
          id: 'age',
          text: `${String(4 + index)} d`,
          icon: 'clock',
          tip: `Created ${String(4 + index)} days ago`,
        },
      ],
    }),
  );
  const restarts = 3 + reading;
  const nodes: CanvasNode[] = [
    fact('entry', 'route', 'HTTPS', 'shop.example.com', { form: 'card' }),
    fact('checkout', 'application', 'checkout-api', 'Production', {
      form: 'card',
      status: { role: 'attention', label: 'Degraded' },
      hiddenConnections: expanded ? 0 : 4,
      findings: reading === 0 ? { count: 3, severity: 'warning' } : { count: 4, severity: 'error' },
      chips: [
        {
          id: 'restarts',
          text: `${String(restarts)} restarts`,
          tone: 'warning',
          tip: `Restarted ${String(restarts)} times since the last release`,
        },
        {
          id: 'ready',
          text: `${String(2 + reading)}/3 ready`,
          tone: reading === 0 ? 'warning' : 'success',
          tip: `${String(2 + reading)} of 3 instances are ready`,
        },
        { id: 'age', text: '12 d', tip: 'Created 12 days ago' },
        { id: 'region', text: 'eu-west-1' },
        { id: 'owner', text: 'Team Checkout' },
      ],
    }),
    fact('canary', 'instance', 'checkout-canary-7d9f-x2kq', 'Canary', {
      form: 'card',
      status: { role: 'error', label: 'Cannot start' },
      chips: [
        {
          id: 'bandwidth',
          text: 'Bandwidth accepted during backfill',
          icon: 'gauge',
          tip: 'Measured over the last minute',
        },
      ],
    }),
    fact('mirror', 'application', 'checkout-api-standby', 'Standby copy', {
      form: 'card',
      chips: [{ id: 'region', text: 'us-east-1', icon: 'map-pin' }],
    }),
    fact('config', 'settings', 'checkout-config', undefined),
    fact('credential', 'credential', 'checkout-db', undefined),
    fact('pool', 'release', 'checkout-7d9f', '5 of 6 ready', { form: 'card' }),
    ...instances,
  ];
  const edges: CanvasEdge[] = [
    flowEdge('serve', 'entry', 'checkout', 'serves', 'flow'),
    flowEdge('runs', 'checkout', 'canary', 'runs', 'hierarchy'),
    flowEdge('owns', 'checkout', 'pool', 'owns', 'hierarchy'),
    flowEdge('reads', 'checkout', 'config', 'reads', 'reference'),
    flowEdge('uses', 'checkout', 'credential', 'uses', 'reference'),
    flowEdge('same', 'checkout', 'mirror', 'same as', 'reference', {
      directed: false,
      equivalent: true,
    }),
    ...instances.map((instance) =>
      flowEdge(`owns-${instance.id}`, 'pool', instance.id, 'owns', 'hierarchy'),
    ),
  ];
  return { nodes, edges };
}

/** What the inspector and the hover card say of a resource: its recorded kind, its words, every chip whole, its findings and its connections by relationship. */
function nodeRows(node: CanvasNode, graph: SampleGraph): readonly KeyValueRow[] {
  const connections = new Map<string, number>();
  for (const { from, to, label } of graph.edges) {
    if (from === node.id || to === node.id) {
      connections.set(label ?? 'connects to', (connections.get(label ?? 'connects to') ?? 0) + 1);
    }
  }

  const { status, chips = [], findings } = node;
  return [
    { label: 'Kind', value: FLOW_KINDS[node.kind]?.label ?? node.kind },
    ...(status === undefined
      ? []
      : [
          {
            label: 'Status',
            value:
              status.role === undefined ? (
                status.label
              ) : (
                <Status role={status.role} motion="still">
                  {status.label}
                </Status>
              ),
          },
        ]),
    ...chips.map(({ id, text, tip }): KeyValueRow => ({
      id,
      label: `${id.charAt(0).toUpperCase()}${id.slice(1)}`,
      value: tip === undefined ? text : `${text} (${tip})`,
    })),
    ...(findings === undefined
      ? []
      : [
          {
            label: 'Findings',
            value: (
              <Stack direction="row" gap={4} align="center">
                <Badge
                  severity={findings.severity}
                  label="findings"
                  count={findings.count}
                  focusable={false}
                />
                <Text tone="muted">{`${String(findings.count)} open, highest ${formatSeverity(findings.severity).toLowerCase()}`}</Text>
              </Stack>
            ),
          },
        ]),
    {
      label: 'Connections',
      value: [...connections].map(([word, count]) => `${String(count)} ${word}`).join(' · '),
    },
  ];
}

/** What the inspector and the hover card say of a connection: its ends, its word and, for a pair that is one resource seen twice, why it is drawn double. */
function edgeRows(edge: CanvasEdge, graph: SampleGraph): readonly KeyValueRow[] {
  const name = (id: string) => graph.nodes.find((candidate) => candidate.id === id)?.label ?? id;
  return [
    { label: 'From', value: name(edge.from) },
    { label: 'To', value: name(edge.to) },
    {
      label: 'Relationship',
      value: `${edge.label ?? 'connects to'} · ${edge.role ?? 'reference'}`,
    },
    ...(edge.equivalent === true
      ? [{ label: 'Why linked', value: 'Both ends are one resource, seen from two places.' }]
      : []),
  ];
}

function FactsInspection({
  graph,
  nodeId,
  edgeId,
}: {
  readonly graph: SampleGraph;
  readonly nodeId: string | undefined;
  readonly edgeId: string | undefined;
}) {
  const node =
    nodeId === undefined ? undefined : graph.nodes.find((candidate) => candidate.id === nodeId);
  const edge =
    edgeId === undefined ? undefined : graph.edges.find((candidate) => candidate.id === edgeId);
  if (node !== undefined) {
    return (
      <Stack gap={4}>
        <Text variant="title">{node.label}</Text>
        <KeyValue labelWidth={96} rows={nodeRows(node, graph)} />
      </Stack>
    );
  }

  if (edge !== undefined) {
    return (
      <Stack gap={4}>
        <Text variant="title">{edge.label ?? 'Connection'}</Text>
        <KeyValue labelWidth={96} rows={edgeRows(edge, graph)} />
      </Stack>
    );
  }

  return (
    <span>
      Rest the pointer on a card or a line, or move the keyboard to one, to see its hover card.
      Select it to read the same facts here.
    </span>
  );
}

function FactsGallery() {
  const [reading, setReading] = useState<Reading>(0);
  const [expanded, setExpanded] = useState(false);
  const graph = useMemo(() => factGraph(reading, expanded), [reading, expanded]);
  const popover = typeof HTMLElement.prototype.showPopover === 'function';
  // One function for each of the two, and a new one only when the facts are new: a card that waits or shows under an older reading gives way to the newer.
  const renderNodeHover = useMemo(
    () =>
      (id: string): HoverCardContent | undefined => {
        const node = graph.nodes.find((candidate) => candidate.id === id);
        return node === undefined
          ? undefined
          : {
              label: `${node.label} details`,
              content: (
                <>
                  <Text variant="title">{node.label}</Text>
                  <KeyValue labelWidth={96} rows={nodeRows(node, graph)} />
                </>
              ),
            };
      },
    [graph],
  );
  const renderEdgeHover = useMemo(
    () =>
      (id: string): HoverCardContent | undefined => {
        const edge = graph.edges.find((candidate) => candidate.id === id);
        return edge === undefined
          ? undefined
          : {
              label: `${edge.label ?? 'Connection'} details`,
              content: (
                <>
                  <Text variant="title">{edge.label ?? 'Connection'}</Text>
                  <KeyValue labelWidth={96} rows={edgeRows(edge, graph)} />
                </>
              ),
            };
      },
    [graph],
  );
  const flow = (
    <Flow
      graph={graph}
      centreId="checkout"
      direction="right"
      label="Checkout release with what was read of it"
      inspect={(nodeId, edgeId) => (
        <FactsInspection graph={graph} nodeId={nodeId} edgeId={edgeId} />
      )}
      onExpand={() => {
        setExpanded(true);
      }}
      renderNodeHover={popover ? renderNodeHover : undefined}
      renderEdgeHover={popover ? renderEdgeHover : undefined}
    />
  );
  return (
    <div className={styles.playground}>
      <div className={styles.scenarios}>
        <Button
          size="compact"
          onClick={() => {
            setReading((before) => (before === 0 ? 1 : 0));
          }}
        >
          Read again
        </Button>
        <span
          className={styles.summary}
          role="status"
        >{`Reading ${String(reading + 1)} of 2. Only the facts change: no card moves.`}</span>
      </div>
      {popover ? <HoverCardHost>{flow}</HoverCardHost> : flow}
    </div>
  );
}

/**
 * What a card says besides its name, and what a rest on it opens. The checkout application shows two of its five chips, the two that its line has room for, and counts the rest (the full text of each is in its tip, the hover card and the list), the badge on its right corner is
 * its open findings at the highest step of the severity scale, and the failure below it, the connections that are not shown and the two settings docked on it keep their own places on the other corners. Each instance holds one step of the
 * scale, from trace to fatal. The application and its standby copy are one resource seen from two places, so the line between them is double. Rest the pointer on a card or a line, or move the keyboard to one, for half a second: the hover card says what the
 * inspector says when you select it. Read again changes the chips and the count of findings in place.
 * @layout fill
 * @height 620
 */
export const CardFacts = () => (
  <OnRequest what="the card facts">
    <FactsGallery />
  </OnRequest>
);

const ROUTES: SampleGraph = {
  nodes: [
    { id: 'app', kind: 'application', label: 'checkout-api', step: 0, state: 'present' },
    ...['blue', 'green', 'east', 'west', 'admin'].map((id): CanvasNode => ({
      id,
      kind: 'instance',
      label: `checkout-${id}`,
      step: 1,
      state: 'present',
      ...(id === 'green' ? { status: { role: 'error' as const, label: 'Not answering' } } : {}),
    })),
  ],
  edges: (
    [
      ['blue', 'orange', 'By weight'],
      ['green', 'orange', 'By weight'],
      ['east', 'teal', 'Nearest'],
      ['west', 'teal', 'Nearest'],
      ['admin', undefined, undefined],
    ] as const
  ).map(([to, tone, meaning]): CanvasEdge => ({
    id: `route-${to}`,
    from: 'app',
    to,
    role: 'flow',
    label: 'routes to',
    state: 'present',
    ...(to === 'green' ? { status: { role: 'error' } } : {}),
    ...(tone === undefined ? {} : { tone, meaning }),
  })),
};

function Routes({
  graph,
  centreId,
  label,
}: {
  readonly graph: SampleGraph;
  readonly centreId: string;
  readonly label: string;
}) {
  const [selected, setSelected] = useState<string>();
  return (
    <GraphCanvas
      state="ready"
      layout="flow"
      label={label}
      nodes={graph.nodes}
      edges={graph.edges}
      kinds={SAMPLE_KINDS}
      nouns={SAMPLE_NOUNS}
      centreId={centreId}
      selectedId={selected}
      onSelect={setSelected}
    />
  );
}

const GATEWAY: SampleGraph = {
  nodes: [
    { id: 'gateway', kind: 'service', label: 'public-gateway', step: 0, state: 'present' },
    { id: 'spare', kind: 'service', label: 'spare-gateway', step: 0, state: 'present' },
    ...['api-blue', 'api-green', 'east', 'west', 'primary', 'standby', 'admin'].map(
      (id): CanvasNode => ({ id, kind: 'application', label: id, step: 1, state: 'present' }),
    ),
  ],
  edges: (
    [
      ['api-blue', 'gateway', 'orange', 'By weight'],
      ['api-green', 'gateway', 'orange', 'By weight'],
      ['east', 'gateway', 'teal', 'Nearest'],
      ['west', 'gateway', 'teal', 'Nearest'],
      ['primary', 'gateway', 'pink', 'When the first fails'],
      ['standby', 'spare', 'pink', 'When the first fails'],
      ['admin', 'spare', undefined, undefined],
      ['west', 'spare', 'teal', 'Nearest'],
    ] as const
  ).map(([from, to, tone, meaning]): CanvasEdge => ({
    id: `${from}-${to}`,
    from,
    to,
    role: 'flow',
    label: 'routes to',
    state: 'present',
    ...(tone === undefined ? {} : { tone, meaning }),
  })),
};

/** Lines of three tones that reach one card. Each has a head and a way of its own there, so that no tone speaks for another, and those that say the same run together. Where the side of a card has no room for all of them, they share the last stretch in the ink of a plain line. */
export const LineTonesAtOneCard = () => (
  <OnRequest what="the ways in">
    <Routes
      graph={GATEWAY}
      centreId="gateway"
      label="What reaches public-gateway, 9 resources and 8 connections."
    />
  </OnRequest>
);

/** The ink of a line says one more thing of the connection, here how a route is chosen, and the row on the drawing says what each means. The line that fails keeps the colour of the failure, and a line with nothing to say is plain. */
export const LineTones = () => (
  <OnRequest what="the routes">
    <Routes
      graph={ROUTES}
      centreId="app"
      label="Routes of checkout-api, 6 resources and 5 connections."
    />
  </OnRequest>
);

const ACTIVITY_KEY: GraphLegend = {
  title: 'Key',
  entries: [
    { kind: 'node', state: 'present', activity: 'progress', label: 'Work under way' },
    { kind: 'node', state: 'present', activity: 'healthy', label: 'Healthy' },
    { kind: 'node', state: 'present', activity: 'attention', label: 'Needs attention' },
    { kind: 'node', state: 'present', activity: 'error', label: 'Failed' },
    { kind: 'node', state: 'present', mark: 'changed', label: 'Changed' },
  ],
};

const ACTIVITY_BRANCHES: SampleGraph = {
  nodes: [
    {
      id: 'east',
      kind: 'instance',
      label: 'checkout-east',
      step: 1,
      state: 'present',
      activity: 'healthy',
      stateLabel: 'Ready',
      sublabel: 'Ready',
    },
    {
      id: 'west',
      kind: 'instance',
      label: 'checkout-west',
      step: 1,
      state: 'present',
      activity: 'attention',
      stateLabel: 'Low capacity',
      sublabel: 'Low capacity',
      mark: 'changed',
    },
    {
      id: 'old',
      kind: 'instance',
      label: 'checkout-old',
      step: 1,
      state: 'present',
      activity: 'error',
      stateLabel: 'Failed to start',
      sublabel: 'Failed to start',
    },
  ],
  edges: [
    { id: 'a', from: 'app', to: 'east', state: 'present' },
    { id: 'b', from: 'app', to: 'west', state: 'present' },
    { id: 'c', from: 'app', to: 'old', state: 'present' },
  ],
};

/** Finish the update without moving the nodes. The snapshot shows the same work in progress, without motion. The key and list give the signs in words. */
export const Activity = () => {
  const [finished, setFinished] = useState(false);
  const [past, setPast] = useState(false);
  const [selectedId, setSelectedId] = useState<string | undefined>(undefined);
  const [view, setView] = useState<GraphView>('graph');
  const updating = past || !finished;
  const stateLabel = updating ? 'Updating' : 'Up to date';
  const app: CanvasNode = {
    id: 'app',
    kind: 'application',
    label: 'checkout-api',
    step: 0,
    state: 'present',
    activity: updating ? 'progress' : 'healthy',
    stateLabel,
    sublabel: stateLabel,
  };
  return (
    <OnRequest what="node activity">
      <div className={styles.column}>
        <div className={styles.row}>
          <Button
            disabledReason={past ? 'Return to live to change the update.' : undefined}
            onClick={() => {
              setFinished(!finished);
            }}
          >
            {finished ? 'Start update' : 'Finish update'}
          </Button>
          <Button
            onClick={() => {
              setPast(!past);
            }}
          >
            {past ? 'Return to live' : 'Show snapshot'}
          </Button>
        </div>
        <div className={styles.stage}>
          <GraphCanvas
            state="ready"
            label={
              past ? 'Activity around checkout-api at 14:10.' : 'Activity around checkout-api now.'
            }
            time={past ? 'past' : 'live'}
            nodes={[app, ...ACTIVITY_BRANCHES.nodes]}
            edges={ACTIVITY_BRANCHES.edges}
            kinds={SAMPLE_KINDS}
            nouns={SAMPLE_NOUNS}
            legend={ACTIVITY_KEY}
            steps={1}
            centreId="app"
            selectedId={selectedId}
            onSelect={setSelectedId}
            view={view}
            onViewChange={setView}
          />
        </div>
      </div>
    </OnRequest>
  );
};

const deployment: SampleGraph = {
  nodes: [
    { id: 'route', label: 'Storefront', kind: 'route', step: 0, state: 'present' },
    {
      id: 'api',
      label: 'checkout-api',
      kind: 'application',
      step: 1,
      state: 'present',
      activity: 'healthy',
    },
    { id: 'host', label: 'worker-02', kind: 'host', step: 2, state: 'present' },
  ],
  edges: [
    { id: 'traffic', from: 'route', to: 'api', label: 'routes to', role: 'flow', state: 'present' },
    { id: 'placement', from: 'api', to: 'host', label: 'runs on', role: 'flow', state: 'present' },
  ],
};

function DeploymentPanel() {
  const [view, setView] = useState<GraphView>('graph');
  const [nodeId, selectNode] = useState<string>();
  const [edgeId, selectEdge] = useState<string>();
  const edge = deployment.edges.find((item) => item.id === edgeId);
  const name = (id: string | undefined) => deployment.nodes.find((node) => node.id === id)?.label;
  return (
    <div className={styles.column}>
      <div className={`${styles.stage} ${styles.panel}`} data-view={view}>
        <GraphCanvas
          state="ready"
          layout="flow"
          presentation="panel"
          label="Checkout deployment"
          nodes={deployment.nodes}
          edges={deployment.edges}
          kinds={SAMPLE_KINDS}
          nouns={SAMPLE_NOUNS}
          selectedId={nodeId}
          onSelect={selectNode}
          selectedEdgeId={edgeId}
          onSelectEdge={selectEdge}
          view={view}
          onViewChange={setView}
        />
      </div>
      <span className={styles.summary} role="status">
        {edge
          ? `${name(edge.from)} ${edge.label} ${name(edge.to)}`
          : (name(nodeId) ?? 'Select a resource or connection to inspect it.')}
      </span>
    </div>
  );
}

/** A compact dashboard flow. Select a connection in Graph or List to read its relationship below the drawing. */
export const DashboardPanel = () => (
  <OnRequest what="the dashboard panel">
    <DeploymentPanel />
  </OnRequest>
);

const NETWORK = networkGraph();

/** A flow from the internet down, in frames: the network, its zones as columns through the tiers of subnets, and the subnets with what runs in them. The ranks are given; the frames nest by `parentId`. */
export const NetworkFlow = () => (
  <OnRequest what="the network">
    <Flow
      graph={NETWORK}
      direction="down"
      label="Graph of network prod-main, 2 zones and 6 subnets, from the internet down."
    />
  </OnRequest>
);

/** A flow left to right with no frames: identities, the roles they assume and the services the roles reach. The ranks come from the connections. */
export const TrustFlow = () => (
  <OnRequest what="the trust map">
    <Flow
      graph={trustGraph()}
      direction="right"
      label="Trust map: 10 identities, the roles they assume and the services the roles reach."
    />
  </OnRequest>
);

const FAN: Pick<FlowGraph, 'nodes' | 'edges'> = {
  nodes: [
    { id: 'zone', kind: 'application', label: 'example.test', step: 0, state: 'present' },
    ...Array.from({ length: 40 }, (_, index): CanvasNode => ({
      id: `record-${String(index)}`,
      kind: 'release',
      label: `record-${String(index + 1)}.example.test`,
      step: 1,
      state: 'present',
      fold: { stackAt: 100 },
    })),
  ],
  edges: Array.from({ length: 40 }, (_, index): CanvasEdge => ({
    id: `owns-${String(index)}`,
    from: 'zone',
    to: `record-${String(index)}`,
    label: 'owns',
    role: 'hierarchy',
    state: 'present',
  })),
};

/** A flow too large for its box that opens to be read (`firstFit="readable"`): the cards keep their size, the view starts at the centre, and the rest is a drag away. Fit shows the whole. */
export const OpensReadable = () => (
  <OnRequest what="forty records">
    <div className={styles.stage}>
      <GraphCanvas
        state="ready"
        layout="flow"
        firstFit="readable"
        label="Graph, 41 resources, from example.test."
        nodes={FAN.nodes}
        edges={FAN.edges}
        kinds={FLOW_KINDS}
        nouns={SAMPLE_NOUNS}
        centreId="zone"
        onSelect={() => undefined}
      />
    </div>
  </OnRequest>
);

/**
 * A graph that changes while it is drawn, as a host's does when it watches a live system. Add and remove instances: the ones that stay keep their places and the view stays where it is, a new one goes beside the release it hangs from, and one that leaves leaves a gap. The fit tool
 * tidies as well as fits, and is drawn as the call to action once the picture has drifted from a whole layout or part of it is out of the view. Nothing is ever tidied by itself.
 */
export const GrowsInPlace = () => {
  const [present, setPresent] = useState<readonly number[]>([0, 1, 2, 3, 4, 5]);
  const [next, setNext] = useState(6);
  const [selectedId, setSelectedId] = useState<string | undefined>(undefined);
  const graph = growingGraph(present);
  return (
    <div className={styles.column}>
      <div className={styles.row}>
        <Button
          onClick={() => {
            setPresent((before) => [...before, next]);
            setNext((before) => before + 1);
          }}
        >
          Add an instance
        </Button>
        <Button
          onClick={() => {
            setPresent((before) => before.slice(1));
          }}
        >
          Remove an instance
        </Button>
      </div>
      <div className={styles.stage}>
        <GraphCanvas
          state="ready"
          label="Graph, centred on checkout-api. Instances come and go."
          nodes={graph.nodes}
          edges={graph.edges}
          kinds={SAMPLE_KINDS}
          nouns={SAMPLE_NOUNS}
          centreId="c"
          selectedId={selectedId}
          onSelect={setSelectedId}
        />
      </div>
    </div>
  );
};

/** The text alternative of the same graph: a table with one row for each node, its kind, its state in words and every connection read from it. `L` switches back. */
export const ListView = () => (
  <Explore graph={neighbourhoodGraph()} label="Graph, centred on checkout-api." view="list" />
);

/** An inspector's width: the toolbar keeps Fit and List, the zoom buttons drop out, and the labels stay. */
export const Narrow = () => (
  <Explore
    graph={basicGraph()}
    label="Graph, 3 resources, centred on checkout-api."
    steps={1}
    size="narrow"
  />
);

/** The graph is being read: a busy bar at once, and the grey shapes of a graph only if it takes longer than a quarter of a second. */
export const Loading = () => (
  <div className={styles.stage}>
    <GraphCanvas state="loading" label="Graph, loading" />
  </div>
);

/** Nothing to show, and it is known to be everything. */
export const Empty = () => (
  <div className={styles.stage}>
    <GraphCanvas
      state="empty"
      label="Graph, empty"
      title="Nothing is connected yet"
      hint="This resource is not connected to anything the graph shows."
    />
  </div>
);

/** The graph could not be read: the canvas is replaced by the error and a retry. */
export const Failed = () => (
  <div className={styles.stage}>
    <GraphCanvas
      state="failed"
      label="Graph, could not be read"
      title="The graph could not be read."
      message="The service did not answer. Try again in a moment."
      onRetry={() => undefined}
    />
  </div>
);

// What a host's visual source holds for the keys a node names: here a fixed few, so the example needs no host. A node names the key of its own visual and of its type; the canvas reads whichever the source has.
const VISUALS: Readonly<
  Record<
    string,
    {
      readonly icon: string;
      readonly tone?: 'orange' | 'green' | 'blue' | 'purple' | 'pink' | 'red' | 'teal';
    }
  >
> = {
  'res:app': { icon: 'network', tone: 'pink' },
  'type:release': { icon: 'history', tone: 'purple' },
  'type:instance': { icon: 'boxes', tone: 'teal' },
  'type:host': { icon: 'server', tone: 'orange' },
};
const SOURCE: VisualSource = { get: (key) => VISUALS[key], subscribe: () => () => undefined };

/**
 * The icon of a node comes from the host: its own visual, else its type's, else the glyph of its kind. Here the application has a picture of its own (a network, in pink); releases, instances and hosts take their type's (a history in
 * purple, boxes in teal, a server in orange); the settings and the credential draw the glyph of their kind. A picture that cannot be loaded draws the glyph.
 */
export const Icons = () => {
  const graph = neighbourhoodGraph();
  const named: SampleGraph = {
    ...graph,
    nodes: graph.nodes.map((node) => {
      if (node.id === 'app') {
        return { ...node, visual: { visual: 'res:app' } };
      }

      return node.kind === 'release' || node.kind === 'instance' || node.kind === 'host'
        ? { ...node, visual: { type: `type:${node.kind}` } }
        : node;
    }),
  };
  return (
    <VisualSourceProvider source={SOURCE}>
      <Explore graph={named} label="Graph with icons from the host, centred on checkout-api." />
    </VisualSourceProvider>
  );
};

/** A large graph, drawn when it is asked for: a page that shows every example should not pay for thousands of shapes until someone wants to see them. */
function Large({ count }: { readonly count: number }) {
  const [drawn, setDrawn] = useState(false);
  const total = count.toLocaleString('en-US');
  if (!drawn) {
    return (
      <Button
        onClick={() => {
          setDrawn(true);
        }}
      >
        {`Draw ${total} nodes`}
      </Button>
    );
  }

  return (
    <Explore
      graph={generatedGraph(count)}
      label={`Graph, ${total} resources.`}
      size="tall"
      steps={2}
    />
  );
}

/** Fifty nodes, drawn when asked for: every label is drawn. */
export const Fifty = () => <Large count={50} />;

/** Three hundred nodes, drawn when asked for: only the centre, the selection, the focus and the hover are named, and the baseline still pans and zooms at the frame rate. */
export const ThreeHundred = () => <Large count={300} />;

/** A thousand nodes, drawn when asked for: the size where a host that needs more supplies an engine. */
export const Thousand = () => <Large count={1000} />;

const HOST_GRAPH: SampleGraph = {
  nodes: [
    { id: 'app', kind: 'application', label: 'checkout', step: 0, state: 'present' },
    { id: 'east', kind: 'instance', label: 'east', step: 1, state: 'present' },
    { id: 'west', kind: 'instance', label: 'west', step: 1, state: 'present' },
    { id: 'worker', kind: 'instance', label: 'monitor', step: 1, state: 'present' },
  ],
  edges: [
    { id: 'runs', from: 'app', to: 'worker', role: 'hierarchy', label: 'runs', state: 'present' },
    { id: 'sends', from: 'app', to: 'east', role: 'flow', label: 'sends', state: 'present' },
    { id: 'mirrors', from: 'app', to: 'west', role: 'flow', label: 'mirrors', state: 'present' },
    {
      id: 'checks',
      from: 'worker',
      to: 'west',
      role: 'reference',
      label: 'checks',
      strength: 'weak',
      state: 'present',
    },
  ],
};

function appendSvg<K extends keyof SVGElementTagNameMap>(
  parent: Element,
  tag: K,
  attributes: Readonly<Record<string, string | number | undefined>>,
) {
  const child = parent.ownerDocument.createElementNS('http://www.w3.org/2000/svg', tag);
  for (const [name, value] of Object.entries(attributes)) {
    if (value !== undefined) {
      child.setAttribute(name, String(value));
    }
  }

  parent.append(child);
  return child;
}

function flag(group: SVGGElement, name: string, active: boolean) {
  if (group.hasAttribute(name) === active) {
    return;
  }

  if (active) {
    group.setAttribute(name, 'true');
  } else {
    group.removeAttribute(name);
  }
}

// The host paints its own shapes, but never chooses a route, a port or the direction of an arrow.
function drawHostScene(camera: SVGGElement, { scene, palette }: GraphEngineFrame) {
  camera.replaceChildren();
  for (const ring of scene.rings) {
    const group = appendSvg(camera, 'g', { 'data-ov-step': ring.step });
    appendSvg(group, 'ellipse', { cx: ring.cx, cy: ring.cy, rx: ring.rx, ry: ring.ry });
    if (ring.label !== '') {
      appendSvg(group, 'text', { x: ring.labelAt.x, y: ring.labelAt.y + 4 }).textContent =
        ring.label;
    }
  }

  const focusLine = appendSvg(camera, 'path', { class: styles.hostFocus });
  const lines = appendSvg(camera, 'g', {});
  const words = appendSvg(camera, 'g', {});
  const edges = scene.edges.map((edge) => {
    const group = appendSvg(lines, 'g', {
      class: styles.hostLine,
      'data-ov-id': edge.id,
      'data-ov-strength': edge.weak ? 'weak' : undefined,
    });

    const path = graphPathData(edge.path);
    appendSvg(group, 'path', { d: path, 'data-ov-path': edge.path.kind });
    if (edge.arrow !== undefined) {
      appendSvg(group, 'polygon', {
        points: edge.arrow.map(({ x, y }) => `${String(x)},${String(y)}`).join(' '),
      });
    }

    const label = appendSvg(words, 'text', {
      x: edge.labelAt.x,
      y: edge.labelAt.y + 4,
      'data-ov-id': edge.id,
    });
    const count =
      edge.path.count !== undefined && edge.path.count > 1 ? `×${String(edge.path.count)}` : '';
    return { edge, group, path, label, count };
  });
  const nodes = scene.nodes.map((node) => {
    const group = appendSvg(camera, 'g', {
      class: styles.hostNode,
      'data-ov-id': node.id,
      'data-ov-hue': node.hue,
      transform:
        node.box === undefined ? `translate(${String(node.x)} ${String(node.y)})` : undefined,
    });
    const { ink, tint } = palette.hues[node.hue];
    if (node.box !== undefined) {
      // Route endpoints are already on these absolute faces. Drawing a dot at the centre would leave a gap.
      const { x0, y0, x1, y1 } = node.box;
      const width = x1 - x0;
      const height = y1 - y0;
      appendSvg(group, 'rect', {
        x: x0 - 4,
        y: y0 - 4,
        width: width + 8,
        height: height + 8,
        class: styles.hostFocus,
      });
      appendSvg(group, 'rect', {
        x: x0,
        y: y0,
        width,
        height,
        stroke: ink,
        'stroke-width': node.centre ? 2 : 1,
        fill: tint,
        'data-ov-body': 'true',
      });
      const label = appendSvg(group, 'text', {
        x: node.x,
        y: node.y + (node.sublabel === undefined ? 4 : -3),
      });
      label.textContent = node.label;
      if (node.sublabel !== undefined) {
        appendSvg(label, 'tspan', { x: node.x, dy: 14 }).textContent = node.sublabel;
      }

      return { node, group };
    }

    if (node.centre) {
      appendSvg(group, 'circle', { r: node.radius + 4, stroke: ink, fill: 'none' });
    }

    appendSvg(group, 'circle', { r: node.radius + 8, class: styles.hostFocus });
    appendSvg(group, 'circle', { r: node.radius, stroke: ink, fill: tint, 'data-ov-body': 'true' });
    const side = node.labelSide;
    const x = side === 'left' ? -23 : side === 'right' ? 23 : 0;
    const y = side === 'above' ? -node.radius - 8 : side === 'below' ? node.radius + 15 : 4;
    const lift = node.sublabel === undefined || side === 'below' ? 0 : side === 'above' ? 14 : 7;
    const label = appendSvg(group, 'text', {
      x,
      y: y - lift,
      'text-anchor': x < 0 ? 'end' : x > 0 ? 'start' : 'middle',
    });
    label.textContent = node.label;
    if (node.sublabel !== undefined) {
      appendSvg(label, 'tspan', { x, dy: 14 }).textContent = node.sublabel;
    }

    return { node, group };
  });

  return (frame: GraphEngineFrame) => {
    const { focused, selectedId, selectedEdgeId, focusedEdgeId } = frame;
    let outline = '';
    for (const { edge, group, path, label, count } of edges) {
      const focus = focused && edge.id === focusedEdgeId;
      const picked = edge.id === selectedEdgeId;
      const hovered = edge.id === frame.hoveredEdgeId;
      const selected = edge.from === selectedId || edge.to === selectedId;
      flag(group, 'data-ov-focused', focus);
      flag(group, 'data-ov-picked', picked);
      flag(group, 'data-ov-selected', selected);
      flag(group, 'data-ov-hovered', hovered);
      if (focus) {
        outline = path;
      }

      let word = count;
      if (
        frame.edgeLabels &&
        (edge.labelled || picked || hovered || focus || (selected && edge.path.kind === 'straight'))
      ) {
        word = edge.label ?? count;
      }

      if (label.textContent !== word) {
        label.textContent = word;
      }
    }

    if (focusLine.getAttribute('d') !== outline) {
      focusLine.setAttribute('d', outline);
    }

    for (const { node, group } of nodes) {
      const selected = node.id === selectedId;
      const focus = focused && focusedEdgeId === undefined && node.id === frame.focusedId;
      const hovered = node.id === frame.hoveredId;
      flag(group, 'data-ov-selected', selected);
      flag(group, 'data-ov-focused', focus);
      flag(group, 'data-ov-hovered', hovered);
      let labelled = frame.labels === 'all' && node.labelled;
      if (node.centre || selected || focus || hovered) {
        labelled = true;
      }

      flag(group, 'data-ov-labelled', labelled);
    }
  };
}

const HOST_ENGINE: GraphEngine = {
  name: 'host-svg',
  mount({ element }) {
    const svg = appendSvg(element, 'svg', {
      class: styles.hostDrawing,
      'aria-hidden': 'true',
      focusable: 'false',
    });
    const camera = appendSvg(svg, 'g', { 'text-anchor': 'middle' });
    let previous: GraphEngineFrame | undefined;
    let paint: ((frame: GraphEngineFrame) => void) | undefined;
    return {
      render(frame) {
        const { viewport } = frame;
        if (previous?.viewport !== viewport) {
          camera.setAttribute(
            'transform',
            `translate(${String(viewport.x)} ${String(viewport.y)}) scale(${String(viewport.k)})`,
          );
        }

        // Keep the shapes through camera moves and interaction.
        if (
          paint === undefined ||
          previous?.scene !== frame.scene ||
          previous.palette !== frame.palette
        ) {
          paint = drawHostScene(camera, frame);
        }

        paint(frame);
        previous = frame;
      },
      destroy() {
        previous = undefined;
        paint = undefined;
        svg.remove();
      },
    };
  },
};

/** A host draws rounded branches and a dashed reference curve to the faces of Flow cards, or straight lines between dots in Rings. The canvas still handles the pointer, keyboard and list. */
export const HostEngine = () => {
  const [layout, setLayout] = useState<'flow' | 'rings'>('flow');
  return (
    <OnRequest what="the host engine">
      <div className={styles.column}>
        <Explore
          graph={HOST_GRAPH}
          label="Checkout connections"
          layout={layout}
          onLayoutChange={setLayout}
          engine={HOST_ENGINE}
          picked="checks"
          steps={1}
        />
        <span className={styles.summary}>
          Press C to focus a connection, Enter to select it and L to read the list.
        </span>
      </div>
    </OnRequest>
  );
};

// An engine that cannot start: the canvas draws the graph itself and tells the host why.
const BROKEN: GraphEngine = {
  name: 'example',
  mount: () => {
    throw new Error('The drawing surface is not available.');
  },
};

/** A drawing engine that fails to start: nothing is lost, the canvas draws the graph itself, and the host is told once. */
export const EngineFailure = () => {
  const [reason, setReason] = useState<string | undefined>(undefined);
  return (
    <div className={styles.column}>
      {reason === undefined ? null : (
        <Notice tone="warning">{`The engine failed: ${reason} The canvas drew the graph itself.`}</Notice>
      )}
      <Explore
        graph={basicGraph()}
        label="Graph, 3 resources, centred on checkout-api."
        steps={1}
        engine={BROKEN}
        onEngineFailure={setReason}
      />
    </div>
  );
};

/** The toolbar on its own, at full and compact widths. The last example highlights Fit when part of the graph has drifted out of view. */
export const Controls = () => (
  <div className={styles.row}>
    <div className={styles.sample}>
      <GraphControls
        label="Zoom and fit"
        zoomInLabel="Zoom in"
        zoomOutLabel="Zoom out"
        fitLabel="Fit and tidy"
        onZoomIn={() => undefined}
        onZoomOut={() => undefined}
        onFit={() => undefined}
        openElsewhere={{ label: 'Open in the graph page', onOpen: () => undefined }}
      />
    </div>
    <div className={styles.sample}>
      <GraphControls
        label="Zoom and fit"
        zoomInLabel="Zoom in"
        zoomOutLabel="Zoom out"
        fitLabel="Fit and tidy"
        onZoomIn={() => undefined}
        onZoomOut={() => undefined}
        onFit={() => undefined}
        compact
      />
    </div>
    <div className={styles.sample}>
      <GraphControls
        label="Zoom and fit"
        zoomInLabel="Zoom in"
        zoomOutLabel="Zoom out"
        fitLabel="Fit and tidy"
        onZoomIn={() => undefined}
        onZoomOut={() => undefined}
        onFit={() => undefined}
        offered
      />
    </div>
  </div>
);

/** The key on its own: a drawn sample for each state and mark, in the caller's words. */
export const Key = () => (
  <div className={styles.row}>
    <GraphKey title={KEY.title} entries={KEY.entries} />
    <GraphKey title={COMPARED_KEY.title} entries={COMPARED_KEY.entries} />
    <GraphKey title={GAP_KEY.title} entries={GAP_KEY.entries} time="gap" />
  </div>
);
