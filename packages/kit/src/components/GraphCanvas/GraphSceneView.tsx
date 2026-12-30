import { memo, useId, useMemo, type ReactElement } from 'react';
import type { GraphEngineFrame, GraphScene, GraphSize } from './engine';
import { FlowCard } from './FlowCard';
import type { FrameDecoration } from './frameDecoration';
import { FrameBands, FrameControls, FrameFills, FrameLayer } from './FrameLayer';
import { GraphDefs } from './GraphDefs';
import { GraphEdgeLabel, GraphEdgeShape, GraphRingShape } from './GraphEdgeShape';
import { canPreviewEdge, canPreviewNode } from './GraphHover';
import { ForegroundLabel, GraphNodeShape } from './GraphNodeShape';
import { GraphSlotShape } from './GraphSlotShape';
import styles from './GraphSceneView.module.css';
import { EDGE_SLOP } from './hit';
import { visibleScene, type GraphZoom } from './levels';
import { useMounted } from './mountQueue';
import { progressLimit } from './scene';
import { GraphMotionFrame, type GraphMotion } from './useGraphMotion';

/** What the baseline draws from the frame an engine would be given, less what only an engine needs. */
export type GraphSceneViewProps = {
  readonly scene: GraphScene;
  /** Plays the change from the drawing before to this one. Only a live flow the canvas draws itself, asked to animate and under neither reduced-motion gate. */
  readonly motion: GraphMotion | undefined;
  readonly decoration?: FrameDecoration | undefined;
  /** Flow only. Highlight is paint state, never part of a scene or a route. */
  readonly highlight:
    | {
        readonly nodes: ReadonlySet<string>;
        readonly lines: ReadonlySet<string>;
        readonly ends: { readonly from: string; readonly to: string } | undefined;
      }
    | undefined;
  readonly viewport: GraphEngineFrame['viewport'];
  readonly size: GraphSize;
  /** A flow changes detail at settled zoom levels. Rings keep their own label and glyph budgets. */
  readonly zoom: GraphZoom | undefined;
  readonly selectedId: string | undefined;
  readonly selectedEdgeId: string | undefined;
  /** The node the keyboard ring is on, when the canvas has the keyboard's focus; the ring is not drawn otherwise. */
  readonly focusedId: string | undefined;
  /** The connection the keyboard ring is on, likewise. */
  readonly focusedEdgeId: string | undefined;
  readonly hoveredId: string | undefined;
  readonly hoveredEdgeId: string | undefined;
  /** A flow with a hover card for its cards and dots: each is marked as a target (`data-ov-graph-node`) when it is a present original. */
  readonly nodeHover?: boolean | undefined;
  /** A flow with a hover card for its lines: each present line of its own gets a stroke for the pointer (`data-ov-graph-edge`) under the line it draws. */
  readonly edgeHover?: boolean | undefined;
  readonly labels: GraphEngineFrame['labels'];
  readonly edgeLabels: boolean;
  /** The second line of a node is drawn (it thins out when the graph is far out, before anything else does). */
  readonly sublabels: boolean;
  /** The glyphs inside the nodes and the heads of the arrows are drawn. A large graph far out leaves them out (they would be a few pixels), and so draws about half the shapes; the nodes themselves are never left out. */
  readonly detail: boolean;
  readonly time: GraphEngineFrame['time'];
  readonly onImageError: (src: string) => void;
};

type ContentProps = Omit<GraphSceneViewProps, 'viewport' | 'size' | 'motion'> & {
  /** The width of a line's stroke for the pointer, in the scene's units: the camera scales it, so it is what keeps the reach of the hit test (`EDGE_SLOP` screen pixels each side) at any zoom. */
  readonly reach: number | undefined;
  /** The cards not mounted yet, while a large drawing mounts over several tasks, and so not the lines to them either. */
  readonly waiting: ReadonlySet<string> | undefined;
  /** The frames mounted so far, while a large first drawing mounts them; the boundaries, the crossing marks and the frames' commands come with the last of them. */
  readonly frames: ReadonlySet<string> | undefined;
};

