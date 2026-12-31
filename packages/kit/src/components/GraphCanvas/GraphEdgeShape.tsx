import { memo, useId, useMemo, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { STATUS_GLYPHS } from '../Status/roles';
import type { GraphSceneEdge, GraphSceneRing } from './engine';
import { GlyphPaths } from './GlyphPaths';
import sceneStyles from './GraphSceneView.module.css';
import styles from './GraphShapes.module.css';
import { edgeWordVisible } from './hit';
import { failingRole } from './lineTone';
import { pathData } from './path';
import { EDGE_LABEL_MAX_CHARS, truncateMiddle } from './geometry';
import { bundleLabel } from './scene';

export type GraphEdgeShapeProps = {
  readonly edge: GraphSceneEdge;
  /** The line touches the selected node: it takes the graph's selection ink. */
  readonly selected?: boolean | undefined;
  /** It is the selected connection: the graph's selection ink, thicker. */
  readonly picked?: boolean | undefined;
  /** The pointer is over it: thicker. */
  readonly hovered?: boolean | undefined;
  /** The keyboard is on it: a dashed ring along the line. */
  readonly focused?: boolean | undefined;
  /** The pointer or the keyboard is on one of its ends: a quiet line is drawn at full strength. */
  readonly endLit?: boolean | undefined;
  /** Draw the arrowhead. Default yes. */
  readonly showArrow?: boolean | undefined;
} & DataAttributes;

/**
 * The route is defined once, and drawn once: the line is a `use` of the path that the pointer hits, so it keeps the ink and the dashes of the line it is, while the pointer gets one continuous,
 * transparent stroke along the whole route, even across the gaps of a dashed line. The stroke's width is the scene's (`GraphSceneView` sets it for the camera's scale).
 */
function HitLine({
  id,
  path,
  children,
}: {
  readonly id: string;
  readonly path: string;
  /** What is drawn instead of the route as one line. */
  readonly children?: ReactNode;
}) {
  const route = useId();
  return (
    <>
      <g className={sceneStyles.edgeHit}>
        <path id={route} data-ov-graph-edge={id} d={path} />
      </g>
      {children ?? <use className={styles.line} data-ov-part="line" href={`#${route}`} />}
    </>
  );
}

function Edge({
  edge,
  selected = false,
  picked = false,
  hovered = false,
  focused = false,
  endLit = false,
  showArrow = true,
  ...rest
}: GraphEdgeShapeProps) {
  const path = useMemo(() => pathData(edge.path), [edge.path]);
  const arrow = useMemo(
    () =>
      showArrow
        ? edge.arrow?.map((point) => `${String(point.x)},${String(point.y)}`).join(' ')
        : undefined,
    [edge.arrow, showArrow],
  );
  const status = failingRole(edge);
  // A weak, marked, dimmed, failing or no longer present line keeps the look that says so.
  const quiet =
    edge.quiet === true &&
    !(selected || picked || hovered || focused || endLit || edge.weak || edge.dimmed) &&
    status === undefined &&
    edge.mark === undefined &&
    edge.state === 'present';
  // Only the tone gives way where lines of other tones run too: the ink of a mark, a failure or a selection is the whole line's.
  const { split } = edge.path;
  const parts =
    split !== undefined &&
    edge.tone !== undefined &&
    edge.mark === undefined &&
    status === undefined &&
    !(selected || picked) ? (
      <>
        <path
          className={styles.line}
          data-ov-part="line"
          d={pathData({ ...edge.path, points: split.own })}
        />
        <path
          className={`${styles.line} ${styles.shared}`}
          data-ov-part="shared-line"
          d={pathData({ ...edge.path, points: split.shared })}
        />
      </>
    ) : undefined;
  return (
    <g
      {...dataAttributes(rest)}
      className={status === undefined ? styles.edge : `${styles.edge} ${sceneStyles.statusEdge}`}
      data-ov-id={edge.id}
      data-ov-state={edge.state}
      data-ov-status={status}
      data-ov-mark={edge.mark}
      data-ov-spine={edge.spine === true ? 'true' : undefined}
      data-ov-strength={edge.weak ? 'weak' : undefined}
      data-ov-tone={edge.tone}
      data-ov-quiet={quiet ? 'true' : undefined}
      data-ov-equivalent={edge.equivalent === true ? 'true' : undefined}
      data-ov-selected={selected ? 'true' : undefined}
      data-ov-picked={picked ? 'true' : undefined}
      data-ov-hovered={hovered ? 'true' : undefined}
      data-ov-focused={focused ? 'true' : undefined}
      data-ov-dimmed={edge.dimmed ? 'true' : undefined}
    >
      {focused ? <path className={styles.focusLine} d={path} /> : null}
      {rest['data-ov-hit'] === 'true' ? (
        <HitLine id={edge.id} path={path}>
          {parts}
        </HitLine>
      ) : (
        (parts ?? <path className={styles.line} data-ov-part="line" d={path} />)
      )}
      {edge.equivalent === true ? <path className={styles.core} d={path} /> : null}
      {arrow === undefined ? null : (
        <polygon
          className={
            parts !== undefined && split?.head === true
              ? `${styles.arrow} ${styles.shared}`
              : styles.arrow
          }
          points={arrow}
        />
      )}
      {status === undefined ? null : (
        <g
          className={`${styles.glyph} ${sceneStyles.edgeBadge}`}
          data-ov-part="edge-status"
          data-ov-glyph={STATUS_GLYPHS[status]}
          transform={`translate(${String(edge.labelAt.x)} ${String(edge.labelAt.y)})`}
        >
          <circle className={styles.badgeBg} r={8} />
          <GlyphPaths name={STATUS_GLYPHS[status]} size={14} />
        </g>
      )}
    </g>
  );
}

/**
 * One connection: a routed path with an optional arrowhead, solid when it exists, dashed when it was removed or is weak, dotted when it was last seen before a gap, and dotted with no head when it is not shown
 * yet; thicker, in the colour of a comparison mark when it carries one; in the selection ink when it is the selected connection or touches the selected node. A weak connection that is also removed, last seen, not shown yet or marked
 * removed or changed keeps that line style. A present strong line with an error or attention status shows its glyph even when selection or a comparison takes the ink.
 * Drawn in the units of an svg scene. Its word is `GraphEdgeLabel`'s. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export const GraphEdgeShape = memo(Edge);

export type GraphEdgeLabelProps = {
  readonly edge: GraphSceneEdge;
  /** In rings, the connection touches the selected node. A flow highlights its lines without revealing their words. */
  readonly selected?: boolean | undefined;
  readonly picked?: boolean | undefined;
  readonly hovered?: boolean | undefined;
} & DataAttributes;

