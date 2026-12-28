import { memo, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { STATUS_GLYPHS } from '../Status/roles';
import type { GraphMark } from './types';
import type { GraphSceneNode } from './engine';
import {
  CENTRE_RING_RADIUS,
  badgeOffset,
  focusRadius,
  haloRadius,
  labelAnchor,
  markRadius,
  pillOffset,
  pillWidth,
} from './geometry';
import { GlyphPaths } from './GlyphPaths';
import paint from './GraphNodeShape.module.css';
import styles from './GraphShapes.module.css';
import { statusDescription } from './GraphStatus';
import { nodeStatus } from './status';
import { useProgressTarget } from './useProgressMotion';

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

const MARK_SIGNS: Readonly<Record<GraphMark, string>> = {
  added: SIGNS.plus,
  removed: SIGNS.minus,
  changed: SIGNS.notEqual,
};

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

function Picture({
  node,
  maskId,
  onImageError,
}: Pick<GraphNodeShapeProps, 'node' | 'maskId' | 'onImageError'>) {
  const { icon } = node;
  const { src } = icon;
  if (src !== undefined && icon.mode === 'mask' && maskId !== undefined) {
    // A mask cannot say that its image failed, so a hidden image of the same source does, and the glyph is drawn instead.
    return (
      <>
        <rect
          className={styles.glyph}
          data-ov-picture="mask"
          data-ov-tone={icon.tone}
          x={-8}
          y={-8}
          width={16}
          height={16}
          fill="currentColor"
          mask={`url(#${maskId})`}
        />
        <image
          crossOrigin="anonymous"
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
function ActivityChange({
  activity,
  radius,
}: {
  readonly activity: NonNullable<GraphSceneNode['activity']>;
  readonly radius: number;
}) {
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
function GraphNodeLabel({
  node,
  showSublabel,
}: {
  readonly node: GraphSceneNode;
  readonly showSublabel: boolean;
}) {
  const word =
    showSublabel && node.form === 'dot' && node.status !== undefined
      ? nodeStatus(node)?.label
      : undefined;
  const secondary = showSublabel && (word !== undefined || node.sublabel !== undefined);
  const anchor = labelAnchor(node.centre, node.labelSide, secondary, node.hiddenConnections);
  // Clip a live word to the original label allowance, never into a neighbouring dot.
  const half =
    word !== undefined && node.box !== undefined ? (node.box.x1 - node.box.x0) / 2 : undefined;
  const x = half === undefined ? 0 : anchor.anchor === 'start' ? anchor.x : -half;
  const line = secondary ? (
    <text
      className={`${styles.label} ${styles.sub}`}
      data-ov-anchor={anchor.anchor}
      x={anchor.x - x}
      y={half === undefined ? anchor.subY : 12}
    >
      {word === undefined ? null : <tspan data-ov-part="status-word">{word}</tspan>}
      {word !== undefined && node.sublabel !== undefined ? ' · ' : null}
      {node.sublabel}
    </text>
  ) : null;
  return (
    <>
      <text
        className={styles.label}
        data-ov-anchor={anchor.anchor}
        data-ov-strong={node.centre ? 'true' : undefined}
        x={anchor.x}
        y={anchor.y}
      >
        {node.label}
      </text>
      {half === undefined ? (
        line
      ) : (
        <svg
          x={x}
          y={anchor.subY - 12}
          width={anchor.anchor === 'middle' ? 2 * half : half - Math.abs(anchor.x)}
          height={16}
          overflow="hidden"
        >
          {line}
        </svg>
      )}
    </>
  );
}

/** A label without a reserved place may overlap another node. Paint it last without moving the animated body. */
export function ForegroundLabel({
  node,
  showSublabel,
}: {
  readonly node: GraphSceneNode;
  readonly showSublabel: boolean;
}) {
  return (
    <g
      className={styles.node}
      transform={`translate(${String(node.x)} ${String(node.y)})`}
      data-ov-state={node.state}
      data-ov-dimmed={node.dimmed ? 'true' : undefined}
    >
      <GraphNodeLabel node={node} showSublabel={showSublabel} />
    </g>
  );
}

/** The size of the glyph in a failure pip, the width of one digit of its count (as in the "+N" pill), the padding at its ends and the gap between the two. */
const PIP_GLYPH = 10;
const PIP_DIGIT = 7;
const PIP_PAD = 3;
const PIP_GAP = 2;

/** Opposite the side label, between the two corner badges. A count, not another verdict on this node, and the glyph of its role beside it: a colour is not what tells error from attention. */
function DotFailures({
  node,
  failures,
}: {
  readonly node: GraphSceneNode;
  readonly failures: NonNullable<GraphSceneNode['failures']>;
}) {
  const digits = PIP_DIGIT * String(failures.count).length;
  const natural = 2 * PIP_PAD + PIP_GLYPH + PIP_GAP + digits;
  const inset = node.radius - 6;
  const width =
    node.box === undefined ? natural : Math.min(natural, (node.box.x1 - node.box.x0) / 2 - inset);
  const x = (node.labelSide === 'left' ? 1 : -1) * (inset + width / 2);
  // A box that is narrower than the pip squeezes the count, never the glyph.
  const start = PIP_PAD - width / 2;
  const room = width - 2 * PIP_PAD - PIP_GLYPH - PIP_GAP;
  return (
    <g
      className={`${styles.glyph} ${paint.badge}`}
      data-ov-role={failures.role}
      data-ov-part="status-failures"
      data-ov-glyph={STATUS_GLYPHS[failures.role]}
      transform={`translate(${String(x)} 0)`}
    >
      <rect className={paint.pip} x={-width / 2} y={-7} width={width} height={14} rx={7} />
      <g transform={`translate(${String(start + PIP_GLYPH / 2)} 0)`}>
        <GlyphPaths name={STATUS_GLYPHS[failures.role]} size={PIP_GLYPH} />
      </g>
      <text
        className={styles.pillText}
        x={start + PIP_GLYPH + PIP_GAP + room / 2}
        y={0.5}
        textLength={room < digits ? Math.max(room, 4) : undefined}
        lengthAdjust="spacingAndGlyphs"
      >
        {String(failures.count)}
      </text>
    </g>
  );
}

function Shape({
  node,
  selected = false,
  focused = false,
  hovered = false,
  showLabel = true,
  showSublabel = true,
  showGlyph = true,
  bare = false,
  inGap = false,
  motion = 'auto',
  hatchId,
  maskId,
  onImageError,
  ...rest
}: GraphNodeShapeProps) {
  const { centre, activity } = node;
  const dot = node.form === 'dot' && node.state === 'present';
  const status = dot && node.status !== undefined ? nodeStatus(node) : undefined;
  const failures = dot ? node.failures : undefined;
  const role = status?.role;
  const description =
    status === undefined && failures === undefined
      ? undefined
      : statusDescription(status, undefined, failures);
  const moving = motion === 'auto' && node.state === 'present' && !inGap && !bare;
  // A flow's dot turns what is in progress only while the canvas animates (`useProgressMotion`); a ring's turns by itself (`moving`).
  const turns = node.state === 'present' && !inGap && !bare ? node.id : undefined;
  const arc = useProgressTarget(activity === 'progress' ? turns : undefined, 'self');
  const badgeTurn = useProgressTarget(role === 'progress' ? turns : undefined, 'self');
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
      data-ov-status={role}
      role={description === undefined ? undefined : 'img'}
      aria-label={
        description === undefined ? undefined : `${node.fullLabel ?? node.label}, ${description}`
      }
      data-ov-mark={node.mark}
      data-ov-centre={centre ? 'true' : undefined}
      data-ov-selected={selected ? 'true' : undefined}
      data-ov-focused={focused ? 'true' : undefined}
      data-ov-dimmed={node.dimmed ? 'true' : undefined}
    >
      {node.mark === undefined ? null : (
        <circle className={styles.markRing} r={markRadius(centre)} />
      )}
      {centre ? <circle className={styles.centreRing} r={CENTRE_RING_RADIUS} /> : null}
      {selected ? <circle className={styles.halo} r={haloRadius(centre)} /> : null}
      {focused ? <circle className={styles.focusRing} r={focusRadius(centre)} /> : null}
      <circle
        className={role === undefined ? styles.body : `${styles.body} ${paint.body}`}
        r={node.radius}
      />
      {role === 'progress' || role === 'attention' ? (
        <circle
          className={paint.edge}
          r={node.radius}
          pathLength={100}
          strokeDasharray="25 75"
          strokeDashoffset={-37.5}
        />
      ) : null}
      {moving && activity !== undefined ? (
        <ActivityChange key={node.id} activity={activity} radius={node.radius} />
      ) : null}
      {node.state === 'last-seen' ? (
        <circle className={styles.hatch} r={node.radius} fill={`url(#${hatchId})`} />
      ) : null}
      {bare || !showGlyph ? null : (
        <Picture node={node} maskId={maskId} onImageError={onImageError} />
      )}
      {activity === 'progress' ? (
        <circle
          ref={arc}
          className={styles.activityArc}
          data-ov-part="activity-arc"
          data-ov-spin={moving ? 'true' : undefined}
          r={node.radius - 2.5}
          pathLength={100}
          strokeDasharray="30 70"
          strokeDashoffset={-45}
        />
      ) : activity !== undefined ? (
        <g
          className={styles.glyph}
          data-ov-part="activity-badge"
          transform={`translate(${String(-corner.x)} ${String(-corner.y)})`}
        >
          <circle className={styles.badgeBg} r={7} />
          <GlyphPaths name={STATUS_GLYPHS[activity]} size={14} />
        </g>
      ) : null}
      {role === undefined || bare ? null : (
        // The glyph is drawn into the scene, as every glyph of a dot is: a nested icon takes the size of the page and not of the dot.
        <g
          className={`${styles.glyph} ${paint.badge}`}
          data-ov-role={role}
          data-ov-part="status"
          data-ov-glyph={STATUS_GLYPHS[role]}
          transform={`translate(${String(-corner.x)} ${String(corner.y)})`}
        >
          {/* The group inside turns. An animation of `transform` replaces the attribute that places the badge, and `composite: 'add'` over an attribute is not honoured by every engine. */}
          <g ref={badgeTurn}>
            <circle className={styles.badgeBg} r={7} />
            <GlyphPaths name={STATUS_GLYPHS[role]} size={12} />
          </g>
        </g>
      )}
      {failures === undefined || bare ? null : <DotFailures node={node} failures={failures} />}
      {badge === undefined ? null : (
        <g transform={`translate(${String(corner.x)} ${String(corner.y)})`}>
          <circle className={styles.badgeBg} r={9} />
          <circle
            className={styles.badge}
            data-ov-mark={badge === 'clock' ? undefined : badge.mark}
            r={7.5}
          />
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
        <g
          className={styles.pill}
          data-ov-hovered={hovered ? 'true' : undefined}
          transform={`translate(${String(pill.x)} ${String(pill.y)})`}
        >
          <rect
            className={styles.pillBg}
            x={-pillSize / 2}
            y={-8}
            width={pillSize}
            height={16}
            rx={8}
          />
          <text
            className={styles.pillText}
            x={0}
            y={0.5}
          >{`+${String(node.hiddenConnections)}`}</text>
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