const NO_CARDS: GraphScene['nodes'] = [];
const NO_FRAMES: readonly string[] = [];
const NO_RUNS: FrameDecoration['runs'] = [];
const NO_CROSSINGS: FrameDecoration['crossings'] = [];

type EdgeLayersProps = Pick<
  ContentProps,
  | 'highlight'
  | 'selectedId'
  | 'selectedEdgeId'
  | 'focusedId'
  | 'hoveredId'
  | 'focusedEdgeId'
  | 'hoveredEdgeId'
  | 'edgeHover'
  | 'edgeLabels'
  | 'detail'
  | 'zoom'
  | 'waiting'
> & { readonly edges: GraphScene['edges'] };

/** The lines and their words need no reconciliation when only a node's paint changes. */
const EdgeLayers = memo(function EdgeLayers({
  edges,
  highlight,
  selectedId,
  selectedEdgeId,
  focusedId,
  hoveredId,
  focusedEdgeId,
  hoveredEdgeId,
  edgeHover,
  edgeLabels,
  detail,
  zoom,
  waiting,
}: EdgeLayersProps) {
  const all = useMemo(
    () =>
      edgeElements({
        edges,
        highlight,
        selectedId,
        selectedEdgeId,
        focusedId,
        hoveredId,
        focusedEdgeId,
        hoveredEdgeId,
        edgeHover,
        edgeLabels,
        detail,
        zoom,
      }),
    [
      edges,
      highlight,
      selectedId,
      selectedEdgeId,
      focusedId,
      hoveredId,
      focusedEdgeId,
      hoveredEdgeId,
      edgeHover,
      edgeLabels,
      detail,
      zoom,
    ],
  );
  let { lines, words } = all;
  if (waiting !== undefined) {
    const held = new Set<string>();
    lines = lines.filter((_, index) => {
      const { id, from, to } = edges[index]!;
      const waits = waiting.has(from) || waiting.has(to);
      if (waits) {
        held.add(id);
      }

      return !waits;
    });
    words = words.filter(({ key }) => !held.has(key!));
  }

  return (
    <>
      <g data-ov-layer="edge">{lines}</g>
      {words.length > 0 && <g data-ov-layer="edge-label">{words}</g>}
    </>
  );
});

/** An element for each line, in the order of the lines, and for each word. The elements of a drawing that mounts over several tasks stay the same ones, so a slice visits only what it adds. */
function edgeElements({
  edges,
  highlight,
  selectedId,
  selectedEdgeId,
  focusedId,
  hoveredId,
  focusedEdgeId,
  hoveredEdgeId,
  edgeHover,
  edgeLabels,
  detail,
  zoom,
}: Omit<EdgeLayersProps, 'waiting'>): {
  readonly lines: readonly ReactElement[];
  readonly words: readonly ReactElement[];
} {
  const lines: ReactElement[] = [];
  const words: ReactElement[] = [];
  const readable = zoom === undefined || zoom === 'full';
  const arrows = zoom === undefined ? detail : zoom !== 'overview';
  for (const edge of edges) {
    const picked = edge.id === selectedEdgeId;
    const hovered = edge.id === hoveredEdgeId;
    const focused = edge.id === focusedEdgeId;
    const touches = zoom === undefined && (edge.from === selectedId || edge.to === selectedId);
    const raised = highlight?.lines.has(edge.id);
    const muted = raised === false && !hovered && !focused ? 'true' : undefined;
    // A flow only reveals the word of the line under the pointer or selected. Below full detail each bundle is just one line.
    const word =
      edgeLabels && edge.label !== undefined && (zoom === undefined || picked || hovered);
    const showWord = readable && (word || (edge.path.count ?? 1) > 1);
    const hit = edgeHover === true && zoom !== undefined && canPreviewEdge(edge, zoom);
    lines.push(
      <GraphEdgeShape
        key={edge.id}
        edge={edge}
        selected={touches || (raised === true && !picked)}
        picked={picked}
        hovered={hovered}
        focused={focused}
        endLit={
          edge.quiet === true &&
          [selectedId, focusedId, hoveredId].some((id) => id === edge.from || id === edge.to)
        }
        data-ov-muted={muted}
        data-ov-with-word={showWord && edge.status !== undefined ? 'true' : undefined}
        data-ov-hit={hit ? 'true' : undefined}
        showArrow={arrows}
      />,
    );

    if (showWord) {
      words.push(
        <GraphEdgeLabel
          key={edge.id}
          edge={edge}
          selected={edgeLabels && touches}
          picked={edgeLabels && picked}
          hovered={edgeLabels && hovered}
          data-ov-muted={muted}
          data-ov-graph-edge={hit ? edge.id : undefined}
        />,
      );
    }
  }

  return { lines, words };
}