function EdgeLabel({
  edge,
  selected = false,
  picked = false,
  hovered = false,
  ...rest
}: GraphEdgeLabelProps) {
  const word = edgeWordVisible(edge, selected, picked, hovered)
    ? edge.label
    : bundleLabel(edge.path);
  if (word === undefined) {
    return null;
  }

  // Pointed at or chosen, it says what its ink means too.
  const said =
    (hovered || picked) && word === edge.label && edge.meaning !== undefined
      ? `${word} · ${truncateMiddle(edge.meaning, EDGE_LABEL_MAX_CHARS)}`
      : word;
  return (
    <text
      {...dataAttributes(rest)}
      className={styles.edgeLabel}
      x={edge.labelAt.x}
      y={edge.labelAt.y + 4}
      data-ov-id={edge.id}
      data-ov-selected={selected ? 'true' : undefined}
      data-ov-picked={picked ? 'true' : undefined}
      data-ov-hovered={hovered ? 'true' : undefined}
      data-ov-dimmed={edge.dimmed ? 'true' : undefined}
    >
      {said}
    </text>
  );
}

/** The word or bundle count on a connection, centred on `labelAt` and haloed so that no line cuts it. In flow, only a count is visible before the connection is hovered or selected. Props are closed; `data-*` passes through. */
export const GraphEdgeLabel = memo(EdgeLabel);

export type GraphRingShapeProps = { readonly ring: GraphSceneRing } & DataAttributes;

function Ring({ ring, ...rest }: GraphRingShapeProps) {
  return (
    <g {...dataAttributes(rest)} data-ov-step={ring.step}>
      <ellipse className={styles.ring} cx={ring.cx} cy={ring.cy} rx={ring.rx} ry={ring.ry} />
      {ring.label === '' ? null : (
        <text className={styles.ringLabel} x={ring.labelAt.x} y={ring.labelAt.y + 4}>
          {ring.label}
        </text>
      )}
    </g>
  );
}

/** One step round the centre: a dotted ellipse, with its label (the caller's words: "2 steps", "Owners above") at the gap between the nodes on it. Props are closed; `data-*` passes through. */
export const GraphRingShape = memo(Ring);
