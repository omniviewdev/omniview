import { memo } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { GraphSceneEdge, GraphSceneRing } from './engine';
import styles from './GraphShapes.module.css';
import { edgeWordVisible } from './hit';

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
  /** Draw the arrowhead. Default yes. */
  readonly showArrow?: boolean | undefined;
} & DataAttributes;

function line(edge: GraphSceneEdge): string {
  const start = `M${String(edge.x1)},${String(edge.y1)}`;
  return edge.cx === undefined || edge.cy === undefined ? `${start}L${String(edge.x2)},${String(edge.y2)}` : `${start}Q${String(edge.cx)},${String(edge.cy)} ${String(edge.x2)},${String(edge.y2)}`;
}

function Edge({ edge, selected = false, picked = false, hovered = false, focused = false, showArrow = true, ...rest }: GraphEdgeShapeProps) {
  const path = line(edge);
  return (
    <g
      {...dataAttributes(rest)}
      className={styles.edge}
      data-ov-id={edge.id}
      data-ov-state={edge.state}
      data-ov-mark={edge.mark}
      data-ov-strength={edge.weak ? 'weak' : undefined}
      data-ov-selected={selected ? 'true' : undefined}
      data-ov-picked={picked ? 'true' : undefined}
      data-ov-hovered={hovered ? 'true' : undefined}
      data-ov-focused={focused ? 'true' : undefined}
      data-ov-dimmed={edge.dimmed ? 'true' : undefined}
    >
      {focused ? <path className={styles.focusLine} d={path} /> : null}
      <path className={styles.line} d={path} />
      {edge.arrow === undefined || !showArrow ? null : <polygon className={styles.arrow} points={edge.arrow.map((point) => `${String(point.x)},${String(point.y)}`).join(' ')} />}
    </g>
  );
}

/**
 * One connection: a line from ring to ring with an arrowhead at its end, solid when it exists, dashed when it was removed or is weak, dotted when it was last seen before a gap, and dotted with no head when it is not shown
 * yet; thicker, in the colour of a comparison mark when it carries one; in the selection ink when it is the selected connection or touches the selected node. A weak connection that is also removed, last seen, not shown yet or marked
 * removed or changed keeps that line style, and its ink is the one any connection of that state and mark has. Drawn in the units of an svg scene. Its word is `GraphEdgeLabel`'s. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export const GraphEdgeShape = memo(Edge);

export type GraphEdgeLabelProps = {
  readonly edge: GraphSceneEdge;
  readonly selected?: boolean | undefined;
  readonly picked?: boolean | undefined;
  readonly hovered?: boolean | undefined;
} & DataAttributes;

function EdgeLabel({ edge, selected = false, picked = false, hovered = false, ...rest }: GraphEdgeLabelProps) {
  if (!edgeWordVisible(edge, selected, picked, hovered)) {
    return null;
  }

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
      {edge.label}
    </text>
  );
}

/** The word on a connection, centred where `labelAt` says and haloed in the canvas colour so that the line does not cut it. Drawn after every line, so that no line crosses a word. A word with no clear place is drawn only while its connection is hovered, selected or touches the selected node. Props are closed; `data-*` passes through. */
export const GraphEdgeLabel = memo(EdgeLabel);

export type GraphRingShapeProps = {
  readonly ring: GraphSceneRing;
} & DataAttributes;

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
