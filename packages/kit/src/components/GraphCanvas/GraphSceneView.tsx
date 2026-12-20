import { memo, useId, useMemo, type ReactElement } from 'react';
import type { GraphEngineFrame, GraphScene, GraphSceneGroup, GraphSize } from './engine';
import { FlowCard } from './FlowCard';
import { CHAR_WIDTH, truncateMiddle } from './geometry';
import { GraphDefs } from './GraphDefs';
import { GraphEdgeLabel, GraphEdgeShape, GraphRingShape } from './GraphEdgeShape';
import { ForegroundLabel, GraphNodeShape } from './GraphNodeShape';
import { GraphSlotShape } from './GraphSlotShape';
import styles from './GraphSceneView.module.css';
import { visibleScene, type GraphZoom } from './levels';
import { progressLimit } from './scene';

/** What the baseline draws from the frame an engine would be given, less what only an engine needs. */
export type GraphSceneViewProps = {
  readonly scene: GraphScene;
  /** Flow only. Highlight is paint state, never part of a scene or a route. */
  readonly highlight: {
    readonly nodes: ReadonlySet<string>;
    readonly lines: ReadonlySet<string>;
    readonly ends: { readonly from: string; readonly to: string } | undefined;
  } | undefined;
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
  readonly labels: GraphEngineFrame['labels'];
  readonly edgeLabels: boolean;
  /** The second line of a node is drawn (it thins out when the graph is far out, before anything else does). */
  readonly sublabels: boolean;
  /** The glyphs inside the nodes and the heads of the arrows are drawn. A large graph far out leaves them out (they would be a few pixels), and so draws about half the shapes; the nodes themselves are never left out. */
  readonly detail: boolean;
  readonly time: GraphEngineFrame['time'];
  readonly onImageError: (src: string) => void;
};

type ContentProps = Omit<GraphSceneViewProps, 'viewport' | 'size'>;

/** The frame of a group: a rounded outline, dashed inside another, its label at its top-left; both in the group's hue when it has one. */
const GraphGroupShape = memo(function GraphGroupShape({ group, overview }: { readonly group: GraphSceneGroup; readonly overview: boolean }) {
  const { box, labelAt } = group;
  // The overview title uses the 18px face instead of 12px, in the same fixed frame.
  const room = box.x1 - labelAt.x - (labelAt.x - box.x0);
  const label = overview ? truncateMiddle(group.label, Math.floor(room / (1.5 * CHAR_WIDTH))) : group.label;
  return (
    <g className={styles.group} data-ov-part="group" data-ov-hue={group.hue} data-ov-nested={group.depth > 0 ? 'true' : undefined}>
      <rect className={styles.frame} x={box.x0} y={box.y0} width={box.x1 - box.x0} height={box.y1 - box.y0} rx={8} />
      <text className={styles.groupLabel} x={labelAt.x} y={labelAt.y}>
        {label}
        {overview || group.sublabel === undefined ? null : <tspan className={styles.groupNote}>{`  ${group.sublabel}`}</tspan>}
      </text>
    </g>
  );
});

type EdgeLayersProps = Pick<ContentProps, 'highlight' | 'selectedId' | 'selectedEdgeId' | 'focusedEdgeId' | 'hoveredEdgeId' | 'edgeLabels' | 'detail' | 'zoom'> & { readonly edges: GraphScene['edges'] };

/** The lines and their words need no reconciliation when only a node's paint changes. */
const EdgeLayers = memo(function EdgeLayers({ edges, highlight, selectedId, selectedEdgeId, focusedEdgeId, hoveredEdgeId, edgeLabels, detail, zoom }: EdgeLayersProps) {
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
    lines.push(
      <GraphEdgeShape
        key={edge.id}
        edge={edge}
        selected={touches || (raised === true && !picked)}
        picked={picked}
        hovered={hovered}
        focused={focused}
        data-ov-muted={muted}
        showArrow={arrows}
      />,
    );

    // A flow only reveals the word of the line under the pointer or selected. Below full detail each bundle is just one line.
    const word = edgeLabels && edge.label !== undefined && (zoom === undefined || picked || hovered);
    if (readable && (word || (edge.path.count ?? 1) > 1)) {
      words.push(
        <GraphEdgeLabel
          key={edge.id}
          edge={edge}
          selected={edgeLabels && touches}
          picked={edgeLabels && picked}
          hovered={edgeLabels && hovered}
          data-ov-muted={muted}
        />,
      );
    }
  }

  return (
    <>
      <g>{lines}</g>
      {words.length > 0 && <g>{words}</g>}
    </>
  );
});

