import { memo, useId, useMemo, type ReactElement } from 'react';
import type { GraphEngineFrame, GraphScene, GraphSceneGroup } from './engine';
import { GraphDefs } from './GraphDefs';
import { GraphEdgeLabel, GraphEdgeShape, GraphRingShape } from './GraphEdgeShape';
import { ForegroundLabel, GraphNodeShape } from './GraphNodeShape';
import { GraphSlotShape } from './GraphSlotShape';
import styles from './GraphSceneView.module.css';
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

type ContentProps = Omit<GraphSceneViewProps, 'viewport'> & {
  readonly hatchId: string;
  readonly masks: ReadonlyMap<string, string>;
};

/** The frame of a group: a rounded outline, dashed inside another, its label at its top-left; both in the group's hue when it has one. */
function GraphGroupShape({ group }: { readonly group: GraphSceneGroup }) {
  const { box } = group;
  return (
    <g className={styles.group} data-ov-part="group" data-ov-hue={group.hue} data-ov-nested={group.depth > 0 ? 'true' : undefined}>
      <rect className={styles.frame} x={box.x0} y={box.y0} width={box.x1 - box.x0} height={box.y1 - box.y0} rx={8} />
      <text className={styles.groupLabel} x={group.labelAt.x} y={group.labelAt.y}>
        {group.label}
        {group.sublabel === undefined ? null : <tspan className={styles.groupNote}>{`  ${group.sublabel}`}</tspan>}
      </text>
    </g>
  );
}

type EdgeLayersProps = Pick<ContentProps, 'highlight' | 'selectedId' | 'selectedEdgeId' | 'focusedEdgeId' | 'hoveredEdgeId' | 'edgeLabels' | 'detail'> & { readonly edges: GraphScene['edges'] };

/** The lines and their words need no reconciliation when only a node's paint changes. */
const EdgeLayers = memo(function EdgeLayers({ edges, highlight, selectedId, selectedEdgeId, focusedEdgeId, hoveredEdgeId, edgeLabels, detail }: EdgeLayersProps) {
  const lines: ReactElement[] = [];
  const words: ReactElement[] = [];
  for (const edge of edges) {
    const picked = edge.id === selectedEdgeId;
    const hovered = edge.id === hoveredEdgeId;
    const focused = edge.id === focusedEdgeId;
    const touches = highlight === undefined && (edge.from === selectedId || edge.to === selectedId);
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
        showArrow={detail}
      />,
    );

    // A bundle count is part of its line even when zoom hides the word.
    if ((edgeLabels && edge.label !== undefined) || (edge.path.count ?? 1) > 1) {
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

/** The shapes of the scene: rings, lines, the words on them, and the nodes. It does not depend on the viewport, so a pan or a zoom does not render it again. */
function SceneContent({ scene, highlight, selectedId, selectedEdgeId, focusedId, focusedEdgeId, hoveredId, hoveredEdgeId, labels, edgeLabels, sublabels, detail, time, onImageError, hatchId, masks }: ContentProps) {
  const raised: ReactElement[] = [];
  const limit = useMemo(() => progressLimit(scene.nodes, (node) => node), [scene.nodes]);
  // Moving a body between SVG groups remounts it, restarting the arc and dropping a concurrent verdict change.
  const bodies = scene.nodes.map((node, index) => {
    const muted = highlight !== undefined && !highlight.nodes.has(node.id) && node.id !== focusedId;
    const up = (node.centre && !muted) || node.id === selectedId || node.id === focusedId || node.id === hoveredId || node.id === highlight?.ends?.from || node.id === highlight?.ends?.to;
    if (up) {
      raised.push(<ForegroundLabel key={node.id} node={node} />);
    }

    return (
      <GraphNodeShape
        key={node.id}
        node={node}
        data-ov-muted={muted ? 'true' : undefined}
        selected={node.id === selectedId}
        focused={node.id === focusedId}
        hovered={node.id === hoveredId}
        showLabel={!up && labels === 'all' && node.labelled}
        showSublabel={sublabels}
        showGlyph={detail}
        inGap={time === 'gap'}
        motion={time === 'live' && (node.activity !== 'progress' || index <= limit) ? 'auto' : 'still'}
        hatchId={hatchId}
        maskId={node.icon.src === undefined ? undefined : masks.get(node.icon.src)}
        onImageError={onImageError}
      />
    );
  });

  return (
    <>
      {scene.groups === undefined ? null : (
        <g>
          {scene.groups.map((group) => (
            <GraphGroupShape key={group.id} group={group} />
          ))}
        </g>
      )}
      {scene.rings.length > 0 && <g>{scene.rings.map((ring) => <GraphRingShape key={ring.step} ring={ring} />)}</g>}
      <EdgeLayers edges={scene.edges} highlight={highlight} selectedId={selectedId} selectedEdgeId={selectedEdgeId} focusedEdgeId={focusedEdgeId} hoveredEdgeId={hoveredEdgeId} edgeLabels={edgeLabels} detail={detail} />
      {scene.slots.length > 0 && <g>{scene.slots.map((slot) => <GraphSlotShape key={slot.id} slot={slot} />)}</g>}
      <g>{bodies}</g>
      {raised.length > 0 && <g>{raised}</g>}
    </>
  );
}

const Content = memo(SceneContent);

function View({ scene, highlight, viewport, selectedId, selectedEdgeId, focusedId, focusedEdgeId, hoveredId, hoveredEdgeId, labels, edgeLabels, sublabels, detail, time, onImageError }: GraphSceneViewProps) {
  const base = useId().replaceAll(':', '');
  // One mask for each monochrome picture the scene draws, by its source.
  const masks = useMemo(() => {
    const byPicture = new Map<string, string>();
    for (const node of scene.nodes) {
      const { src } = node.icon;
      if (src !== undefined && node.icon.mode === 'mask' && !byPicture.has(src)) {
        byPicture.set(src, `${base}-mask-${String(byPicture.size)}`);
      }
    }

    return byPicture;
  }, [scene, base]);
  const maskList = useMemo(() => [...masks], [masks]);
  const hatchId = `${base}-hatch`;
  return (
    <svg className={styles.scene} data-ov-time={time} aria-hidden="true" focusable="false">
      <GraphDefs hatchId={hatchId} masks={maskList} />
      <g transform={`translate(${String(viewport.x)} ${String(viewport.y)}) scale(${String(viewport.k)})`}>
        <Content
          scene={scene}
          highlight={highlight}
          selectedId={selectedId}
          selectedEdgeId={selectedEdgeId}
          focusedId={focusedId}
          focusedEdgeId={focusedEdgeId}
          hoveredId={hoveredId}
          hoveredEdgeId={hoveredEdgeId}
          labels={labels}
          edgeLabels={edgeLabels}
          sublabels={sublabels}
          detail={detail}
          onImageError={onImageError}
          hatchId={hatchId}
          time={time}
          masks={masks}
        />
      </g>
    </svg>
  );
}

/** The baseline renderer draws the settled camera in SVG. The canvas moves its wrapper during gestures. */
export const GraphSceneView = memo(View);
