import { memo, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { STATUS_GLYPHS } from '../Status/roles';
import type { GraphMark } from './types';
import type { GraphSceneNode } from './engine';
import { CENTRE_RING_RADIUS, badgeOffset, focusRadius, haloRadius, labelAnchor, markRadius, pillOffset, pillWidth } from './geometry';
import { GlyphPaths } from './GlyphPaths';
import styles from './GraphShapes.module.css';

export type GraphNodeShapeProps = {
  /** The node, as the scene holds it. It is drawn at `node.x`, `node.y` of the svg it is in. */
  readonly node: GraphSceneNode;
  /** The selection halo: it is the selected node. */
  readonly selected?: boolean | undefined;
  /** The ring of the keyboard focus. */
  readonly focused?: boolean | undefined;
  /** The pointer is over it: its pill takes the accent. */
  readonly hovered?: boolean | undefined;
  /** Draw the label and the second line beside the node. Default yes. */
  readonly showLabel?: boolean | undefined;
  /** Draw the second line under the label. Default yes; a graph far out leaves it out first. */
  readonly showSublabel?: boolean | undefined;
  /** Draw the body and its badge only: no glyph, no label, no pill. A sample in a key. */
  readonly bare?: boolean | undefined;
  /** Draw the glyph or picture inside the body. Default yes. */
  readonly showGlyph?: boolean | undefined;
  /** The canvas shows a time inside a gap, and its frame says that nodes last seen are last seen: they are hatched and carry no clock. A badge of another state (removed, not observed) and the sign of a mark stay. Default no. */
  readonly inGap?: boolean | undefined;
  /** Activity on a present node moves by default. Use `still` for a past view. Key samples and nodes in a gap are always still. */
  readonly motion?: 'auto' | 'still' | undefined;
  /** The id of the hatch pattern that `GraphDefs` defines in the same svg: a node last seen before a gap is hatched with it. */
  readonly hatchId: string;
  /** The id of the mask that `GraphDefs` defines for this node's picture, when it is a monochrome one (`icon.mode` is `mask`). Without it the picture is drawn as it is. */
  readonly maskId?: string | undefined;
  /** The node's picture could not be loaded; the part draws the glyph instead from then on. */
  readonly onImageError?: ((src: string) => void) | undefined;
} & DataAttributes;

/** The signs of the badges, as stroked paths 8 units across so that no font is needed: plus, minus, not equal, and a question mark. */
const SIGNS = {
  plus: 'M-3 0H3M0 -3V3',
  minus: 'M-3 0H3',
  notEqual: 'M-3 -1.9H3M-3 1.9H3M-1.8 3.7L1.8 -3.7',
  question: 'M-2.4 -1.5C-2.4 -3.7 2.4 -3.7 2.4 -1.2C2.4 0.4 0 0.7 0 2.1M0 4H0.01',
} as const;

const MARK_SIGNS: Readonly<Record<GraphMark, string>> = { added: SIGNS.plus, removed: SIGNS.minus, changed: SIGNS.notEqual };

type Badge = { readonly mark: GraphMark | undefined; readonly sign: string };

/**
 * What the badge in the upper right says: the sign of a comparison mark, else that the node is removed (a minus), last seen before a gap (the clock) or not observed (a question mark). Nothing for the rest. In a gap (`inGap`) every
 * node that stands is last seen, and the frame of the canvas says so once: the clock would be on all of them and say nothing, so a node last seen has none; a node whose state differs from the others (removed, not observed) keeps its badge.
 */
function badgeOf(node: GraphSceneNode, inGap: boolean): Badge | 'clock' | undefined {
  if (node.mark !== undefined) {
    return { mark: node.mark, sign: MARK_SIGNS[node.mark] };
  }

  if (node.state === 'removed') {
    return { mark: undefined, sign: SIGNS.minus };
  }

  if (node.state === 'unknown') {
    return { mark: undefined, sign: SIGNS.question };
  }

  return node.state === 'last-seen' && !inGap ? 'clock' : undefined;
}

function Picture({ node, maskId, onImageError }: Pick<GraphNodeShapeProps, 'node' | 'maskId' | 'onImageError'>) {
  const { icon } = node;
  const { src } = icon;
  if (src !== undefined && icon.mode === 'mask' && maskId !== undefined) {
    // A mask cannot say that its image failed, so a hidden image of the same source does, and the glyph is drawn instead.
    return (
      <>
        <rect className={styles.glyph} data-ov-picture="mask" data-ov-tone={icon.tone} x={-8} y={-8} width={16} height={16} fill="currentColor" mask={`url(#${maskId})`} />
        <image
          href={src}
          width={1}
          height={1}
          opacity={0}
          onError={() => {
            onImageError?.(src);
          }}
        />
      </>
    );
  }

  if (src !== undefined) {
    return (
      <image
        data-ov-picture="image"
        href={src}
        x={-8}
        y={-8}
        width={16}
        height={16}
        preserveAspectRatio="xMidYMid meet"
        onError={() => {
          onImageError?.(src);
        }}
      />
    );
  }

  return (
    <g className={styles.glyph} data-ov-glyph={icon.glyph} data-ov-tone={icon.tone}>
      <GlyphPaths name={icon.glyph} size={16} />
    </g>
  );
}

/** Compare only consecutive live observations of this node. A new node, a restored live view and a layout refresh all start without a flash. */
function ActivityChange({ activity, radius }: { readonly activity: NonNullable<GraphSceneNode['activity']>; readonly radius: number }) {
  const [seen, setSeen] = useState({ activity, changed: false });
  if (activity !== seen.activity) {
    setSeen({ activity, changed: true });
  }

  return seen.changed ? (
    <circle
      key={activity}
      className={styles.activityChange}
      data-ov-part="activity-change"
      r={radius - 1}
      onAnimationEnd={() => {
        setSeen({ activity, changed: false });
      }}
    />
  ) : null;
}

/** Shared by the drawing primitive and the canvas's foreground labels. */
function GraphNodeLabel({ node, showSublabel }: { readonly node: GraphSceneNode; readonly showSublabel: boolean }) {
  const anchor = labelAnchor(node.centre, node.labelSide, node.sublabel !== undefined && showSublabel, node.hiddenConnections);
  return (
    <>
      <text className={styles.label} data-ov-anchor={anchor.anchor} data-ov-strong={node.centre ? 'true' : undefined} x={anchor.x} y={anchor.y}>
        {node.label}
      </text>
      {node.sublabel === undefined || !showSublabel ? null : (
        <text className={`${styles.label} ${styles.sub}`} data-ov-anchor={anchor.anchor} x={anchor.x} y={anchor.subY}>
          {node.sublabel}
        </text>
      )}
    </>
  );
}

/** A label without a reserved place may overlap another node. Paint it last without moving the animated body. */
export function ForegroundLabel({ node, showSublabel }: { readonly node: GraphSceneNode; readonly showSublabel: boolean }) {
  return (
    <g className={styles.node} transform={`translate(${String(node.x)} ${String(node.y)})`} data-ov-state={node.state} data-ov-dimmed={node.dimmed ? 'true' : undefined}>
      <GraphNodeLabel node={node} showSublabel={showSublabel} />
    </g>
  );
}

function Shape({ node, selected = false, focused = false, hovered = false, showLabel = true, showSublabel = true, showGlyph = true, bare = false, inGap = false, motion = 'auto', hatchId, maskId, onImageError, ...rest }: GraphNodeShapeProps) {
  const { centre, activity } = node;
  const moving = motion === 'auto' && node.state === 'present' && !inGap && !bare;
  const badge = badgeOf(node, inGap);
  const corner = badgeOffset(centre);
  const pill = pillOffset(centre);
  const pillSize = pillWidth(node.hiddenConnections);
  return (
    <g
      {...dataAttributes(rest)}
      className={styles.node}
      transform={`translate(${String(node.x)} ${String(node.y)})`}
      data-ov-id={node.id}
      data-ov-form={node.form}
      data-ov-hue={node.hue}
      data-ov-state={node.state}
      data-ov-activity={activity}
      data-ov-mark={node.mark}
      data-ov-centre={centre ? 'true' : undefined}
      data-ov-selected={selected ? 'true' : undefined}
      data-ov-focused={focused ? 'true' : undefined}
      data-ov-dimmed={node.dimmed ? 'true' : undefined}
    >
      {node.mark === undefined ? null : <circle className={styles.markRing} r={markRadius(centre)} />}
      {centre ? <circle className={styles.centreRing} r={CENTRE_RING_RADIUS} /> : null}
      {selected ? <circle className={styles.halo} r={haloRadius(centre)} /> : null}
      {focused ? <circle className={styles.focusRing} r={focusRadius(centre)} /> : null}
      <circle className={styles.body} r={node.radius} />
      {moving && activity !== undefined ? <ActivityChange key={node.id} activity={activity} radius={node.radius} /> : null}
      {node.state === 'last-seen' ? <circle className={styles.hatch} r={node.radius} fill={`url(#${hatchId})`} /> : null}
      {bare || !showGlyph ? null : <Picture node={node} maskId={maskId} onImageError={onImageError} />}
      {activity === 'progress' ? (
        <circle className={styles.activityArc} data-ov-part="activity-arc" data-ov-spin={moving ? 'true' : undefined} r={node.radius - 2.5} pathLength={100} strokeDasharray="30 70" strokeDashoffset={-45} />
      ) : activity !== undefined ? (
        <g className={styles.glyph} data-ov-part="activity-badge" transform={`translate(${String(-corner.x)} ${String(-corner.y)})`}>
          <circle className={styles.badgeBg} r={7} />
          <GlyphPaths name={STATUS_GLYPHS[activity]} size={14} />
        </g>
      ) : null}
      {badge === undefined ? null : (
        <g transform={`translate(${String(corner.x)} ${String(corner.y)})`}>
          <circle className={styles.badgeBg} r={9} />
          <circle className={styles.badge} data-ov-mark={badge === 'clock' ? undefined : badge.mark} r={7.5} />
          {badge === 'clock' ? (
            <g className={styles.badgeGlyph}>
              <GlyphPaths name="clock" size={10} />
            </g>
          ) : (
            <path className={styles.sign} data-ov-mark={badge.mark} d={badge.sign} />
          )}
        </g>
      )}
      {showLabel && !bare ? <GraphNodeLabel node={node} showSublabel={showSublabel} /> : null}
      {node.hiddenConnections > 0 && !bare ? (
        <g className={styles.pill} data-ov-hovered={hovered ? 'true' : undefined} transform={`translate(${String(pill.x)} ${String(pill.y)})`}>
          <rect className={styles.pillBg} x={-pillSize / 2} y={-8} width={pillSize} height={16} rx={8} />
          <text className={styles.pillText} x={0} y={0.5}>{`+${String(node.hiddenConnections)}`}</text>
        </g>
      ) : null}
    </g>
  );
}

/**
 * One node, in the units of an svg scene: a body in the tint of its kind with a ring in the kind's hue and its glyph (or its resolved picture) inside; the centre's double ring; the selection's
 * halo; the keyboard focus ring; a comparison mark's ring and its sign in the corner; the clock, minus or question mark of a node last seen, removed or not observed; its label and second line; and the "+N" pill of
 * what is left out. The state is a ring style (solid, dashed, hatched, dotted), a badge and, in the list and the screen reader, a word: never a colour alone. It takes no pointer: the canvas tests by geometry. Props are closed:
 * no `className`, no `style`; `data-*` passes through to the node's group.
 */
export const GraphNodeShape = memo(Shape);