/** Both layers draw in graph units. Neither the settled camera nor a gesture belongs on the SVG. */
const Content = memo(function Content({ scene, highlight, selectedId, selectedEdgeId, focusedId, focusedEdgeId, hoveredId, hoveredEdgeId, labels, edgeLabels, sublabels, detail, time, onImageError, zoom }: ContentProps) {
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
        if ((node.form === undefined || node.form === 'dot') && src !== undefined && mode === 'mask' && !byPicture.has(src)) {
          byPicture.set(src, `${base}-mask-${String(byPicture.size)}`);
        }
      }
    }

    return byPicture;
  }, [scene.nodes, base, glyphs]);
  const maskList = useMemo(() => [...masks], [masks]);
  const limit = useMemo(() => progressLimit(scene.nodes, (node) => node), [scene.nodes]);
  const dots: ReactElement[] = [];
  const raised: ReactElement[] = [];
  const cards: ReactElement[] = [];
  for (const [index, node] of scene.nodes.entries()) {
    const selected = node.id === selectedId;
    const focused = node.id === focusedId;
    const hovered = node.id === hoveredId;
    const muted = highlight !== undefined && !highlight.nodes.has(node.id) && !focused;
    const motion = time === 'live' && !overview && (node.activity !== 'progress' || index <= limit) ? 'auto' : 'still';
    if (zoom !== undefined && node.form !== 'dot') {
      cards.push(
        <FlowCard
          key={node.id}
          node={node}
          zoom={zoom}
          selected={selected}
          focused={focused}
          hovered={hovered}
          muted={muted}
          inGap={time === 'gap'}
          motion={motion}
          onImageError={onImageError}
        />,
      );
      continue;
    }

    // Raise only the label: moving a body between SVG groups restarts its progress arc.
    const up = !overview && !muted && (node.centre || selected || focused || hovered || node.id === highlight?.ends?.from || node.id === highlight?.ends?.to);
    if (up) {
      raised.push(<ForegroundLabel key={node.id} node={node} showSublabel={zoom !== 'compact'} />);
    }

    dots.push(
      <GraphNodeShape
        key={node.id}
        node={node}
        data-ov-muted={muted ? 'true' : undefined}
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
      <svg className={styles.scene} data-ov-time={time} aria-hidden="true" focusable="false">
        <GraphDefs hatchId={hatchId} masks={maskList} />
        {scene.groups === undefined ? null : (
          <g>
            {scene.groups.map((group) => (
              <GraphGroupShape key={group.id} group={group} overview={overview} />
            ))}
          </g>
        )}
        {scene.rings.length > 0 && <g>{scene.rings.map((ring) => <GraphRingShape key={ring.step} ring={ring} />)}</g>}
        <EdgeLayers edges={scene.edges} highlight={highlight} selectedId={selectedId} selectedEdgeId={selectedEdgeId} focusedEdgeId={focusedEdgeId} hoveredEdgeId={hoveredEdgeId} edgeLabels={edgeLabels} detail={detail} zoom={zoom} />
        {scene.slots.length > 0 && !overview && <g>{scene.slots.map((slot) => <GraphSlotShape key={slot.id} slot={slot} />)}</g>}
        {dots.length > 0 && <g>{dots}</g>}
        {raised.length > 0 && <g>{raised}</g>}
      </svg>
      {cards}
    </>
  );
});

function View(props: GraphSceneViewProps) {
  const { scene, viewport, size, zoom } = props;
  const visible = useMemo(() => zoom === undefined ? scene : visibleScene(scene, viewport, size, zoom), [scene, viewport, size, zoom]);
  return (
    <Content
      scene={visible}
      zoom={zoom}
      highlight={props.highlight}
      selectedId={props.selectedId}
      selectedEdgeId={props.selectedEdgeId}
      focusedId={props.focusedId}
      focusedEdgeId={props.focusedEdgeId}
      hoveredId={props.hoveredId}
      hoveredEdgeId={props.hoveredEdgeId}
      labels={props.labels}
      edgeLabels={props.edgeLabels}
      sublabels={props.sublabels}
      detail={props.detail}
      time={props.time}
      onImageError={props.onImageError}
    />
  );
}

/** Cull only on a settled pose or new scene, never on a hover, selection or animation frame. */
export const GraphSceneView = memo(View);