type CardsProps = Pick<
  ContentProps,
  'selectedId' | 'focusedId' | 'hoveredId' | 'nodeHover' | 'time' | 'onImageError' | 'waiting'
> & {
  readonly nodes: GraphScene['nodes'];
  readonly zoom: GraphZoom;
  readonly highlighted: ReadonlySet<string> | undefined;
  readonly framed: ReadonlySet<string> | undefined;
};

/** The cards of a flow, less those that wait. As with the lines, a slice finds the elements of the cards already mounted unchanged and passes them over. */
const Cards = memo(function Cards({
  nodes,
  zoom,
  selectedId,
  focusedId,
  hoveredId,
  highlighted,
  nodeHover,
  time,
  framed,
  onImageError,
  waiting,
}: CardsProps) {
  const all = useMemo(() => {
    const cards: ReactElement[] = [];
    for (const node of nodes) {
      if (node.form !== 'dot') {
        const focused = node.id === focusedId;
        cards.push(
          <FlowCard
            key={node.id}
            node={node}
            zoom={zoom}
            selected={node.id === selectedId}
            hover={nodeHover === true && canPreviewNode(node)}
            focused={focused}
            hovered={node.id === hoveredId}
            muted={highlighted !== undefined && !highlighted.has(node.id) && !focused}
            inGap={time === 'gap'}
            framed={framed?.has(node.id)}
            onImageError={onImageError}
          />,
        );
      }
    }

    return cards;
  }, [
    nodes,
    zoom,
    selectedId,
    focusedId,
    hoveredId,
    highlighted,
    nodeHover,
    time,
    framed,
    onImageError,
  ]);
  return waiting === undefined ? all : all.filter(({ key }) => !waiting.has(key!));
});

/** Both layers draw in graph units. Neither the settled camera nor a gesture belongs on the SVG. */
const Content = memo(function Content({
  scene,
  decoration,
  highlight,
  selectedId,
  selectedEdgeId,
  focusedId,
  focusedEdgeId,
  hoveredId,
  hoveredEdgeId,
  nodeHover,
  edgeHover,
  reach,
  labels,
  edgeLabels,
  sublabels,
  detail,
  time,
  onImageError,
  zoom,
  waiting,
  frames,
}: ContentProps) {
  const groups =
    decoration === undefined || frames === undefined
      ? decoration?.groups
      : decoration.groups.filter(({ id }) => frames.has(id));
  const complete = frames === undefined ? decoration : undefined;
  const base = useId().replaceAll(':', '');
  const hatchId = `${base}-hatch`;
  const overview = zoom === 'overview';
  const glyphs = zoom === undefined ? detail : !overview;
  // HTML cards own their pictures. Only mounted SVG dots need definitions, one per monochrome source.
  const masks = useMemo(() => {
    const byPicture = new Map<string, string>();
    if (glyphs) {
      for (const node of scene.nodes) {
        const { src, mode } = node.icon;
        if (
          (node.form === undefined || node.form === 'dot') &&
          src !== undefined &&
          mode === 'mask' &&
          !byPicture.has(src)
        ) {
          byPicture.set(src, `${base}-mask-${String(byPicture.size)}`);
        }
      }
    }

    return byPicture;
  }, [scene.nodes, base, glyphs]);
  const maskList = useMemo(() => [...masks], [masks]);
  // Flow progress and change batches share one motion budget (see `useProgressMotion`). Rings keep the three arcs that turn by themselves.
  const limit = useMemo(
    () => (zoom === undefined ? progressLimit(scene.nodes, (node) => node) : 0),
    [scene.nodes, zoom],
  );
  const dots: ReactElement[] = [];
  const raised: ReactElement[] = [];
  for (const [index, node] of scene.nodes.entries()) {
    if (zoom !== undefined && node.form !== 'dot') {
      continue;
    }

    const selected = node.id === selectedId;
    const focused = node.id === focusedId;
    const hovered = node.id === hoveredId;
    const muted = highlight !== undefined && !highlight.nodes.has(node.id) && !focused;
    const motion =
      zoom === undefined && time === 'live' && (node.activity !== 'progress' || index <= limit)
        ? 'auto'
        : 'still';
    const hover = nodeHover === true && canPreviewNode(node);
    // Raise only the label: moving a body between SVG groups restarts its progress arc.
    const up =
      !overview &&
      !muted &&
      (node.centre ||
        selected ||
        focused ||
        hovered ||
        node.id === highlight?.ends?.from ||
        node.id === highlight?.ends?.to);
    if (up) {
      raised.push(
        zoom === undefined ? (
          <ForegroundLabel key={node.id} node={node} showSublabel />
        ) : (
          <g key={node.id} data-ov-label-for={node.id}>
            <ForegroundLabel node={node} showSublabel={zoom !== 'compact'} />
          </g>
        ),
      );
    }

    dots.push(
      <GraphNodeShape
        key={node.id}
        node={node}
        data-ov-muted={muted ? 'true' : undefined}
        data-ov-graph-node={hover ? node.id : undefined}
        selected={selected}
        focused={focused}
        hovered={hovered}
        bare={overview}
        showLabel={!up && (zoom === undefined ? labels === 'all' && node.labelled : !overview)}
        showSublabel={zoom === undefined ? sublabels : zoom === 'full'}
        showGlyph={glyphs}
        inGap={time === 'gap'}
        motion={motion}
        hatchId={hatchId}
        maskId={node.icon.src === undefined ? undefined : masks.get(node.icon.src)}
        onImageError={onImageError}
      />,
    );
  }

  return (
    <>
      <svg
        className={styles.scene}
        style={{ '--_hit': reach === undefined ? undefined : String(reach) }}
        data-ov-time={time}
        data-ov-summary-control={
          decoration !== undefined && decoration.controls.size > decoration.groups.length
            ? 'true'
            : undefined
        }
        aria-hidden="true"
        focusable="false"
      >
        <GraphDefs hatchId={hatchId} masks={maskList} />
        {decoration !== undefined && decoration.bands.length > 0 ? (
          <FrameBands bands={decoration.bands} />
        ) : null}
        {decoration !== undefined &&
        groups !== undefined &&
        (decoration.runs.length > 0 || (overview && groups.length > 0)) ? (
          <FrameFills
            groups={groups}
            choices={decoration.choices}
            runs={complete?.runs ?? NO_RUNS}
            overview={overview}
          />
        ) : null}
        {scene.rings.length > 0 && (
          <g>
            {scene.rings.map((ring) => (
              <GraphRingShape key={ring.step} ring={ring} />
            ))}
          </g>
        )}
        <EdgeLayers
          edges={scene.edges}
          highlight={highlight}
          selectedId={selectedId}
          selectedEdgeId={selectedEdgeId}
          focusedId={focusedId}
          hoveredId={hoveredId}
          focusedEdgeId={focusedEdgeId}
          hoveredEdgeId={hoveredEdgeId}
          edgeHover={edgeHover}
          edgeLabels={edgeLabels}
          detail={detail}
          zoom={zoom}
          waiting={waiting}
        />
        {decoration !== undefined &&
        groups !== undefined &&
        (groups.length > 0 || decoration.runs.length > 0) ? (
          <FrameLayer
            groups={groups}
            choices={decoration.choices}
            runs={complete?.runs ?? NO_RUNS}
            crossings={complete?.crossings ?? NO_CROSSINGS}
            overview={overview}
            interactive={decoration.onCollapse !== undefined}
          />
        ) : null}
        {scene.slots.length > 0 && !overview && (
          <g>
            {scene.slots.map((slot) => (
              <GraphSlotShape key={slot.id} slot={slot} />
            ))}
          </g>
        )}
        {dots.length > 0 && <g data-ov-layer="node">{dots}</g>}
        {raised.length > 0 && <g data-ov-layer="node-label">{raised}</g>}
      </svg>
      {zoom === undefined ? null : (
        <Cards
          nodes={scene.nodes}
          zoom={zoom}
          selectedId={selectedId}
          focusedId={focusedId}
          hoveredId={hoveredId}
          highlighted={highlight?.nodes}
          nodeHover={nodeHover}
          time={time}
          framed={decoration?.framed}
          onImageError={onImageError}
          waiting={waiting}
        />
      )}
      {complete?.onCollapse !== undefined && complete.controls.size > 0 ? (
        <FrameControls
          controls={complete.controls}
          names={complete.names}
          onCollapse={complete.onCollapse}
        />
      ) : null}
    </>
  );
});

function View(props: GraphSceneViewProps) {
  const { scene, viewport, size, zoom } = props;
  const visible = useMemo(
    () => (zoom === undefined ? scene : visibleScene(scene, viewport, size, zoom)),
    [scene, viewport, size, zoom],
  );
  const full = props.decoration;
  const decoration = useMemo(() => {
    if (full === undefined || full.crossings.length === 0 || visible.edges === scene.edges) {
      return full;
    }

    // A culled route (including a side connection at overview) has no marker. Never intersect it again on zoom.
    const mounted = new Set(visible.edges.map((edge) => edge.id));
    return { ...full, crossings: full.crossings.filter(({ edgeId }) => mounted.has(edgeId)) };
  }, [full, visible.edges, scene.edges]);
  const cards = useMemo(
    () => (zoom === undefined ? NO_CARDS : visible.nodes.filter((node) => node.form !== 'dot')),
    [visible.nodes, zoom],
  );
  const { width, height } = size;
  const centre = {
    x: (width / 2 - viewport.x) / viewport.k,
    y: (height / 2 - viewport.y) / viewport.k,
  };
  const highlightEnds = props.highlight?.ends;
  const groups = decoration?.groups;
  const frameIds = useMemo(
    () => (groups === undefined || groups.length === 0 ? NO_FRAMES : groups.map(({ id }) => id)),
    [groups],
  );
  const { cards: mounted, frames } = useMounted(
    cards,
    frameIds,
    centre,
    [props.focusedId, props.selectedId, props.hoveredId, highlightEnds?.from, highlightEnds?.to],
    props.motion !== undefined,
  );
  const waiting = useMemo(() => {
    if (mounted === undefined) {
      return undefined;
    }

    const ids = new Set<string>();
    for (const card of cards) {
      if (!mounted.has(card.id)) {
        ids.add(card.id);
      }
    }

    return ids;
  }, [mounted, cards]);
  return (
    <GraphMotionFrame motion={props.motion}>
      <Content
        scene={visible}
        decoration={decoration}
        zoom={zoom}
        reach={
          props.edgeHover === true && zoom !== undefined ? (2 * EDGE_SLOP) / viewport.k : undefined
        }
        waiting={waiting}
        frames={frames}
        highlight={props.highlight}
        selectedId={props.selectedId}
        selectedEdgeId={props.selectedEdgeId}
        focusedId={props.focusedId}
        focusedEdgeId={props.focusedEdgeId}
        hoveredId={props.hoveredId}
        hoveredEdgeId={props.hoveredEdgeId}
        nodeHover={props.nodeHover}
        edgeHover={props.edgeHover}
        labels={props.labels}
        edgeLabels={props.edgeLabels}
        sublabels={props.sublabels}
        detail={props.detail}
        time={props.time}
        onImageError={props.onImageError}
      />
    </GraphMotionFrame>
  );
}

/** Cull only on a settled pose or new scene, never on a hover, selection or animation frame. */
export const GraphSceneView = memo(View);
