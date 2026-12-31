import {
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
  type RefObject,
} from 'react';
import { flushSync } from 'react-dom';
import { dataAttributes } from '../../shared/dataAttributes';
import { usePendingVisible } from '../../shared/pending';
import { Button } from '../Button';
import { Chip } from '../Chip';
import { countText } from '../Count/Count';
import { EmptyState } from '../EmptyState';
import { Notice } from '../Notice';
import { ProgressBar } from '../ProgressBar';
import { RovingGroup } from '../RovingGroup';
import { BoundaryPicker } from './BoundaryPicker';
import {
  buildRows,
  describeConnection,
  describeRow,
  kindLabel,
  type GraphRow,
  type RowDecoration,
} from './describe';
import { useDrawing, type Drawing } from './drawing';
import type { GraphEngineFrame, GraphPoint, GraphRect, GraphSize } from './engine';
import { EngineSurface } from './EngineSurface';
import { useDecoratedScene, useFrameDecoration } from './frameDecoration';
import { LABELLED_NODE_LIMIT, overlaps } from './geometry';
import styles from './GraphCanvas.module.css';
import { GraphToolbar } from './GraphControls';
import { GraphHover } from './GraphHover';
import { lineEntries, lineTone } from './lineTone';
import { GraphKey, LineKey } from './GraphKey';
import { GraphList } from './GraphList';
import { GraphSceneView } from './GraphSceneView';
import { buildHitIndex, type GraphTarget } from './hit';
import type { FlowOptions, GraphLayout, PlacedEdge, PlacedNode } from './layout';
import { layoutEngine } from './layoutClient';
import { graphZoom, type GraphZoom } from './levels';
import { buildModel, type GraphModel } from './model';
import { placementFrames, type MotionScene } from './motion';
import { reducedMotion, useGraphMotionAllowed } from './motionGate';
import { neighboursOf, nodeInDirection, stepThrough, type GraphDirection } from './navigation';
import { newPatience, patientSetter, type Patience } from './patientSetter';
import { flowRows, graphRows } from './rows';
import {
  DRAW_LIMIT,
  EDGE_LIMIT,
  isOverloaded,
  NODE_LIMIT,
  orderedGroups,
  type ShapedGraph,
  closeOpening,
  type GraphOpening,
} from './shape';
import { nodeStatus, type GraphStatus } from './status';
import type {
  CanvasEdge,
  GraphCanvasProps,
  GraphGroup,
  GraphLegendEntry,
  GraphReductions,
  GraphView,
  GraphViewport,
} from './types';
import { useChipCadence } from './useChipCadence';
import { useGraphMotion } from './useGraphMotion';
import { ProgressMotionContext, useProgressMotion } from './useProgressMotion';
import { useVisibleNodes } from './useVisibleNodes';
import {
  cameraTransform,
  fitContent,
  flowPreview,
  panBy,
  readableStart,
  revealBox,
  sameViewport,
  toScreen,
  toWorld,
  wheelFactor,
  zoomAt,
} from './viewport';
import { WaitingView, waitingCounts, type Waiting } from './WaitingView';
import { statusRoleLabel, WORDS, wordsFor } from './words';

type ReadyProps = Extract<GraphCanvasProps, { readonly state: 'ready' }>;

const IDENTITY: GraphViewport = { x: 0, y: 0, k: 1 };
/** How far a Shift+arrow pans, in pixels of the screen. */
const PAN_STEP = 64;
/** What one zoom command multiplies the scale by. */
const ZOOM_STEP = 1.25;
/** The room kept round a node the keyboard moved to, so that its label is in view too. */
const REVEAL_MARGIN = 48;
/** An inspector's width, and the room for both layout and direction tools with their words. */
const COMPACT_WIDTH = 420;
const FULL_TOOLS_WIDTH = 580;
const BOUNDARY_TOOL_WIDTH = 112;
/** Under this scale a label is smaller than 6 px: only the emphasised ones are drawn. */
const LABEL_MIN_SCALE = 0.5;
/** Under these scales the words on the lines, and the second lines of the nodes, thin out: they are the first detail to go, and no node ever does. */
const EDGE_LABEL_MIN_SCALE = 0.6;
const SUBLABEL_MIN_SCALE = 0.75;
/** Under this scale a large graph leaves out the glyphs in its nodes and the heads of its arrows. */
const DETAIL_MIN_SCALE = 0.4;
/** The fit tool is offered when the picture has drifted from a whole layout: when more than this many nodes, and more than a quarter of them, were put in place one at a time or have left since it was made. */
const DRIFT_FLOOR = 12;
const DRIFT_SHARE = 4;
/** A wheel has no end: the viewport is reported once it has been still this long (ms). */
const WHEEL_SETTLE = 150;
/** A press that moves less than this many pixels is a click, not a pan. */
const DRAG_THRESHOLD = 4;
const GLIDE_MS = 180;
/** The measures of the open key, as it is drawn: the room beside its sample, a line for each entry, and the title and the button under it. They say whether it would cover the graph. */
const KEY_ROOM = 26 + 4 + 8 + 12 + 8;
const KEY_CHAR = 6.8;
const KEY_ENTRY = 22;
const KEY_FRAME = 8 + 20 + 8 + 4 + 28;
const CORNER = 8;

const ARROWS: Readonly<Record<string, GraphDirection>> = {
  ArrowUp: 'up',
  ArrowDown: 'down',
  ArrowLeft: 'left',
  ArrowRight: 'right',
};

type Gesture =
  | {
      readonly kind: 'pan';
      readonly pointerId: number;
      readonly from: GraphPoint;
      readonly start: GraphViewport;
      moved: boolean;
      readonly target: GraphTarget | undefined;
      readonly bundle: readonly string[] | undefined;
    }
  | {
      readonly kind: 'pinch';
      readonly start: GraphViewport;
      readonly distance: number;
      readonly middle: GraphPoint;
    };

/** The list focuses an exact original. The drawing can focus a line shared by several originals. */
type EdgeFocus = { readonly id: string; readonly target: 'original' | 'line' };

/** The WebKit touchpad pinch, which no standard event reports. */
type PinchEvent = Event & {
  readonly scale: number;
  readonly clientX: number;
  readonly clientY: number;
};

const focusVisible = (element: Element): boolean => {
  try {
    return element.matches(':focus-visible');
  } catch {
    return true;
  }
};

/** Whether two hover targets are the same thing (the compiler does not lower an optional chain at the end of the left side of `&&`, so the comparison is here). */
const sameTarget = (a: GraphTarget | undefined, b: GraphTarget | undefined): boolean =>
  a?.id === b?.id && a?.kind === b?.kind;

type GlideStep = (next: GraphViewport, phase: 'frame' | 'arrived' | 'settle') => void;

/** Paint in the frame that owns each pose, including the last. Commit the new membership and
 * detail outside the frame, and report the pose with that commit. An interruption cancels both pending jobs. */
function glideBetween(from: GraphViewport, to: GraphViewport, apply: GlideStep): () => void {
  let frame: number | undefined;
  let finish: number | undefined;
  let began: number | undefined;
  const step = (now: number) => {
    if (frame === undefined) {
      return;
    }

    began ??= now;
    const progress = Math.min(1, (now - began) / GLIDE_MS);
    if (progress === 1) {
      frame = undefined;
      finish = window.setTimeout(() => {
        apply(to, 'settle');
      }, 0);
      apply(to, 'arrived');
      return;
    }

    const eased = 1 - (1 - progress) ** 3;
    frame = requestAnimationFrame(step);
    apply(
      {
        x: from.x + (to.x - from.x) * eased,
        y: from.y + (to.y - from.y) * eased,
        k: from.k + (to.k - from.k) * eased,
      },
      'frame',
    );
  };

  frame = requestAnimationFrame(step);
  return () => {
    window.clearTimeout(finish);
    if (frame !== undefined) {
      cancelAnimationFrame(frame);
      frame = undefined;
    }
  };
}

/**
 * The overview's blocks and marks keep their size on screen. Their scale is an attribute of the camera, in steps of a ratio of 1.25 (`FlowCard.module.css`), so that a gesture or a controlled camera restyles the cards only
 * when the scale has moved by a step, and no React commit is made for it.
 */
function paintScale(camera: HTMLDivElement, k: number) {
  const step = String(Math.round(Math.log(k) / Math.log(1.25)));
  if (camera.dataset.ovZoom === 'overview' && camera.dataset.ovScale !== step) {
    camera.dataset.ovScale = step;
  }
}

/** A zoom-out can hide already mounted ring detail immediately. React changes membership only at rest. */
function ringPreview(camera: HTMLDivElement, scale: number | undefined, crowded: boolean) {
  const show = scale ?? Infinity;
  const flags = camera.dataset;
  if (show < EDGE_LABEL_MIN_SCALE) {
    flags.ovHideEdgeLabels ??= 'true';
  } else {
    delete flags.ovHideEdgeLabels;
  }

  if (show < SUBLABEL_MIN_SCALE) {
    flags.ovHideSublabels ??= 'true';
  } else {
    delete flags.ovHideSublabels;
  }

  if (show < LABEL_MIN_SCALE) {
    flags.ovHideNodeLabels ??= 'true';
  } else {
    delete flags.ovHideNodeLabels;
  }

  if (crowded && show < DETAIL_MIN_SCALE) {
    flags.ovHideGlyphs ??= 'true';
  } else {
    delete flags.ovHideGlyphs;
  }
}

/** The corner the open key takes, in the box of the canvas. */
function keyRect(entries: readonly GraphLegendEntry[], size: GraphSize): GraphRect {
  const longest = entries.reduce((most, entry) => Math.max(most, entry.label.length), 0);
  const height = KEY_FRAME + entries.length * KEY_ENTRY;
  return {
    x0: CORNER,
    y0: size.height - CORNER - height,
    x1: CORNER + KEY_ROOM + Math.ceil(longest * KEY_CHAR),
    y1: size.height - CORNER,
  };
}

/** Whether the key in `rect` would cover a node, or its label, of the graph drawn at `viewport`. */
function keyCovers(
  nodes: readonly PlacedNode[],
  viewport: GraphViewport,
  rect: GraphRect,
): boolean {
  return nodes.some((node) => {
    const from = toScreen(viewport, { x: node.box.x0, y: node.box.y0 });
    const to = toScreen(viewport, { x: node.box.x1, y: node.box.y1 });
    return from.x < rect.x1 && to.x > rect.x0 && from.y < rect.y1 && to.y > rect.y0;
  });
}

function LoadingBody({ label }: { readonly label: string }) {
  const shapes = usePendingVisible(true);
  return (
    <div className={styles.loading} role="group" aria-label={label} aria-busy="true">
      <div className={styles.bar}>
        <ProgressBar label={WORDS.loading} value="indeterminate" />
      </div>
      {shapes ? (
        <svg
          className={styles.skeleton}
          viewBox="0 0 320 200"
          preserveAspectRatio="xMidYMid meet"
          aria-hidden="true"
          focusable="false"
        >
          <path
            className={styles.ghostLine}
            d="M160 100L96 56M160 100L236 62M160 100L110 150M160 100L226 146"
          />
          <circle className={styles.ghostNode} cx={160} cy={100} r={19} />
          <circle className={styles.ghostNode} cx={96} cy={56} r={15} />
          <circle className={styles.ghostNode} cx={236} cy={62} r={15} />
          <circle className={styles.ghostNode} cx={110} cy={150} r={15} />
          <circle className={styles.ghostNode} cx={226} cy={146} r={15} />
        </svg>
      ) : null}
    </div>
  );
}

/** Only keyboard travel and focus need the spoken rows in graph view. Build the index on the first such event for this observation, not on each live update. */
function keyboardRows(
  model: GraphModel,
  layout: GraphLayout,
  kinds: ReadyProps['kinds'],
  slots: ReadyProps['slots'],
  decoration: RowDecoration | undefined,
  paint: GraphStatus | undefined,
) {
  let index: ReadonlyMap<string, GraphRow> | undefined;
  return (id: string) => {
    if (index === undefined) {
      // Loops are not neighbours, but C must visit their lines exactly once.
      let outgoing: Map<string, readonly CanvasEdge[]> | undefined;
      for (const edge of model.edges) {
        if (edge.from === edge.to) {
          outgoing ??= new Map(model.outgoing);
          outgoing.set(edge.from, [...(outgoing.get(edge.from) ?? []), edge]);
        }
      }

      const spoken = outgoing === undefined ? model : { ...model, outgoing };
      index = new Map(
        buildRows(spoken, layout, kinds, slots, undefined, decoration, paint).map(
          (row) => [row.node.id, row] as const,
        ),
      );
    }

    return index.get(id);
  };
}

function dockOwner(shaped: ShapedGraph | undefined, id: string): string | undefined {
  const owner = shaped?.holder.get(id);
  return owner !== undefined && shaped?.docked.get(owner)?.includes(id) ? owner : undefined;
}

/** Index only the originals that need projecting. Keyboard travel never searches the other bundles. */
function bundleLines(shaped: ShapedGraph | undefined): ReadonlyMap<string, string> | undefined {
  if (shaped === undefined || shaped.reductions.merged === 0) {
    return undefined;
  }

  const index = new Map<string, string>();
  for (const [line, originals] of shaped.bundles) {
    for (const id of originals) {
      if (id !== line) {
        index.set(id, line);
      }
    }
  }

  return index;
}

// A named centre can be in the middle of a spine, not just at its root. Walk both ways,
// once per topology, to trace a shortest path through cycles and multiple parents.
function pathsToCentre(
  model: GraphModel,
  spine: FlowOptions['spine'],
  visible: GraphLayout['byId'],
) {
  const centre = model.centre?.id;
  if (centre === undefined || !visible.has(centre)) {
    return undefined;
  }

  const queue = [centre];
  const toward = new Map<string, CanvasEdge>();
  for (const id of queue) {
    for (const adjacent of [model.outgoing.get(id), model.incoming.get(id)]) {
      if (adjacent === undefined) {
        continue;
      }

      for (const edge of adjacent) {
        const next = edge.from === id ? edge.to : edge.from;
        const role = edge.role ?? 'reference';
        if (
          next !== centre &&
          !toward.has(next) &&
          visible.has(next) &&
          (spine?.includes(role) ?? (role === 'flow' || role === 'hierarchy'))
        ) {
          toward.set(next, edge);
          queue.push(next);
        }
      }
    }
  }

  return toward;
}

function flowHighlight(
  model: GraphModel,
  toward: ReadonlyMap<string, CanvasEdge> | undefined,
  active: string | undefined,
  picked: string | undefined,
  visible: GraphLayout['byId'],
) {
  if (active === undefined && picked === undefined) {
    return undefined;
  }

  const nodes = new Set<string>();
  const lines = new Set<string>();
  let ends: CanvasEdge | undefined;
  if (active !== undefined && model.byId.has(active)) {
    nodes.add(active);
    let at = active;
    for (let edge = toward?.get(at); edge !== undefined; edge = toward?.get(at)) {
      lines.add(edge.id);
      at = edge.from === at ? edge.to : edge.from;
      nodes.add(at);
    }
  }

  for (const edge of model.edges) {
    if (!visible.has(edge.from) || !visible.has(edge.to)) {
      continue;
    }

    if (edge.id === picked) {
      ends = edge;
    } else if (edge.from !== active && edge.to !== active) {
      continue;
    }

    lines.add(edge.id);
    nodes.add(edge.from);
    nodes.add(edge.to);
  }

  return nodes.size === 0 ? undefined : { nodes, lines, ends };
}

function listReason({ nodes, edges, nouns }: ReadyProps, shaped: ShapedGraph | undefined): string {
  const describe = (count: number, noun: string, limit: number) =>
    `Showing the list instead of the graph: ${countText(count)} ${noun} exceed the drawing limit of ${countText(limit)}.`;
  if (nodes.length > NODE_LIMIT) {
    return describe(nodes.length, nouns.node.plural, NODE_LIMIT);
  }

  if (edges.length > EDGE_LIMIT) {
    return describe(edges.length, nouns.edge.plural, EDGE_LIMIT);
  }

  return describe(shaped!.nodes.length, nouns.node.plural, DRAW_LIMIT);
}

/** A live change can replace the focused picture with a page of originals or restore the full list. */
function focusListItem(
  list: HTMLDivElement | null,
  nodeId: string | undefined,
  edgeId: string | undefined,
): void {
  const body = list?.querySelector('tbody');
  if (!body) {
    return;
  }

  let target = body.querySelector<HTMLButtonElement>('button[aria-pressed="true"]');
  if (target === null && edgeId !== undefined) {
    for (const item of body.querySelectorAll<HTMLElement>('li[data-ov-edge]')) {
      if (item.dataset.ovEdge === edgeId) {
        target = item.querySelector('button');
        break;
      }
    }
  }

  if (target === null && nodeId !== undefined) {
    for (const row of body.rows) {
      if (row.dataset.ovId === nodeId) {
        target = row.querySelector('button');
        break;
      }
    }
  }

  (target ?? body.querySelector('button'))?.focus();
}

// A bundle's representative can change without changing its choices. A different set of
// originals, however, is not the line the person pressed or the chooser they opened.
function matchingBundle(
  shaped: ShapedGraph | undefined,
  aliases: ReadonlyMap<string, string> | undefined,
  members: readonly string[] | undefined,
): string | undefined {
  if (shaped === undefined || members === undefined) {
    return undefined;
  }

  const first = members.at(0)!;
  const line = aliases?.get(first) ?? first;
  const current = shaped.bundles.get(line);
  return current?.length === members.length && current.every((id, index) => id === members[index])
    ? line
    : undefined;
}

// An owner with docked leaves is still a real, selectable node. Only a stack or summary opens in place.
function foldMembers(shaped: ShapedGraph | undefined, id: string): readonly string[] | undefined {
  return shaped === undefined || shaped.docked.has(id) ? undefined : shaped.members.get(id);
}

// Keep the original focus while it is waiting. Travel from the nearest drawn ancestor in the meantime.
function placedAncestor(id: string | undefined, layout: GraphLayout): string | undefined {
  let at = id;
  while (at !== undefined && !layout.byId.has(at)) {
    at = layout.flow?.parent.get(at);
  }

  return at;
}

// Follow the previous layout's parent, even when the chosen spine ran against a cycle.
// When that parent was a fold, remember the original endpoint, never the temporary card id.
function survivingParent(
  id: string,
  before: Drawing,
  shaped: ShapedGraph,
  layout: GraphLayout,
): string | undefined {
  const prior = before.projection?.shaped;
  const owner = dockOwner(prior, id);
  if (owner !== undefined && layout.byId.has(shaped.holder.get(owner) ?? owner)) {
    return owner;
  }

  const parents = before.layout.flow?.parent;
  const drawn = parents?.get(id);
  const priorHolder = prior?.holder;
  if (
    drawn !== undefined &&
    (priorHolder?.size ?? 0) === 0 &&
    layout.byId.has(shaped.holder.get(drawn) ?? drawn)
  ) {
    return drawn;
  }

  let parent: CanvasEdge | undefined;
  let priority = -1;
  for (const edge of before.projection?.input.edges ?? before.graph.edges) {
    const other = edge.to === id ? edge.from : edge.from === id ? edge.to : undefined;
    if (other === undefined || other === id) {
      continue;
    }

    const role = edge.role ?? 'reference';
    const onSpine = before.flow.spine?.includes(role) ?? (role === 'hierarchy' || role === 'flow');
    if (!onSpine || !layout.byId.has(shaped.holder.get(other) ?? other)) {
      continue;
    }

    // A hidden original can lack a drawn parent altogether. Fall back to incoming spine lines,
    // preferring hierarchy and breaking ties by edge id, independent of the input order.
    const chosen = (priorHolder?.get(other) ?? other) === drawn;
    if (!chosen && (edge.to !== id || edge.directed === false)) {
      continue;
    }

    const score = (chosen ? 2 : 0) + (role === 'hierarchy' ? 1 : 0);
    if (parent === undefined || score > priority || (score === priority && edge.id < parent.id)) {
      parent = edge;
      priority = score;
    }
  }

  if (parent !== undefined) {
    return parent.from === id ? parent.to : parent.from;
  }

  // More than one generation can leave or be waiting in a single observation.
  for (let at = priorHolder?.get(id) ?? drawn; at !== undefined; at = parents?.get(at)) {
    if (layout.byId.has(shaped.holder.get(at) ?? at)) {
      return foldMembers(shaped, at)?.[0] ?? at;
    }
  }

  return undefined;
}

const REDUCTIONS = ['docked', 'stacked', 'collapsed', 'merged', 'overBudget'] as const;
type ListTarget = keyof GraphReductions | 'waiting';

/** The connections the ranker drew back against the ranks to break a cycle (a loop on one card too), counted as originals: a line that bundles several counts each. One with no direction goes neither way, so it loops nowhere. */
function cycleCount(
  reversed: ReadonlySet<string> | undefined,
  bundles: ShapedGraph['bundles'],
  edges: readonly CanvasEdge[],
): number {
  if (reversed === undefined || reversed.size === 0) {
    return 0;
  }

  const drawnBack = new Set([...reversed].flatMap((id) => bundles.get(id) ?? [id]));
  let count = 0;
  for (const { id, directed } of edges) {
    if (drawnBack.delete(id) && directed !== false) {
      count += 1;
    }
  }

  return count;
}

/** Take the person to the relevant part of the full list, without filtering out other members or connections. */
function listTarget(
  rows: readonly GraphRow[],
  shaped: ShapedGraph,
  reduction: keyof GraphReductions,
): { row: number; connection?: number } | undefined {
  if (reduction === 'merged') {
    for (const [line, originals] of shaped.bundles) {
      if (originals.length > 1) {
        const hidden = originals.find((id) => id !== line);
        for (const [row, { connections }] of rows.entries()) {
          const connection = connections.findIndex(({ edge }) => edge.id === hidden);
          if (connection !== -1) {
            return { row, connection };
          }
        }
      }
    }

    return undefined;
  }

  if (reduction === 'overBudget') {
    return { row: rows.findIndex((row) => row.node.id === shaped.overflow[0]) };
  }

  if (reduction === 'docked') {
    for (const pills of shaped.docked.values()) {
      const first = pills[0];
      // An owner outside the budget and its pills count towards overflow, not docking.
      if (first !== undefined && shaped.holder.has(first)) {
        return { row: rows.findIndex((row) => row.node.id === first) };
      }
    }

    return undefined;
  }

  // Subsumed stacks contribute to the summary's count, not to the drawn stacks.
  const row = rows.findIndex(({ node }) => {
    const holder = shaped.holder.get(node.id);
    return (
      holder !== undefined &&
      foldMembers(shaped, holder) !== undefined &&
      shaped.groupForSummary.has(holder) === (reduction === 'collapsed')
    );
  });
  return { row };
}

// Keep the nearest and outermost actions within reach even for a very deep original hierarchy.
const GROUP_PAGE = 4;

function GroupActions({
  groups,
  onCollapse,
}: {
  readonly groups: readonly GraphGroup[];
  readonly onCollapse: NonNullable<ReadyProps['onCollapse']>;
}) {
  const [page, setPage] = useState(0);
  const last = Math.max(0, Math.ceil((groups.length - 2) / GROUP_PAGE) - 1);
  const current = Math.min(page, last);
  const action = (group: GraphGroup) => (
    <Button
      key={group.id}
      size="compact"
      onClick={() => {
        onCollapse(group.id, !group.collapsed);
      }}
    >
      {WORDS.frameToggle(group.label, group.collapsed === true)}
    </Button>
  );
  if (last === 0) {
    return groups.map(action);
  }

  const start = 1 + current * GROUP_PAGE;
  return (
    <>
      {action(groups.at(0)!)}
      <Button
        size="compact"
        disabledReason={current === 0 ? 'Showing the innermost groups' : undefined}
        onClick={() => {
          setPage(current - 1);
        }}
      >
        Inner groups
      </Button>
      {groups.slice(start, Math.min(start + GROUP_PAGE, groups.length - 1)).map(action)}
      <Button
        size="compact"
        disabledReason={current === last ? 'Showing the outermost groups' : undefined}
        onClick={() => {
          setPage(current + 1);
        }}
      >
        Outer groups
      </Button>
      {action(groups.at(-1)!)}
    </>
  );
}

type Restack = { readonly id: string; readonly label: string; readonly target: string };

function FlowTools({
  reductions,
  restacks,
  nouns,
  groups,
  waitingLabel,
  cyclesLabel,
  activity,
  onRestack,
  onCollapse,
  openList,
}: {
  readonly restacks: readonly Restack[];
  readonly onRestack: (restack: Restack) => void;
  readonly reductions: GraphReductions;
  readonly nouns: ReadyProps['nouns'];
  readonly groups: readonly GraphGroup[];
  readonly waitingLabel: string | undefined;
  readonly cyclesLabel: string | undefined;
  readonly activity: Waiting['activity'];
  readonly onCollapse: NonNullable<ReadyProps['onCollapse']>;
  readonly openList: (target: ListTarget) => void;
}) {
  const commands =
    restacks.length > 0 ||
    groups.length > 0 ||
    waitingLabel !== undefined ||
    REDUCTIONS.some((key) => reductions[key] > 0);
  // A count of connections that loop back is a note: no command and no reduction. It stands beside the group of the reductions, and alone where there is none.
  const note =
    cyclesLabel === undefined ? null : <Chip data-ov-part="cycle-count">{cyclesLabel}</Chip>;
  if (!commands) {
    return note === null ? null : <div className={styles.reductions}>{note}</div>;
  }

  return (
    <div className={styles.reductions}>
      <RovingGroup label="Graph reductions" gap={4} wrap data-ov-part="reductions">
        {waitingLabel === undefined ? null : (
          <Chip
            data-ov-part="waiting-count"
            tone={activity === 'attention' ? 'warning' : activity}
            tip="Show in list"
            onClick={() => {
              openList('waiting');
            }}
          >
            {waitingLabel}
          </Chip>
        )}
        {REDUCTIONS.map((key) => {
          const count = reductions[key];
          if (count === 0) {
            return null;
          }

          const noun = key === 'merged' ? nouns.edge : nouns.node;
          return (
            <Chip
              key={key}
              tip="Show in list"
              onClick={() => {
                openList(key);
              }}
            >
              {`${countText(count)} ${count === 1 ? noun.noun : noun.plural} ${key === 'overBudget' ? 'over budget' : key}`}
            </Chip>
          );
        })}
        {restacks.map((restack) => (
          <Button
            key={restack.id}
            size="compact"
            data-ov-part="restack"
            onClick={() => {
              onRestack(restack);
            }}
          >
            {restack.label}
          </Button>
        ))}
        <GroupActions key={groups[0]?.id} groups={groups} onCollapse={onCollapse} />
      </RovingGroup>
      {note}
    </div>
  );
}

/** A merged line can hold thousands of originals. The chooser mounts one page of them at a time. */
const CHOICE_PAGE = 50;

/** The page of the chooser that holds the original the person already has: the first of `held` that is one of its choices. */
function choiceStart(
  choices: readonly string[],
  ...held: ReadonlyArray<string | undefined>
): number {
  for (const id of held) {
    const at = id === undefined ? -1 : choices.indexOf(id);
    if (at >= 0) {
      return Math.floor(at / CHOICE_PAGE);
    }
  }

  return 0;
}

/** Use the same words as the list, once per original even for loops and for lines between folded cards. */
function memberLabels(rows: readonly GraphRow[], ids: readonly string[]) {
  const wanted = new Set(ids);
  const labels = new Map<string, string>();
  for (const row of rows) {
    for (const connection of row.connections) {
      if (connection.direction === 'out' && wanted.has(connection.edge.id)) {
        labels.set(connection.edge.id, `${row.node.label}: ${connection.text}`);
      }
    }
  }

  return labels;
}

/**
 * The sizes a fit is made from: the viewport, which is the middle row of the canvas, and the canvas it is a row of. The canvas takes what the host gives it. The viewport also loses what the canvas's own tools and footer take, which changes
 * with the focus and the reductions, so only a change of the canvas is a reason to fit a view again.
 */
type Measures = { readonly size: GraphSize; readonly host: GraphSize };
const UNMEASURED: Measures = { size: { width: 0, height: 0 }, host: { width: 0, height: 0 } };

type BodyProps = {
  readonly canvas: ReadyProps;
  readonly label: string;
  readonly root: RefObject<HTMLDivElement | null>;
};

function ReadyBody({ canvas, label, root, patience }: BodyProps & { readonly patience: Patience }) {
  const {
    edges,
    kinds,
    nouns,
    selectedId,
    selectedEdgeId,
    slots,
    layout = 'rings',
    direction,
    groups,
    lanes,
    spine,
    boundaries,
    steps = 2,
    legend,
    animate = false,
    status,
    openElsewhere,
    engine,
    onSelect,
    onSelectEdge,
    onActivate,
    onExpand,
    onCollapse,
    onViewChange,
    onViewportChange,
    onEngineFailure,
  } = canvas;
  const [inspecting, setInspecting] = useState(false);
  const localView = layout === 'flow' && onViewChange === undefined && canvas.view !== 'list';
  const rawLimit = isOverloaded(canvas);
  const time = canvas.time ?? 'live';
  const viewportProp = canvas.viewport;
  // The words only depend on the four nouns, not on the object the caller supplied.
  const nodeNoun = nouns.node.noun;
  const nodePlural = nouns.node.plural;
  const edgeNoun = nouns.edge.noun;
  const edgePlural = nouns.edge.plural;
  const words = useMemo(
    () =>
      wordsFor({
        node: { noun: nodeNoun, plural: nodePlural },
        edge: { noun: edgeNoun, plural: edgePlural },
      }),
    [nodeNoun, nodePlural, edgeNoun, edgePlural],
  );
  const [measures, setMeasures] = useState<Measures>(UNMEASURED);
  const [sizes] = useState(() => patientSetter(setMeasures, patience));
  useLayoutEffect(() => {
    sizes.committed(measures);
  }, [sizes, measures]);
  useEffect(() => sizes.stop, [sizes]);
  const { size, host } = measures;
  const measured = size.width > 0 && size.height > 0;
  // A summary's drawing id can change as originals arrive. Remember its logical frame instead,
  // separately from node and stack ids. A controlled frame stays closed until its owner agrees.
  const [openings, setOpenings] = useState<ReadonlyMap<string, GraphOpening>>();
  const [openedGroups, setOpenedGroups] = useState<ReadonlySet<string>>();
  const controlledGroups = onCollapse !== undefined;
  const groupIndex = useMemo(() => {
    if (rawLimit || layout !== 'flow' || !controlledGroups || groups === undefined) {
      return undefined;
    }

    return new Map(orderedGroups(groups).map((group) => [group.id, group]));
  }, [rawLimit, layout, controlledGroups, groups]);
  const expandedGroups = useMemo(() => {
    if (openedGroups === undefined || groupIndex === undefined) {
      return openedGroups;
    }

    const open = new Set<string>();
    for (const id of openedGroups) {
      if (!groupIndex.get(id)?.collapsed) {
        open.add(id);
      }
    }

    return open.size === 0 ? undefined : open;
  }, [openedGroups, groupIndex]);

  // Advance the drawing and its keyboard anchor together. A list-only observation keeps the
  // previous drawing as a seed, but never uses its scene or layout to represent the new input.
  const [display, setDisplay] = useState<{
    readonly drawing: Drawing | undefined;
    readonly focus: string | undefined;
  }>();
  const laid = display?.drawing;
  const { drawing, graph, input, shaped, overloaded, blank, fitKey, arrange, onImageError } =
    useDrawing(canvas, size, openings, laid, expandedGroups, patience);
  const { model, basis } = graph;
  const placed = drawing?.layout;
  const originals = drawing?.projection?.originals;
  const docked = drawing?.docked;
  const flowSpine = drawing?.flow.spine;
  const paint = drawing?.paint;
  const waiting = useMemo(
    () =>
      placed === undefined ? undefined : waitingCounts(placed, shaped, originals ?? model.byId),
    [placed, shaped, originals, model.byId],
  );
  const waitingLabel =
    waiting === undefined || waiting.total === 0
      ? undefined
      : waiting.activity === undefined
        ? WORDS.waiting(waiting.total)
        : `${WORDS.waiting(waiting.total)} · ${WORDS.activity[waiting.activity]}`;
  const cycles = useMemo(
    () =>
      shaped === undefined ? 0 : cycleCount(placed?.flow?.reversed, shaped.bundles, input.edges),
    [placed, shaped, input.edges],
  );
  const cyclesLabel = cycles === 0 ? undefined : words.cycles(cycles);
  // What the status line says to the eye, a screen reader hears after the caller's own sentence: what waits, then the connections that loop back.
  const noted = [waitingLabel, cyclesLabel].filter((part) => part !== undefined).join(' · ');
  const liveStatus = noted === '' ? status : status ? `${status} · ${noted}` : noted;
  const canChangeView = !overloaded && (onViewChange !== undefined || localView);
  const showViewToggle = canChangeView && (localView || canvas.viewToggle !== 'external');
  const view = overloaded || (localView && inspecting) ? 'list' : (canvas.view ?? 'graph');
  const nodeHover = layout === 'flow' && time !== 'gap' && canvas.renderNodeHover !== undefined;
  const edgeHover = layout === 'flow' && time !== 'gap' && canvas.renderEdgeHover !== undefined;
  const edgesSelectable = onSelectEdge !== undefined;
  const edgesFocusable = edgesSelectable || edgeHover;
  const needLines = view === 'graph' && (edgesFocusable || selectedEdgeId !== undefined);
  const aliases = useMemo(() => (needLines ? bundleLines(shaped) : undefined), [needLines, shaped]);
  const lines = placed?.edges;
  const focusableLines = useMemo(() => {
    if (!edgesFocusable || lines === undefined || view !== 'graph') {
      return undefined;
    }

    const index = new Map<string, PlacedEdge>();
    for (const line of lines) {
      index.set(line.id, line);
    }

    return index;
  }, [edgesFocusable, lines, view]);
  const [openLine, setOpenLine] = useState<readonly string[]>();
  const inspected = useMemo(
    () => matchingBundle(shaped, aliases, openLine),
    [shaped, aliases, openLine],
  );
  const choices = inspected !== undefined && focusableLines?.has(inspected) ? openLine : undefined;
  if (openLine !== undefined && choices === undefined) {
    setOpenLine(undefined);
  }

  const choosing = choices !== undefined;
  const [focusEdge, setFocusEdge] = useState<EdgeFocus>();
  // The person's page stays while the same chooser is open. A chooser opens on the page of the original they already have, selected or reached,
  // each time it opens: the choices of a line are the same array when it is opened again.
  const [choiceAt, setChoiceAt] = useState<{
    readonly of: readonly string[];
    readonly page: number;
  }>();
  if (choiceAt !== undefined && choices === undefined) {
    setChoiceAt(undefined);
  }

  const choicePages = choices === undefined ? 0 : Math.ceil(choices.length / CHOICE_PAGE);
  const choicePage =
    choices === undefined
      ? 0
      : choiceAt?.of === choices
        ? choiceAt.page
        : choiceStart(choices, selectedEdgeId, focusEdge?.id);

  // The box, its size, and the viewport: fitted when the box first has a size and when the centre or the layout changes, then what the person made of it (or the caller's).
  const box = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const chooser = useRef<HTMLDivElement>(null);
  const returnToGraph = useRef(false);
  useLayoutEffect(() => {
    const panel = chooser.current;
    if (panel !== null) {
      returnToGraph.current = true;
      if (!panel.contains(panel.ownerDocument.activeElement)) {
        panel.querySelector<HTMLButtonElement>('button[tabindex="0"]')?.focus();
      }
    } else if (returnToGraph.current) {
      returnToGraph.current = false;
      box.current?.focus();
    }
  }, [choices]);

  // Only rings prioritise readable labels over showing the entire drawing. Fit a flow to every frame and slot.
  const stays = layout === 'rings';
  const crowded = stays && model.nodes.length > LABELLED_NODE_LIMIT;
  const readable = stays && !crowded;
  // A flow gets one fit for a new drawing, never for a new bound, a fold or a live delta. It includes the strip of lane headers. The box can still be settling when the drawing is first fitted (a toolbar above it wraps as the choice that drew the flow
  // appears), so a view the person has not moved is fitted again when the canvas changes size, and one that they moved is never touched. The canvas's own tools and footer take height from the viewport as they come and go: that is no new box.
  const content = stays ? drawing?.scene.content : drawing?.scene.bounds;
  const reads = !stays && canvas.firstFit === 'readable';
  const firstView = (bounds: GraphRect, room: GraphSize): GraphViewport => {
    if (!reads) {
      return fitContent(bounds, room, readable);
    }

    const centre = placed === undefined ? undefined : placedAncestor(model.centre?.id, placed);
    return readableStart(
      bounds,
      room,
      centre === undefined ? undefined : placed?.byId.get(centre)?.box,
    );
  };

  const [held, setHeld] = useState<{
    readonly key: number;
    readonly steps: number;
    readonly moved: boolean;
    readonly viewport: GraphViewport;
    readonly host: GraphSize;
  }>();
  const resized =
    !stays &&
    held !== undefined &&
    !held.moved &&
    (held.host.width !== host.width || held.host.height !== host.height);
  const refit =
    measured &&
    content !== undefined &&
    (stays || (view === 'graph' && placed !== undefined && placed.nodes.length > 0)) &&
    (held?.key !== fitKey || resized || (stays && !held.moved && !Object.is(held.steps, steps)));
  const viewport =
    viewportProp ?? (refit ? firstView(content, size) : (held?.viewport ?? IDENTITY));
  if (
    viewportProp === undefined
      ? refit
      : held?.key !== fitKey || !sameViewport(held.viewport, viewportProp)
  ) {
    setHeld({ key: fitKey, steps, moved: viewportProp !== undefined, viewport, host });
  }

  const compact = measured && size.width < COMPACT_WIDTH;
  const [previousZoom, setPreviousZoom] = useState<GraphZoom>();
  const zoom = stays
    ? undefined
    : graphZoom(viewport.k, held?.key === fitKey ? previousZoom : undefined);
  // An unmeasured identity is not a visit to full detail. Seed hysteresis from the first real pose.
  if (previousZoom !== zoom && (stays || (measured && !blank) || viewportProp !== undefined)) {
    setPreviousZoom(zoom);
  }

  const labels: GraphEngineFrame['labels'] = (
    stays ? crowded || viewport.k < LABEL_MIN_SCALE : zoom === 'overview'
  )
    ? 'emphasised'
    : 'all';
  const panel = layout === 'flow' && canvas.presentation === 'panel';
  const edgeLabels = stays
    ? !crowded && !compact && viewport.k >= EDGE_LABEL_MIN_SCALE
    : !panel && zoom === 'full';
  const sublabels = stays ? !crowded && viewport.k >= SUBLABEL_MIN_SCALE : zoom === 'full';
  const detail = stays ? !crowded || viewport.k >= DETAIL_MIN_SCALE : zoom !== 'overview';

  // The fit tool is offered, drawn as the call to action, when part of the picture is out of the view or, in rings, the picture has drifted from a whole layout. Nothing is ever tidied by itself: the person presses it.
  // A flow that the person reads zoomed in has cards out of view as a matter of course: it offers the tool when no card is in view, or one is out of view and either the person has not moved the view or the zoom is at or below the
  // one that would show them all.
  const inView: GraphRect = {
    x0: -viewport.x / viewport.k,
    y0: -viewport.y / viewport.k,
    x1: (size.width - viewport.x) / viewport.k,
    y1: (size.height - viewport.y) / viewport.k,
  };
  const outOfView = (node: PlacedNode) => !overlaps(inView, node.box);
  const offered =
    measured &&
    placed !== undefined &&
    (stays
      ? placed.drift > Math.max(DRIFT_FLOOR, placed.nodes.length / DRIFT_SHARE) ||
        placed.nodes.some(outOfView)
      : content !== undefined &&
        placed.nodes.some(outOfView) &&
        (held?.moved === false ||
          viewport.k <= fitContent(content, size, false).k ||
          placed.nodes.every(outOfView)));

  // Selection, focus and hover. The focus is the node the keyboard is on: the selected one, else the centre, until the person moves it. A connection can be focused too (`C`): it is one of the focused node's.
  const previousFocus = display?.focus;
  const focusState =
    previousFocus !== undefined &&
    laid !== undefined &&
    drawing !== undefined &&
    drawing !== laid &&
    shaped !== undefined &&
    !model.byId.has(previousFocus) &&
    !shaped.holder.has(previousFocus) &&
    !shaped.overflow.includes(previousFocus)
      ? survivingParent(previousFocus, laid, shaped, drawing.layout)
      : previousFocus;
  if (drawing !== undefined && drawing !== laid && !blank) {
    setDisplay({ drawing, focus: focusState });
  }

  const setFocusState = (id: string | undefined) => {
    if (id !== focusState) {
      setDisplay({ drawing: blank ? laid : (drawing ?? laid), focus: id });
    }
  };

  // Where the keyboard starts and Home goes: the centre, else (a flow that names none) the node read first.
  const home =
    placed === undefined
      ? undefined
      : (placedAncestor(model.centre?.id, placed) ?? placed.nodes[0]?.id);
  const anchor =
    focusState === undefined ? undefined : (shaped?.holder.get(focusState) ?? focusState);
  const selectedPlacement =
    selectedId === undefined
      ? undefined
      : placed?.byId.get(shaped?.holder.get(selectedId) ?? selectedId);
  const selectedLabel =
    selectedId === undefined ? undefined : (originals ?? model.byId).get(selectedId)?.label;
  const selectedNode = stays ? selectedId : selectedPlacement?.id;
  const nodeFocus =
    placed === undefined
      ? undefined
      : (placedAncestor(anchor, placed) ?? selectedPlacement?.id ?? home);
  // Project originals only for paint, travel and speech. Inspecting a line temporarily
  // highlights it without changing which original the caller has selected.
  const selectedLine = useMemo(() => {
    const line =
      selectedEdgeId === undefined || shaped === undefined || shaped.bundles.has(selectedEdgeId)
        ? selectedEdgeId
        : aliases?.get(selectedEdgeId);
    return line === undefined ||
      waiting?.total === 0 ||
      (focusableLines?.has(line) ?? lines?.some((edge) => edge.id === line))
      ? line
      : undefined;
  }, [selectedEdgeId, shaped, aliases, waiting?.total, focusableLines, lines]);
  const pickedLine = choosing ? inspected : selectedLine;
  const connectionFocus =
    focusEdge === undefined
      ? undefined
      : focusableLines?.get(aliases?.get(focusEdge.id) ?? focusEdge.id);
  const focusedEdge = connectionFocus?.id;
  // The recorded original is the one chosen. Other originals on its line, selected or not, only share the drawing.
  const focusedOriginal =
    focusEdge?.target === 'original' && focusedEdge !== undefined ? focusEdge.id : undefined;
  if (
    !stays &&
    focusEdge !== undefined &&
    focusedEdge === undefined &&
    laid?.projection?.input.edges !== edges &&
    !edges.some((edge) => edge.id === focusEdge.id)
  ) {
    setFocusEdge(undefined);
  }

  // A line picked from the list need not touch the previous keyboard focus. Start
  // connection travel at its source unless we already have one of its ends.
  const focusId =
    connectionFocus && connectionFocus.to !== nodeFocus ? connectionFocus.from : nodeFocus;
  const rememberFocus = (id: string) => {
    const members = foldMembers(shaped, id);
    setFocusState(
      members === undefined
        ? id
        : focusState !== undefined && shaped?.holder.get(focusState) === id
          ? focusState
          : members[0],
    );
  };

  const changeGroup = (id: string, collapsed: boolean) => {
    if (!collapsed) {
      setOpenedGroups((before) => (before?.has(id) === true ? before : new Set(before).add(id)));
    }

    onCollapse?.(id, collapsed);
  };

  // A press on a frame's own command keeps the keyboard on the drawing, where the focus can follow the card it closed into.
  const requestGroup = (id: string, collapsed: boolean) => {
    box.current?.focus({ preventScroll: true });
    if (focusId !== undefined) {
      rememberFocus(focusId);
    }

    changeGroup(id, collapsed);
  };

  const [failed, setFailed] = useState<typeof engine>(undefined);
  const engineOn = engine !== undefined && engine !== failed;
  // The shape may omit a restricted member or flatten its frame. Only a decorated drawing needs those original memberships, and a drawing with no folds already has
  // them in its model. What is read beside the drawing or its folds is what they were made from (`input`), never the caller's newest: while the next drawing is on
  // its way that may already lack a member that is still on screen.
  const { nodes: members, edges: connections, groups: drawnGroups, centreId: drawnCentre } = input;
  const decorate =
    !stays &&
    placed?.flow !== undefined &&
    ((drawnGroups?.length ?? 0) > 0 || (lanes?.length ?? 0) > 0 || (boundaries?.length ?? 0) > 0);
  const source = useMemo(() => {
    if (!decorate || shaped?.nodes === members) {
      return undefined;
    }

    return originals === undefined
      ? buildModel(members, [], undefined, false)
      : { nodes: [...originals.values()], byId: originals };
  }, [decorate, members, shaped, originals]);
  const frameModel = decorate ? (source ?? model) : undefined;
  const [visibleIds, setVisibleIds] = useState<ReadonlySet<string>>();
  if (visibleIds !== undefined && (stays || boundaries === undefined || boundaries.length === 0)) {
    setVisibleIds(undefined);
  }

  const decoration = useFrameDecoration({
    layout: frameModel === undefined ? undefined : placed,
    model: frameModel,
    groups: drawnGroups,
    lanes,
    shaped,
    direction: direction ?? 'right',
    boundaries,
    visibleIds,
    onCollapse: controlledGroups && !engineOn ? requestGroup : undefined,
  });
  // Chips repaint at most once a frame and four times a second for each card. Only a live picture of a flow has any to pace.
  const paced = useChipCadence(
    drawing?.scene,
    layout === 'flow' && view === 'graph' && time === 'live',
  );
  const scene = useDecoratedScene(paced, decoration);
  // Moving the keyboard changes which focus a frame command restores. It must not invalidate
  // the spoken index on every key press, or let a previous observation's labels stay on screen.
  const byId = decoration?.byId;
  const summaries = decoration?.summaries;
  const summaryPaths = decoration?.summaryPaths;
  const boundaryChoices = decoration?.choices;
  const runs = decoration?.runs;
  const rowDecoration = useMemo((): RowDecoration | undefined => {
    if (
      byId === undefined ||
      summaries === undefined ||
      summaryPaths === undefined ||
      boundaryChoices === undefined
    ) {
      return undefined;
    }

    return { byId, summaries, summaryPaths, choices: boundaryChoices, runs };
  }, [byId, summaries, summaryPaths, boundaryChoices, runs]);
  const rows = useMemo(() => {
    if (view !== 'list' && !choosing) {
      return [];
    }

    const original = {
      nodes: members,
      edges: connections,
      kinds,
      slots,
      centreId: drawnCentre,
      layout,
      direction,
      groups: drawnGroups,
      lanes,
      spine,
      boundaries,
    };
    if (layout === 'flow') {
      return flowRows(original, shaped, placed, rowDecoration, paint);
    }

    return placed === undefined ? graphRows(original) : buildRows(model, placed, kinds, slots);
  }, [
    view,
    choosing,
    model,
    placed,
    kinds,
    slots,
    shaped,
    members,
    connections,
    drawnCentre,
    layout,
    direction,
    drawnGroups,
    lanes,
    spine,
    boundaries,
    rowDecoration,
    paint,
  ]);
  const choiceLabels = useMemo(
    () => (choices === undefined ? undefined : memberLabels(rows, choices)),
    [rows, choices],
  );
  const rowAt = useMemo(
    () =>
      placed === undefined
        ? undefined
        : keyboardRows(model, placed, kinds, slots, rowDecoration, paint),
    [model, placed, kinds, slots, rowDecoration, paint],
  );
  // The drawing flattens deep frames. Actions must still follow the original hierarchy.
  // A closed frame offers Expand alongside its ancestors. An automatic fold opens on Enter.
  const groupId = useMemo(() => {
    if (
      view !== 'graph' ||
      groupIndex === undefined ||
      shaped === undefined ||
      focusId === undefined
    ) {
      return undefined;
    }

    const summary = shaped.groupForSummary.get(focusId);
    if (summary !== undefined) {
      const frame = groupIndex.get(summary);
      return frame?.collapsed ? frame.id : frame?.parentId;
    }

    const member = foldMembers(shaped, focusId)?.[0] ?? focusId;
    return members.find((node) => node.id === member)?.groupId;
  }, [view, groupIndex, shaped, focusId, members]);
  const names = decoration?.names;
  // A frame's button is a part of the drawing, so it is as small as the drawing is. Below the full level it is under 15 pixels, which no pointer can press.
  const controls = engineOn || zoom !== 'full' ? undefined : decoration?.controls;
  const focusedGroups = useMemo(() => {
    const path: GraphGroup[] = [];
    let group = groupId === undefined ? undefined : groupIndex?.get(groupId);
    while (group !== undefined) {
      // Only deeper, undrawn frames, host engines and a drawing too small to press need a second route to the command.
      const name = names?.get(group.id);
      if (name !== undefined && !controls?.has(group.id)) {
        path.push({ id: group.id, label: name, collapsed: group.collapsed });
      }

      group = group.parentId === undefined ? undefined : groupIndex?.get(group.parentId);
    }

    return path;
  }, [groupIndex, groupId, names, controls]);
  const [ring, setRing] = useState(false);
  const [hover, setHover] = useState<GraphTarget | undefined>(undefined);
  // The viewport is unmounted in list view, so neither a pointer leave nor a blur is guaranteed.
  if (layout === 'flow' && view === 'list') {
    if (hover !== undefined) {
      setHover(undefined);
    }

    if (ring) {
      setRing(false);
    }
  }

  const hoveredNode =
    hover === undefined || hover.kind === 'edge'
      ? undefined
      : (dockOwner(shaped, hover.id) ?? hover.id);
  const hoveredId =
    stays || (hoveredNode !== undefined && placed?.byId.has(hoveredNode)) ? hoveredNode : undefined;
  const hoveredEdgeId = useMemo(
    () =>
      hover?.kind === 'edge' && (stays || lines?.some((edge) => edge.id === hover.id))
        ? hover.id
        : undefined,
    [hover, stays, lines],
  );
  if (!stays && hover !== undefined && hoveredId === undefined && hoveredEdgeId === undefined) {
    setHover(undefined);
  }

  const [announcement, setSpoken] = useState<{
    readonly text: string;
    readonly source: RowDecoration | undefined;
  }>();
  if (announcement !== undefined && announcement.source !== rowDecoration) {
    setSpoken(undefined);
  }

  const setAnnouncement = (text: string) => {
    setSpoken({ text, source: rowDecoration });
  };

  const [keyChoice, setKeyChoice] = useState<boolean | undefined>(undefined);
  const partInput = !engineOn || engine.input !== 'engine';
  // Even a read-only flow needs hover to reveal a line's word. Presses still pass through.
  const cameraNodes = view === 'graph' ? placed?.nodes : undefined;
  const pickableEdges =
    (edgesSelectable || !stays) && partInput && view === 'graph' ? drawing?.hitEdges : undefined;
  const hit = useMemo(
    () =>
      cameraNodes === undefined || !partInput
        ? undefined
        : buildHitIndex(cameraNodes, pickableEdges, docked),
    [cameraNodes, partInput, pickableEdges, docked],
  );
  const hitWords =
    pickableEdges !== undefined && edgeLabels
      ? { selectedId: stays ? selectedId : undefined, selectedEdgeId: pickedLine, hoveredEdgeId }
      : undefined;
  const activeLine = choosing ? inspected : (hoveredEdgeId ?? selectedLine);
  const activeNode =
    choosing || hoveredEdgeId !== undefined ? undefined : (hoveredId ?? selectedNode);
  const trace =
    !stays &&
    view === 'graph' &&
    !engineOn &&
    (activeNode !== undefined || activeLine !== undefined);
  const traceNode = trace && activeNode !== undefined;
  const visible = placed?.byId;
  const toward = useMemo(
    () =>
      traceNode && visible !== undefined ? pathsToCentre(basis, flowSpine, visible) : undefined,
    [traceNode, basis, flowSpine, visible],
  );
  const highlight = useMemo(
    () =>
      trace && visible !== undefined
        ? flowHighlight(basis, toward, activeNode, activeLine, visible)
        : undefined,
    [trace, basis, toward, activeNode, activeLine, visible],
  );

  const requested = useRef<
    GraphView | keyof GraphReductions | { readonly waiting: string } | undefined
  >(undefined);
  // A count a person pressed asks the list to open on the originals it stands for, ahead of the selection. The request waits for the list, whoever answers, and is
  // settled into the first of those originals as the list opens: a later change of the graph does not move the list, and a later switch to it is an ordinary one.
  const [asked, setAsked] = useState<keyof GraphReductions | { readonly waiting: string }>();
  const [revealed, setRevealed] = useState<{
    readonly id: string;
    readonly edgeId: string | undefined;
  }>();
  if (view === 'list') {
    if (asked !== undefined) {
      setAsked(undefined);
      const at =
        typeof asked === 'object'
          ? { row: rows.findIndex((row) => row.node.id === asked.waiting), connection: undefined }
          : overloaded || shaped === undefined
            ? undefined
            : listTarget(rows, shaped, asked);
      const row = at === undefined || at.row < 0 ? undefined : rows.at(at.row);
      setRevealed(
        row === undefined
          ? undefined
          : {
              id: row.node.id,
              edgeId:
                at?.connection === undefined
                  ? undefined
                  : row.connections.at(at.connection)?.edge.id,
            },
      );
    }
  } else if (revealed !== undefined) {
    setRevealed(undefined);
  }

  const wasOverloaded = useRef(overloaded);
  const focusWithin = useRef(false);
  const revealRequest = useRef<string | true | undefined>(undefined);
  // The failing member of a stack being opened, waiting to be drawn. Whatever the person does next drops it, so that a late layout moves neither the camera nor the keyboard's words.
  const revealFailing = useRef<{ readonly stack: string; readonly member: string } | undefined>(
    undefined,
  );
  const dropReveal = () => {
    revealFailing.current = undefined;
  };

  const changeView = (next: GraphView, reduction?: ListTarget) => {
    if (!canChangeView || next === view) {
      return;
    }

    // A controlled view can switch after the next observation. Keep the original that was requested.
    const ask =
      reduction !== 'waiting'
        ? reduction
        : waiting?.first === undefined
          ? undefined
          : { waiting: waiting.first };
    dropReveal();
    requested.current = ask ?? next;
    setAsked(ask);
    if (localView) {
      setInspecting(next === 'list');
    }

    onViewChange?.(next);
  };

  useLayoutEffect(() => {
    const crossedLimit = wasOverloaded.current !== overloaded;
    wasOverloaded.current = overloaded;
    if (
      crossedLimit &&
      focusWithin.current &&
      (document.activeElement === document.body || document.activeElement === list.current)
    ) {
      if (view === 'graph') {
        box.current?.focus();
      } else {
        focusListItem(list.current, focusState, focusEdge?.id);
      }
    }

    if (overloaded) {
      requested.current = undefined;
      return;
    }

    const target = requested.current;
    if (target === undefined || (target === 'graph') !== (view === 'graph')) {
      return;
    }

    requested.current = undefined;
    // The person asked from inside the canvas. A host that answers late must not pull the focus from something outside it.
    // The transition itself can leave the focus on the body, and that still belongs to the request.
    const root = (box.current ?? list.current)?.parentElement;
    if (
      document.activeElement !== document.body &&
      root?.contains(document.activeElement) !== true
    ) {
      return;
    }

    if (target === 'graph') {
      box.current?.focus();
      return;
    }

    const id =
      focusState ??
      (focusId === undefined ? undefined : (foldMembers(shaped, focusId)?.[0] ?? focusId));
    const at =
      typeof target === 'object'
        ? {
            row: Math.max(
              0,
              rows.findIndex((row) => row.node.id === target.waiting),
            ),
            connection: undefined,
          }
        : target === 'list' || shaped === undefined
          ? {
              row: Math.max(
                0,
                rows.findIndex((row) => row.node.id === id),
              ),
              connection: undefined,
            }
          : listTarget(rows, shaped, target);
    if (at !== undefined) {
      // A long list shows one page of its rows and of a row's connections. Find the target by what it is, not by its place among all of them.
      const wanted = at.row < 0 ? undefined : rows.at(at.row);
      const wantedLine =
        at.connection === undefined ? undefined : wanted?.connections.at(at.connection);
      const row =
        wanted === undefined
          ? undefined
          : Array.from(list.current?.querySelector('tbody')?.rows ?? []).find(
              (candidate) => candidate.dataset.ovId === wanted.node.id,
            );
      const member =
        wantedLine === undefined
          ? undefined
          : Array.from(row?.querySelectorAll<HTMLElement>('li[data-ov-edge]') ?? []).find(
              (item) =>
                item.dataset.ovEdge === wantedLine.edge.id &&
                item.dataset.ovDirection === wantedLine.direction,
            );
      const button = member?.querySelector('button');
      if (wanted !== undefined && row === undefined) {
        // The page the list opened on is not the target's: it shows the selected original, else the one the keyboard reached.
        focusListItem(list.current, wanted.node.id, wantedLine?.edge.id);
      } else if (member !== undefined && !button) {
        member.tabIndex = -1;
        member.focus();
      } else {
        (button ?? row?.querySelector('button'))?.focus();
      }
    }
  }, [view, rows, shaped, overloaded, focusId, focusState, focusEdge]);

  const drawnLines = scene?.edges;
  const tones = useMemo(() => lineEntries(drawnLines ?? []), [drawnLines]);
  const keyEntries = useMemo(
    () => (legend === undefined ? [] : [...legend.entries, ...tones]),
    [legend, tones],
  );
  // A flow's actual camera can be far from the fit of its current bounds.
  const keyCovered = useMemo(
    () =>
      legend?.defaultOpen === true && measured && placed !== undefined && content !== undefined
        ? keyCovers(
            placed.nodes,
            stays ? fitContent(content, size, readable) : viewport,
            keyRect(keyEntries, size),
          )
        : false,
    [legend, keyEntries, measured, placed, stays, content, size, readable, viewport],
  );
  const keyOpen = keyChoice ?? (legend?.defaultOpen === true && !keyCovered);

  // Keep the owner and its originals open even if a later observation changes their connections.
  const expandMembers = (id: string, members: readonly string[], docked: boolean) => {
    setOpenings((before) => new Map(before).set(id, { members, docked }));
  };

  // What shaping keeps out of a fold whatever was opened: the selection, the ends of the selected connection, and what is failing.
  const folding = (members: readonly string[]): readonly string[] => {
    const line =
      selectedEdgeId === undefined ? undefined : edges.find((edge) => edge.id === selectedEdgeId);
    return members.filter((id) => {
      const node = (originals ?? model.byId).get(id);
      return (
        node !== undefined &&
        id !== selectedId &&
        id !== line?.from &&
        id !== line?.to &&
        node.activity !== 'error' &&
        node.activity !== 'attention'
      );
    });
  };

  // Close what was opened. The focus goes to the card the originals fold into.
  const restack = ({ id, target }: Restack) => {
    box.current?.focus({ preventScroll: true });
    dropReveal();
    revealRequest.current = focusId;
    setFocusState(target);
    setFocusEdge(undefined);
    setOpenings((before) => (before === undefined ? undefined : closeOpening(before, id)));
  };

  const restacks: Restack[] = [];
  if (openings !== undefined && view === 'graph' && focusId !== undefined) {
    for (const [id, { docked }] of openings) {
      // What would fold as the originals are now, which the members at the time of opening may no longer be.
      const members = shaped?.refold?.get(id) ?? [];
      if ((docked && id === focusId) || members.includes(focusId)) {
        const closing = folding(members);
        if (closing.length > (docked ? 0 : 1)) {
          restacks.push({
            id,
            label: WORDS.restack(countText(closing.length), docked),
            target: docked ? id : closing[0]!,
          });
        }
      }
    }
  }

  // The member of a stack to show when it opens: the first that is failing by its status, an error before a warning. Shaping does not read status, so such a member is folded with the rest.
  const failingMember = (members: readonly string[]): string | undefined => {
    let attention: string | undefined;
    for (const id of members) {
      const node = (originals ?? model.byId).get(id);
      const role = node === undefined ? undefined : nodeStatus(node)?.role;
      if (role === 'error') {
        return id;
      }

      if (role === 'attention') {
        attention ??= id;
      }
    }

    return attention;
  };

  const openFold = (id: string): boolean => {
    const members = foldMembers(shaped, id);
    if (members === undefined) {
      return false;
    }

    const group = shaped?.groupForSummary.get(id);
    const failing = group === undefined ? failingMember(members) : undefined;
    revealRequest.current = group === undefined && failing === undefined ? id : undefined;
    // The keyboard goes to it, and the camera follows once the stack is drawn open.
    revealFailing.current = failing === undefined ? undefined : { stack: id, member: failing };
    if (failing === undefined) {
      rememberFocus(id);
    } else {
      setFocusState(failing);
    }

    setFocusEdge(undefined);
    if (group !== undefined) {
      changeGroup(group, false);
    } else {
      expandMembers(id, members, false);
    }

    return true;
  };

  const select = (id: string | undefined) => {
    dropReveal();
    if (id !== undefined) {
      // A press may straddle an observation that has already unfolded its target.
      if (
        shaped !== undefined &&
        view === 'graph' &&
        (!placed?.byId.has(dockOwner(shaped, id) ?? id) || openFold(id))
      ) {
        return;
      }

      if (view === 'list') {
        revealRequest.current = true;
      }

      setFocusState(id);
      setFocusEdge(undefined);
    }

    onSelect(id);
    if (selectedEdgeId !== undefined) {
      onSelectEdge?.(undefined);
    }
  };

  const selectEdge = (id: string | undefined, target: EdgeFocus['target'] = 'original') => {
    if (onSelectEdge === undefined) {
      return;
    }

    dropReveal();
    if (id !== undefined) {
      if (view === 'list') {
        revealRequest.current = true;
      }

      setFocusEdge({ id, target });
    }

    onSelectEdge(id);
    if (id !== undefined && selectedId !== undefined) {
      onSelect(undefined);
    }
  };

  const focusLine = (line: string) => {
    setFocusEdge({ id: selectedLine === line ? (selectedEdgeId ?? line) : line, target: 'line' });
  };

  // Picking a drawn line is not permission to select an arbitrary original behind it.
  const pickLine = (id: string | undefined) => {
    if (!edgesSelectable) {
      return;
    }

    if (id === undefined) {
      selectEdge(undefined);
      return;
    }

    const line = aliases?.get(id) ?? id;
    if (!focusableLines?.has(line)) {
      return;
    }

    const members = shaped?.bundles.get(line);
    if (members !== undefined && members.length > 1) {
      focusLine(line);
      setOpenLine(members);
      setHover(undefined);
      return;
    }

    selectEdge(id);
  };

  const activate = (id: string): boolean => {
    if (openFold(id)) {
      return true;
    }

    const node = dockOwner(shaped, id) === undefined ? model.byId.get(id) : originals?.get(id);
    if (onActivate === undefined || node?.live !== true) {
      return false;
    }

    onActivate(id);
    return true;
  };

  const openDocked = (id: string) => {
    const leaves = docked?.get(id);
    if (leaves !== undefined && placed?.byId.has(id)) {
      revealRequest.current = true;
      setFocusState(id);
      setFocusEdge(undefined);
      expandMembers(id, leaves, true);
    }
  };

  const expand = (id: string) => {
    if (openFold(id)) {
      return;
    }

    if ((placed?.byId.get(id)?.hidden ?? 0) > 0) {
      onExpand?.(id);
    } else {
      openDocked(id);
    }
  };

  const announce = (id: string | undefined, edgeId?: string, originalId?: string) => {
    const row = id === undefined ? undefined : rowAt?.(id);
    if (row !== undefined) {
      const connection =
        edgeId === undefined
          ? undefined
          : row.connections.find((candidate) => candidate.edge.id === edgeId);
      if (connection === undefined) {
        const message = describeRow(row, words, row.node.id === selectedId);
        const members = foldMembers(shaped, row.node.id);
        if (members !== undefined) {
          // Stacks already carry their size in the name. Summaries are named for the frame.
          const count = shaped?.groupForSummary.has(row.node.id)
            ? ` ${countText(members.length)} ${members.length === 1 ? nodeNoun : nodePlural}.`
            : '';
          setAnnouncement(`${message}${count} Press Enter to expand.`);
          return;
        }

        const pills = docked?.get(row.node.id);
        setAnnouncement(
          pills === undefined
            ? message
            : `${message} ${countText(pills.length)} ${pills.length === 1 ? nodeNoun : nodePlural} docked.`,
        );
        return;
      }

      const count = shaped?.bundles.get(connection.edge.id)?.length ?? 0;
      if (count <= 1) {
        setAnnouncement(describeConnection(connection, words, edgeId === selectedLine));
        return;
      }

      // The representative's relationship can differ from the one chosen in the list.
      const other = `${kindLabel(kinds, connection.other)} ${connection.other.label}`;
      const memberId = originalId ?? (edgeId === selectedLine ? selectedEdgeId : undefined);
      const member =
        memberId === undefined
          ? undefined
          : connections.find(
              (edge) =>
                edge.id === memberId &&
                model.byId.has(shaped?.holder.get(edge.from) ?? edge.from) &&
                model.byId.has(shaped?.holder.get(edge.to) ?? edge.to),
            );
      const name =
        member === undefined
          ? other
          : words.connection(
              member.label,
              connection.direction,
              other,
              member.directed !== false,
              member.strength === 'weak',
            );
      const tone = lineTone(member ?? connection.edge);
      const meaning = tone === undefined ? '' : `, ${tone.meaning}`;
      const role = (
        member === undefined
          ? paint?.edges.get(connection.edge.id)
          : paint?.originalEdges.get(member.id)
      )?.role;
      const verdict = role === undefined ? '' : `, ${statusRoleLabel(role)}`;
      const selected = edgeId === selectedLine ? `. ${words.selected}` : '';
      const action = !edgesSelectable
        ? ''
        : originalId === undefined
          ? ' Press Enter to choose.'
          : ' Press Enter to select.';
      setAnnouncement(
        `${name}${meaning}${verdict}${selected}. ${countText(count)} merged ${edgePlural}.${action}`,
      );
    }
  };

  // The settled viewport determines membership and detail. A gesture owns just a pose, never a render.
  // A controlled viewport is the exception: the host decides which requests to accept, as they happen.
  const controlled = viewportProp !== undefined;
  const camera = useRef<HTMLDivElement>(null);
  // Motion belongs to a live flow this canvas draws itself, and only when the caller asks for it (`animate`). Off, nothing here subscribes, observes or plans anything. A progress deadline outlives a trip to the list or a hidden page; only a mounted, measured flow plays.
  const motionAllowed = useGraphMotionAllowed(animate && view === 'graph');
  const animateFlow = animate && !stays && time === 'live' && !engineOn;
  const playing = animateFlow && motionAllowed && measured;
  const flowGroups = drawing?.flow.groups;
  const groupForSummary = drawing?.flow.groupForSummary;
  const placement = useMemo(
    () => (playing && flowGroups !== undefined ? placementFrames(model, flowGroups) : undefined),
    [playing, model, flowGroups],
  );
  const motionScene = useMemo(
    (): MotionScene | undefined =>
      playing && scene !== undefined ? { scene, placement, groupForSummary } : undefined,
    [playing, scene, placement, groupForSummary],
  );
  const progress = useProgressMotion(scene, playing, animateFlow);
  const motion = useGraphMotion(
    camera,
    motionScene,
    drawing?.intent ?? 'live',
    playing,
    fitKey,
    progress,
  );
  const enginePaint = useRef<(() => void) | null>(null);
  const committed = useRef({ viewport, size, stays, crowded, nodes: cameraNodes });
  const desired = useRef<GraphViewport | undefined>(undefined);
  const rendering = useRef<GraphViewport | undefined>(undefined);
  const painted = useRef(viewport);
  const cameraFrame = useRef<number | undefined>(undefined);
  const settle = useRef<number | undefined>(undefined);
  const wheelPending = useRef(false);
  const cancelGlide = useRef<(() => void) | undefined>(undefined);
  const gliding = useRef<{ readonly moved: boolean; arrived: boolean } | undefined>(undefined);
  const gesture = useRef<Gesture | undefined>(undefined);
  const pointers = useRef(new Map<number, GraphPoint>());
  const pinchBase = useRef<GraphViewport | undefined>(undefined);
  const pendingSize = useRef<Measures | undefined>(undefined);

  const currentView = () => desired.current ?? rendering.current ?? viewport;
  const interacting = () =>
    gesture.current !== undefined || wheelPending.current || pinchBase.current !== undefined;

  // Never re-fit under a moving pointer. Coalesce a live resize with the same commit as settlement.
  const measure = useEffectEvent((element: HTMLDivElement) => {
    const outer = root.current ?? element;
    const now: Measures = {
      size: { width: element.clientWidth, height: element.clientHeight },
      host: { width: outer.clientWidth, height: outer.clientHeight },
    };
    const next =
      now.size.width === size.width &&
      now.size.height === size.height &&
      now.host.width === host.width &&
      now.host.height === host.height
        ? undefined
        : now;
    if (interacting()) {
      pendingSize.current = next;
    } else if (next !== undefined && blank) {
      // Nothing is drawn yet that a new size could leave wrong: the tools and the request for the layout can be rendered in steps.
      sizes.soon(next);
    } else if (next !== undefined) {
      sizes.now(next);
    }
  });
  // A new drawing is fitted as it is rendered, and the footer that arrives in the same commit takes height from the box it was fitted to. Once for each new
  // drawing, before it is painted, fit a view the person has not moved to the box as it now is. Later changes of the footer never move the view.
  const frameFits = !engineOn && layoutEngine() !== undefined;
  const fitCommitted = useEffectEvent((fittedTo: GraphSize) => {
    const element = box.current;
    if (
      element === null ||
      stays ||
      held === undefined ||
      held.moved ||
      content === undefined ||
      interacting()
    ) {
      return;
    }

    const now: GraphSize = { width: element.clientWidth, height: element.clientHeight };
    if (now.width === fittedTo.width && now.height === fittedTo.height) {
      return;
    }

    const outer = root.current ?? element;
    const hostNow: GraphSize = { width: outer.clientWidth, height: outer.clientHeight };
    const fitted = firstView(content, now);
    const apply = () => {
      sizes.now({ size: now, host: hostNow });
      setHeld({ ...held, host: hostNow, viewport: fitted });
    };

    if (frameFits && graphZoom(fitted.k, previousZoom) !== zoom) {
      // The cards of another level of detail come with the pose, before the frame is painted.
      flushSync(apply);
      return;
    }

    apply();
    // The frame that is being made shows the pose already; the commit that follows it only has the same pose to write.
    if (camera.current !== null && desired.current === undefined) {
      camera.current.style.transform = cameraTransform(fitted);
      paintScale(camera.current, fitted.k);
      painted.current = fitted;
    }
  });
  const fitSize = useEffectEvent(() => size);
  useLayoutEffect(() => {
    const fittedTo = fitSize();
    if (!frameFits) {
      fitCommitted(fittedTo);
      return undefined;
    }

    // A drawing from the worker is fitted in the frame that shows it, where the browser lays the page out anyway, and not in the commit's own task.
    const frame = requestAnimationFrame(() => {
      fitCommitted(fittedTo);
    });
    return () => {
      cancelAnimationFrame(frame);
    };
  }, [held?.key, frameFits]);
  // A canvas that waits for its first answer has nothing to fit. The observer's first report, which comes in the same frame as the mount's own layout, measures it
  // without a layout and a render inside the mount.
  const measureMount = useEffectEvent((element: HTMLDivElement) => {
    if (!blank || typeof ResizeObserver === 'undefined') {
      measure(element);
    }
  });
  useLayoutEffect(() => {
    const element = box.current;
    if (element === null) {
      return undefined;
    }

    measureMount(element);
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(() => {
      measure(element);
    });
    observer.observe(element);
    if (root.current !== null) {
      observer.observe(root.current);
    }

    return () => {
      observer.disconnect();
    };
  }, [view, root]);

  const cancelPointers = (element: HTMLDivElement | null) => {
    gesture.current = undefined;
    pinchBase.current = undefined;
    for (const id of pointers.current.keys()) {
      if (element?.hasPointerCapture?.(id)) {
        element.releasePointerCapture(id);
      }
    }

    pointers.current.clear();
    element?.removeAttribute('data-ov-dragging');
  };

  const stopWheelTimer = () => {
    window.clearTimeout(settle.current);
    settle.current = undefined;
  };

  const stopFrame = () => {
    if (cameraFrame.current !== undefined) {
      cancelAnimationFrame(cameraFrame.current);
      cameraFrame.current = undefined;
    }
  };

  const stopMotion = () => {
    box.current?.removeAttribute('data-ov-preview');
    stopFrame();
    stopWheelTimer();
    cancelGlide.current?.();
    cancelGlide.current = undefined;
    gliding.current = undefined;
    wheelPending.current = false;
    desired.current = undefined;
    if (pendingSize.current !== undefined) {
      sizes.now(pendingSize.current);
      pendingSize.current = undefined;
    }
  };

  const setView = (next: GraphViewport, done: boolean, moved = true) => {
    stopMotion();
    if (!controlled) {
      rendering.current = next;
      setHeld({ key: fitKey, steps, moved, viewport: next, host });
    }

    if (done || controlled) {
      onViewportChange?.(next);
    }
  };

  const finishMotion = () => {
    if (gesture.current !== undefined || pinchBase.current !== undefined) {
      return;
    }

    const next = desired.current;
    if (next !== undefined) {
      setView(next, true, gliding.current?.moved ?? true);
    } else {
      stopMotion();
    }

    if (hover !== undefined) {
      setHover(undefined);
    }

    const element = box.current;
    if (ring && element !== null && !focusVisible(element)) {
      setRing(false);
    }
  };

  const cameraKey = useRef(fitKey);
  const resetCamera = useEffectEvent(() => {
    dropReveal();
    const next = desired.current;
    const keep = cameraKey.current === fitKey && !controlled;
    cameraKey.current = fitKey;
    rendering.current = undefined;
    if (keep && next !== undefined) {
      // The list settles a gesture. Handing input to the host reports a pending wheel,
      // but cancels a drag without losing the position already on screen.
      setView(
        next,
        gliding.current?.arrived === true || view === 'list' || wheelPending.current,
        gliding.current?.moved ?? true,
      );
    } else {
      stopMotion();
    }
  });
  useLayoutEffect(() => {
    resetCamera();
    const element = box.current;
    return () => {
      stopFrame();
      stopWheelTimer();
      cancelGlide.current?.();
      cancelGlide.current = undefined;
      cancelPointers(element);
    };
  }, [fitKey, view, partInput, controlled]);

  // Always write an absolute matrix. A status update, resize or engine failure during a preview
  // must not restore the old pose. Only the baseline flow has a finite mounted overscan.
  useLayoutEffect(() => {
    committed.current = { viewport, size, stays, crowded, nodes: cameraNodes };
    if (cameraNodes === undefined) {
      rendering.current = undefined;
      return;
    }

    const live = desired.current;
    const at =
      live === undefined
        ? viewport
        : stays || engineOn
          ? live
          : flowPreview(viewport, live, size, cameraNodes);
    if (camera.current !== null) {
      camera.current.style.transform = cameraTransform(at);
      ringPreview(camera.current, stays ? live?.k : undefined, crowded);
      paintScale(camera.current, at.k);
    } else if (rendering.current === undefined) {
      // A child engine can have mounted with the preceding gesture before the fit key reset.
      enginePaint.current?.();
    }

    rendering.current = undefined;
    painted.current = at;
  }, [viewport, size, stays, crowded, cameraNodes, engineOn, fitKey, controlled]);

  // Only the cards that draw their chips are named: below full detail a card draws none, so nothing in view is worth a signal.
  const notifyVisible = useVisibleNodes(
    view === 'graph' && !stays && time === 'live' && zoom === 'full' ? scene?.nodes : undefined,
    size,
    painted,
    viewport,
    canvas.onVisibleNodes,
    box,
  );

  const paintCamera = () => {
    cameraFrame.current = undefined;
    const live = desired.current;
    const settled = committed.current;
    if (live === undefined || settled.nodes === undefined) {
      return;
    }

    const host = enginePaint.current;
    const at =
      host !== null || settled.stays
        ? live
        : flowPreview(settled.viewport, live, settled.size, settled.nodes);
    if (sameViewport(at, painted.current)) {
      return;
    }

    if (host !== null) {
      host();
    } else if (camera.current !== null) {
      camera.current.style.transform = cameraTransform(at);
      paintScale(camera.current, at.k);
      if (settled.stays && at.k !== painted.current.k) {
        ringPreview(camera.current, at.k, settled.crowded);
      }
    }

    painted.current = at;
    notifyVisible();
  };

  // Screen-space controls belong to the settled pose. Hide them once, before the first frame.
  const queuePose = (next: GraphViewport) => {
    if (!stays && desired.current === undefined && box.current !== null) {
      box.current.dataset.ovPreview = 'true';
    }

    desired.current = next;
  };

  const preview = (next: GraphViewport, wheelZoom = false) => {
    dropReveal();
    cancelGlide.current?.();
    cancelGlide.current = undefined;
    gliding.current = undefined;
    stopWheelTimer();
    wheelPending.current = wheelZoom;
    if (controlled) {
      onViewportChange?.(next);
      return;
    }

    queuePose(next);
    if (enginePaint.current !== null || typeof requestAnimationFrame !== 'function') {
      paintCamera();
      return;
    }

    if (cameraFrame.current !== undefined) {
      return;
    }

    cameraFrame.current = requestAnimationFrame(paintCamera);
  };

  const settleWheel = useEffectEvent(() => {
    settle.current = undefined;
    finishMotion();
  });
  const zoomGesture = useEffectEvent((next: GraphViewport) => {
    preview(next, true);
    const current = gesture.current;
    if (!controlled && current?.kind === 'pan') {
      // A wheel turn in a drag changes the origin of the rest of the drag.
      gesture.current = {
        ...current,
        start: next,
        from: pointers.current.get(current.pointerId)!,
        moved: true,
      };
    }

    if (current === undefined && pinchBase.current === undefined) {
      settle.current = window.setTimeout(() => {
        settleWheel();
      }, WHEEL_SETTLE);
    }
  });

  const applyGlide = useRef<GlideStep | undefined>(undefined);
  useLayoutEffect(() => {
    // A live update can replace the selection, callback or fit bounds between animation frames.
    applyGlide.current = (next, phase) => {
      const active = gliding.current;
      if (active === undefined) {
        return;
      }

      if (phase === 'settle') {
        if (controlled) {
          stopMotion();
        } else {
          // The last frame paints only a preview of a pose beyond the mounted overscan. The camera is at the pose when this commit is done, and the caller hears of it then.
          flushSync(() => {
            setView(next, false, active.moved);
          });
          onViewportChange?.(next);
        }

        return;
      }

      wheelPending.current = false;
      active.arrived = phase === 'arrived';
      if (controlled) {
        onViewportChange?.(next);
      } else {
        queuePose(next);
        paintCamera();
      }
    };
  });
  const glide = (to: GraphViewport, moved = true) => {
    dropReveal();
    if (!animate || reducedMotion() || typeof requestAnimationFrame !== 'function') {
      setView(to, true, moved);
      return;
    }

    const from = currentView();
    stopFrame();
    stopWheelTimer();
    cancelGlide.current?.();
    gliding.current = { moved, arrived: false };
    cancelGlide.current = glideBetween(from, to, (next, phase) => {
      applyGlide.current?.(next, phase);
    });
  };

  const centreOfBox: GraphPoint = { x: size.width / 2, y: size.height / 2 };
  const zoomBy = (factor: number) => {
    glide(zoomAt(currentView(), factor, centreOfBox));
  };

  const applyLayout = (command: 'tidy' | 'rearrange') => {
    const next = arrange(command);
    if (next !== undefined) {
      setDisplay({ drawing: next, focus: focusState });
    }

    return next?.scene.content;
  };

  const fit = () => {
    if (!measured) {
      return;
    }

    // Only the original ring tool combines a new arrangement with a fit.
    const bounds = stays ? applyLayout('rearrange') : content;
    if (bounds !== undefined) {
      cancelPointers(box.current);
      // The whole is the person's choice where the drawing opened to be read: a new size of the box does not take it back.
      glide(fitContent(bounds, size, false), reads);
    }
  };

  const focusDrawing = () => {
    if (interacting() || gliding.current !== undefined) {
      cancelPointers(box.current);
      finishMotion();
    }

    box.current?.focus({ preventScroll: true });
  };

  const onTidy = () => {
    focusDrawing();
    applyLayout('tidy');
  };

  const onRearrange = () => {
    focusDrawing();
    applyLayout('rearrange');
  };

  const pointOf = (event: { readonly clientX: number; readonly clientY: number }): GraphPoint => {
    const rect = box.current?.getBoundingClientRect();
    return { x: event.clientX - (rect?.left ?? 0), y: event.clientY - (rect?.top ?? 0) };
  };

  /** Of the lines whose strokes for the pointer overlap at a point, the nearest. */
  const nearestEdge = (point: GraphPoint, stroke: string): string => {
    const world = toWorld(painted.current, point);
    return hit?.edgeAt(world.x, world.y, painted.current.k, zoom) ?? stroke;
  };

  const targetAt = (point: GraphPoint, target: EventTarget): GraphTarget | undefined => {
    // The nearest form wins, so a nested pill selects its own original, not the card behind it.
    if (!stays && !engineOn && target instanceof Element) {
      const part = target.closest<HTMLElement | SVGElement>(
        '[data-ov-id][data-ov-form], [data-ov-expand], [data-ov-dock-more], [data-ov-graph-edge]',
      );
      if (part !== null && camera.current?.contains(part)) {
        const { ovId, ovExpand, ovDockMore, ovGraphEdge } = part.dataset;
        if (ovGraphEdge !== undefined) {
          // A word is what it says. A stroke is as wide as the reach of its line, over those of its neighbours.
          return {
            kind: 'edge',
            id: part.localName === 'path' ? nearestEdge(point, ovGraphEdge) : ovGraphEdge,
          };
        }

        if (ovExpand !== undefined) {
          return { kind: 'pill', id: ovExpand };
        }

        if (ovDockMore !== undefined) {
          return { kind: 'dock-more', id: ovDockMore };
        }

        if (ovId !== undefined) {
          return { kind: 'node', id: ovId };
        }
      }
    }

    // SVG and host engines pick what is painted, not a later pose queued by the wheel.
    const at = painted.current;
    const world = toWorld(at, point);
    return hit?.at(
      world.x,
      world.y,
      at.k,
      stays && at.k < EDGE_LABEL_MIN_SCALE ? undefined : hitWords,
      zoom,
    );
  };

  const reveal = (around: GraphRect) => {
    if (!measured) {
      return;
    }

    const at = currentView();
    const next = revealBox(at, size, around, REVEAL_MARGIN);
    if (!sameViewport(next, at)) {
      glide(next);
    }
  };

  // Tabbing to a control inside overflow:hidden can scroll the element itself. Keep the graph's
  // origin fixed and reveal the control with the camera instead, only when it is out of view.
  const focusFrame = (element: HTMLDivElement, control: Element) => {
    focusWithin.current = true;
    element.scrollLeft = 0;
    element.scrollTop = 0;
    if (!measured || interacting() || !focusVisible(control)) {
      return;
    }

    const area = element.getBoundingClientRect();
    const at = control.getBoundingClientRect();
    if (
      at.left < area.left ||
      at.right > area.right ||
      at.top < area.top ||
      at.bottom > area.bottom
    ) {
      const start = toWorld(painted.current, { x: at.left - area.left, y: at.top - area.top });
      const end = toWorld(painted.current, { x: at.right - area.left, y: at.bottom - area.top });
      reveal({ x0: start.x, y0: start.y, x1: end.x, y1: end.y });
    }
  };

  // Only a deliberate return from the list or an opening can reveal a new target.
  // A live observation moving a card must never steal the camera.
  const revealOpened = useEffectEvent(() => {
    const failing = revealFailing.current;
    if (
      failing !== undefined &&
      view === 'graph' &&
      measured &&
      placed !== undefined &&
      !placed.byId.has(failing.stack)
    ) {
      revealFailing.current = undefined;
      // The host can move the keyboard without the canvas hearing of it, with a selection of its own.
      if (focusState === failing.member && !interacting()) {
        const target = placed.byId.get(shaped?.holder.get(failing.member) ?? failing.member);
        if (target !== undefined) {
          reveal(target.box);
          announce(target.id);
        }
      }
    }

    const request = revealRequest.current;
    if (request === undefined || view !== 'graph' || !measured) {
      return;
    }

    revealRequest.current = undefined;
    if (
      placed !== undefined &&
      focusId !== undefined &&
      focusId !== request &&
      !interacting() &&
      (anchor === undefined || placed.byId.has(anchor) || focusedEdge !== undefined)
    ) {
      const target = placed.byId.get(focusId);
      if (target !== undefined && !overlaps(inView, target.box)) {
        reveal(target.box);
      }
    }
  });
  useLayoutEffect(() => {
    if (
      (revealRequest.current === undefined && revealFailing.current === undefined) ||
      view !== 'graph' ||
      !measured
    ) {
      return undefined;
    }

    // A view change can also deliver a fresh measurement. Let that commit finish before moving.
    let cancelled = false;
    queueMicrotask(() => {
      if (!cancelled) {
        revealOpened();
      }
    });
    return () => {
      cancelled = true;
    };
  }, [view, measured, focusId, placed]);

  const moveFocus = (id: string | undefined) => {
    dropReveal();
    if (id === undefined) {
      return;
    }

    rememberFocus(id);
    setFocusEdge(undefined);
    setRing(true);
    announce(id);
    const around = placed?.byId.get(id);
    if (around !== undefined) {
      reveal(around.box);
    }
  };

  const moveFocusToEdge = (id: string | undefined) => {
    dropReveal();
    if (id === undefined || focusId === undefined) {
      return;
    }

    rememberFocus(focusId);
    focusLine(id);
    setRing(true);
    announce(focusId, id);

    const middle = focusableLines?.get(id)?.route.labelAt;
    if (middle !== undefined) {
      reveal({ x0: middle.x - 60, y0: middle.y - 30, x1: middle.x + 60, y1: middle.y + 30 });
    }
  };

  // The wheel and the touchpad pinch need listeners that may cancel the page's own scroll and zoom, which React's are not.
  const wheel = useEffectEvent((event: WheelEvent) => {
    event.preventDefault();
    zoomGesture(
      zoomAt(
        currentView(),
        wheelFactor(event.deltaY, event.deltaMode, event.ctrlKey),
        pointOf(event),
      ),
    );
  });
  const pinchStart = useEffectEvent((event: Event) => {
    event.preventDefault();
    stopWheelTimer();
    cancelGlide.current?.();
    cancelGlide.current = undefined;
    pinchBase.current = currentView();
  });
  const pinchMove = useEffectEvent((event: Event) => {
    event.preventDefault();
    const start = pinchBase.current;
    if (start !== undefined) {
      const pinch = event as PinchEvent;
      zoomGesture(zoomAt(start, pinch.scale, pointOf(pinch)));
    }
  });
  useEffect(() => {
    const element = box.current;
    if (element === null || !partInput) {
      return undefined;
    }

    const onWheel = (event: WheelEvent) => {
      wheel(event);
    };

    const onPinchStart = (event: Event) => {
      pinchStart(event);
    };

    const onPinchMove = (event: Event) => {
      pinchMove(event);
    };

    const onPinchEnd = () => {
      pinchBase.current = undefined;
      if (gesture.current === undefined) {
        settleWheel();
      }
    };

    element.addEventListener('wheel', onWheel, { passive: false });
    element.addEventListener('gesturestart', onPinchStart);
    element.addEventListener('gesturechange', onPinchMove);
    element.addEventListener('gestureend', onPinchEnd);
    return () => {
      element.removeEventListener('wheel', onWheel);
      element.removeEventListener('gesturestart', onPinchStart);
      element.removeEventListener('gesturechange', onPinchMove);
      element.removeEventListener('gestureend', onPinchEnd);
    };
  }, [view, partInput]);

  const onPointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    if ((event.pointerType === 'mouse' && event.button !== 0) || pointers.current.size >= 2) {
      return;
    }

    // A click doesn't end a wheel burst. A real drag cancels its timer when it takes over in preview.
    cancelGlide.current?.();
    cancelGlide.current = undefined;
    const point = pointOf(event);
    pointers.current.set(event.pointerId, point);
    if (typeof event.currentTarget.setPointerCapture === 'function') {
      event.currentTarget.setPointerCapture(event.pointerId);
    }

    const start = currentView();
    const [a, b] = [...pointers.current.values()];
    if (pointers.current.size === 2 && a !== undefined && b !== undefined) {
      gesture.current = {
        kind: 'pinch',
        start,
        distance: Math.hypot(a.x - b.x, a.y - b.y) || 1,
        middle: { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 },
      };
      return;
    }

    const target = targetAt(point, event.target);
    const members =
      edgesSelectable && target?.kind === 'edge' ? shaped?.bundles.get(target.id) : undefined;
    gesture.current = {
      kind: 'pan',
      pointerId: event.pointerId,
      from: point,
      start,
      moved: false,
      target: !edgesSelectable && target?.kind === 'edge' ? undefined : target,
      bundle: members !== undefined && members.length > 1 ? members : undefined,
    };
  };

  const onPointerMove = (event: ReactPointerEvent<HTMLDivElement>) => {
    const point = pointOf(event);
    if (pointers.current.has(event.pointerId)) {
      pointers.current.set(event.pointerId, point);
    }

    const current = gesture.current;
    if (current?.kind === 'pinch') {
      const [a, b] = [...pointers.current.values()];
      if (a !== undefined && b !== undefined) {
        const zoomed = zoomAt(
          current.start,
          Math.hypot(a.x - b.x, a.y - b.y) / current.distance,
          current.middle,
        );
        preview(
          panBy(zoomed, (a.x + b.x) / 2 - current.middle.x, (a.y + b.y) / 2 - current.middle.y),
        );
      }

      return;
    }

    if (current?.kind === 'pan' && current.pointerId === event.pointerId) {
      const dx = point.x - current.from.x;
      const dy = point.y - current.from.y;
      if (!current.moved && Math.hypot(dx, dy) < DRAG_THRESHOLD) {
        return;
      }

      if (!current.moved) {
        current.moved = true;
        event.currentTarget.dataset.ovDragging = 'true';
      }

      preview(panBy(current.start, dx, dy));
      return;
    }

    if (event.pointerType === 'mouse' && !interacting()) {
      const target = targetAt(point, event.target);
      setHover((before) => (sameTarget(before, target) ? before : target));
    }
  };

  const release = (event: ReactPointerEvent<HTMLDivElement>, cancelled: boolean) => {
    const current = gesture.current;
    if (!pointers.current.delete(event.pointerId)) {
      return;
    }

    if (current?.kind === 'pinch') {
      if (cancelled) {
        cancelPointers(event.currentTarget);
        finishMotion();
        return;
      }

      // Lifting one finger continues the same gesture. Never turn the other finger into a click.
      const remaining = pointers.current.entries().next().value;
      if (remaining !== undefined) {
        const [pointerId, from] = remaining;
        gesture.current = {
          kind: 'pan',
          pointerId,
          from,
          start: currentView(),
          moved: true,
          target: undefined,
          bundle: undefined,
        };
      } else {
        gesture.current = undefined;
        delete event.currentTarget.dataset.ovDragging;
        finishMotion();
      }

      return;
    }

    if (current?.kind !== 'pan' || current.pointerId !== event.pointerId) {
      return;
    }

    gesture.current = undefined;
    if (current.moved) {
      delete event.currentTarget.dataset.ovDragging;
      finishMotion();

      return;
    }

    if (
      settle.current === undefined &&
      (desired.current !== undefined || wheelPending.current || pendingSize.current !== undefined)
    ) {
      finishMotion();
    }

    if (cancelled) {
      return;
    }

    if (current.target?.kind === 'dock-more') {
      openDocked(current.target.id);
    } else if (current.target?.kind === 'pill') {
      expand(current.target.id);
    } else if (current.target?.kind === 'edge') {
      const { id } = current.target;
      if (current.bundle !== undefined) {
        const line = matchingBundle(shaped, aliases, current.bundle);
        if (line !== undefined) {
          pickLine(line);
        }
      } else if (focusableLines?.has(aliases?.get(id) ?? id)) {
        // A single press identified one exact original, even if another line now represents it.
        selectEdge(id);
      }
    } else {
      select(current.target?.id);
    }
  };

  const onDoubleClick = (event: ReactMouseEvent<HTMLDivElement>) => {
    const target = targetAt(pointOf(event), event.target);
    if (target?.kind === 'node') {
      activate(target.id);
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (
      placed === undefined ||
      event.defaultPrevented ||
      event.nativeEvent.isComposing ||
      event.altKey
    ) {
      return;
    }

    const { key } = event;
    if (event.metaKey || event.ctrlKey) {
      if (key === '+' || key === '=') {
        zoomBy(ZOOM_STEP);
      } else if (key === '-' || key === '_') {
        zoomBy(1 / ZOOM_STEP);
      } else if (key === '0') {
        fit();
      } else {
        return;
      }

      event.preventDefault();
      return;
    }

    const arrow = ARROWS[key];
    if (arrow !== undefined) {
      if (event.shiftKey) {
        const pan = {
          up: [0, PAN_STEP],
          down: [0, -PAN_STEP],
          left: [PAN_STEP, 0],
          right: [-PAN_STEP, 0],
        }[arrow];
        glide(panBy(currentView(), pan[0] ?? 0, pan[1] ?? 0));
      } else if (focusId !== undefined) {
        moveFocus(nodeInDirection(placed, focusId, arrow) ?? focusId);
      }
    } else if (key === 'n' || key === 'N' || key === 'p' || key === 'P') {
      const from = selectedPlacement?.id ?? focusId;
      if (from !== undefined) {
        moveFocus(
          stepThrough(
            neighboursOf(model, placed, from),
            focusId === from ? undefined : focusId,
            key === 'n' || key === 'N' ? 1 : -1,
          ),
        );
      }
    } else if (key === 'c' || key === 'C') {
      if (!edgesFocusable || focusId === undefined) {
        return;
      }

      const own = (rowAt?.(focusId)?.connections ?? []).map((connection) => connection.edge.id);
      moveFocusToEdge(stepThrough(own, focusedEdge, event.shiftKey ? -1 : 1));
    } else if (key === 'Home') {
      moveFocus(home);
    } else if (key === 'Enter' || key === ' ') {
      if (focusedEdge !== undefined) {
        if (!edgesSelectable) {
          return;
        }

        if (focusedOriginal !== undefined) {
          selectEdge(focusedOriginal);
        } else {
          pickLine(focusedEdge);
        }
      } else if (focusId !== undefined) {
        const opened = key === 'Enter' && focusId === selectedId && activate(focusId);
        if (!opened) {
          select(focusId);
        }
      }
    } else if (key === 'Escape') {
      if (selectedId === undefined && selectedEdgeId === undefined) {
        return;
      }

      if (selectedId !== undefined) {
        onSelect(undefined);
      }

      if (selectedEdgeId !== undefined) {
        onSelectEdge?.(undefined);
      }
    } else if (key === '+' || key === '=') {
      if (focusId !== undefined) {
        expand(focusId);
      }
    } else if (key === '-' || key === '_') {
      const last = restacks.at(-1);
      if (last === undefined) {
        return;
      }

      restack(last);
    } else if (canChangeView && (key === 'l' || key === 'L')) {
      changeView('list');
    } else {
      return;
    }

    setRing(true);
    event.preventDefault();
  };

  const frame = useMemo(
    () =>
      scene === undefined
        ? undefined
        : {
            scene,
            viewport,
            size,
            pixelRatio: typeof window === 'undefined' ? 1 : window.devicePixelRatio,
            selectedId: selectedNode,
            focusedId: focusId,
            focused: ring,
            hoveredId,
            selectedEdgeId: pickedLine,
            focusedEdgeId: focusedEdge,
            hoveredEdgeId,
            labels,
            edgeLabels,
            time,
          },
    [
      scene,
      viewport,
      size,
      selectedNode,
      focusId,
      ring,
      hoveredId,
      pickedLine,
      focusedEdge,
      hoveredEdgeId,
      labels,
      edgeLabels,
      time,
    ],
  );
  const handlers = {
    select,
    selectEdge: pickLine,
    activate,
    expand,
    hover: (id: string | undefined) => {
      setHover(id === undefined ? undefined : { kind: 'node', id });
    },
    viewport: (next: GraphViewport) => {
      dropReveal();
      setView(next, true);
    },
  };

  // A graph that waits for its first answer mounts its tools with its size, in the form that fits, and keeps their row until then.
  const toolsWait = blank && !measured && view === 'graph';
  const picker =
    view === 'graph' && !engineOn && decoration !== undefined && decoration.choices.length > 0
      ? decoration
      : undefined;
  const toolWidth =
    canvas.onLayoutChange !== undefined && canvas.onDirectionChange !== undefined
      ? FULL_TOOLS_WIDTH
      : COMPACT_WIDTH;
  const toolsCompact =
    panel ||
    (measured && size.width < toolWidth + (picker === undefined ? 0 : BOUNDARY_TOOL_WIDTH));
  const tools = (
    <div className={styles.tools}>
      {canvas.overlay && canvas.overlayAt !== 'bottom' ? (
        <div className={styles.banner} data-ov-at="top">
          {canvas.overlay}
        </div>
      ) : null}
      {view === 'graph' && (legend === undefined || !keyOpen) && tones.length > 0 ? (
        <LineKey label={WORDS.lines} entries={tones} />
      ) : null}
      {toolsWait ? (
        <div className={styles.toolRow} />
      ) : view === 'graph' || canChangeView || openElsewhere !== undefined ? (
        <GraphToolbar
          controls={{
            label: WORDS.tools,
            zoomInLabel: WORDS.zoomIn,
            zoomOutLabel: WORDS.zoomOut,
            fitLabel: stays ? WORDS.fit : WORDS.fitFlow,
            onTidy: stays ? undefined : onTidy,
            onRearrange: stays ? undefined : onRearrange,
            score: placed?.steady?.score,
            onZoomIn: () => {
              zoomBy(ZOOM_STEP);
            },
            onZoomOut: () => {
              zoomBy(1 / ZOOM_STEP);
            },
            onFit: fit,
            offered,
            openElsewhere,
            compact: toolsCompact,
            view,
            onViewChange: showViewToggle ? changeView : undefined,
            layout,
            onLayoutChange: canvas.onLayoutChange,
            direction: direction ?? 'right',
            onDirectionChange: canvas.onDirectionChange,
          }}
          boundaryPicker={
            picker === undefined ? undefined : (
              <BoundaryPicker
                compact={toolsCompact}
                choices={picker.choices}
                runs={picker.runs}
                onChange={setVisibleIds}
              />
            )
          }
        />
      ) : null}
    </div>
  );

  const bottom =
    canvas.overlay && canvas.overlayAt === 'bottom' ? (
      <div className={styles.banner} data-ov-at="bottom">
        {canvas.overlay}
      </div>
    ) : null;
  if (view === 'list' || frame === undefined) {
    return (
      <>
        <div
          ref={list}
          className={styles.listBox}
          onFocusCapture={() => {
            focusWithin.current = true;
          }}
          onBlurCapture={() => {
            focusWithin.current = false;
          }}
          onKeyDown={(event) => {
            if (
              canChangeView &&
              !event.defaultPrevented &&
              !event.metaKey &&
              !event.ctrlKey &&
              !event.altKey &&
              (event.key === 'l' || event.key === 'L')
            ) {
              event.preventDefault();
              changeView('graph');
            }
          }}
        >
          <GraphList
            label={label}
            time={time}
            rows={rows}
            kinds={kinds}
            nouns={nouns}
            pagedReason={overloaded ? listReason(canvas, shaped) : undefined}
            focusedId={focusState}
            focusedEdgeId={focusEdge?.id}
            revealId={revealed?.id}
            revealEdgeId={revealed?.edgeId}
            selectedId={selectedId}
            selectedEdgeId={selectedEdgeId}
            onSelect={select}
            onSelectEdge={edgesSelectable ? selectEdge : undefined}
            onActivate={
              !overloaded && shaped === undefined && onActivate !== undefined
                ? activate
                : onActivate
            }
            onExpand={
              !overloaded && shaped === undefined && onExpand !== undefined ? expand : onExpand
            }
          />
        </div>
        {tools}
        <div className={styles.footer}>{bottom}</div>
        <div className={styles.live} role="status" aria-live="polite" data-ov-part="status">
          {liveStatus}
        </div>
      </>
    );
  }

  return (
    <>
      <div
        ref={box}
        className={styles.viewport}
        role="group"
        aria-roledescription="graph"
        aria-label={label}
        tabIndex={0}
        // The canvas is one keyboard-operated control however large it is: its ring is its only sign of the focus.
        data-ov-full-ring=""
        data-ov-over={!edgesSelectable && hover?.kind === 'edge' ? undefined : hover?.kind}
        data-ov-compact={compact ? 'true' : undefined}
        data-ov-layout={layout}
        onKeyDown={onKeyDown}
        onFocus={(event) => {
          if (event.target === event.currentTarget) {
            focusWithin.current = true;
            if (interacting()) {
              return;
            }

            const visible = focusVisible(event.currentTarget);
            setRing(visible);
            if (visible) {
              announce(focusId, focusedEdge, focusedOriginal);
            }
          } else if (event.target.getAttribute('data-ov-part') === 'frame-toggle') {
            focusFrame(event.currentTarget, event.target);
          }
        }}
        onBlur={(event) => {
          if (
            event.target === event.currentTarget ||
            event.target.getAttribute('data-ov-part') === 'frame-toggle'
          ) {
            focusWithin.current = false;
            if (event.target === event.currentTarget) {
              dropReveal();
            }

            if (interacting()) {
              return;
            }

            setRing(false);
            setHover(undefined);
          }
        }}
        onPointerDown={partInput ? onPointerDown : undefined}
        onPointerMove={partInput ? onPointerMove : undefined}
        onPointerUp={
          partInput
            ? (event) => {
                release(event, false);
              }
            : undefined
        }
        onPointerCancel={
          partInput
            ? (event) => {
                release(event, true);
              }
            : undefined
        }
        onLostPointerCapture={
          partInput
            ? (event) => {
                release(event, true);
              }
            : undefined
        }
        onPointerLeave={
          partInput
            ? () => {
                if (!interacting()) {
                  setHover(undefined);
                }
              }
            : undefined
        }
        onDoubleClick={partInput ? onDoubleClick : undefined}
      >
        {engineOn ? (
          <EngineSurface
            ref={enginePaint}
            preview={desired}
            engine={engine}
            frame={frame}
            handlers={handlers}
            onFail={(reason) => {
              setFailed(engine);
              onEngineFailure?.(reason);
            }}
          />
        ) : (
          <div ref={camera} className={styles.camera} data-ov-camera="true" data-ov-zoom={zoom}>
            <ProgressMotionContext.Provider value={progress}>
              {blank ? null : (
                <GraphSceneView
                  scene={frame.scene}
                  motion={motion}
                  decoration={decoration}
                  nodeHover={nodeHover}
                  edgeHover={edgeHover}
                  highlight={highlight}
                  viewport={viewport}
                  size={size}
                  zoom={zoom}
                  selectedId={selectedNode}
                  selectedEdgeId={frame.selectedEdgeId}
                  focusedId={ring ? focusId : undefined}
                  focusedEdgeId={ring ? focusedEdge : undefined}
                  hoveredId={hoveredId}
                  hoveredEdgeId={hoveredEdgeId}
                  labels={labels}
                  edgeLabels={edgeLabels}
                  sublabels={sublabels}
                  detail={detail}
                  time={time}
                  onImageError={onImageError}
                />
              )}
            </ProgressMotionContext.Provider>
          </div>
        )}
        {!choosing && (nodeHover || edgeHover) ? (
          <GraphHover
            key={`${fitKey}|${time}`}
            box={box}
            scene={frame.scene}
            viewport={viewport}
            size={size}
            zoom={zoom}
            focusedId={ring ? focusId : undefined}
            focusedEdgeId={ring ? focusedEdge : undefined}
            hovered={hover}
            engine={engineOn}
            nearestEdge={nearestEdge}
            renderNodeHover={canvas.renderNodeHover}
            renderEdgeHover={canvas.renderEdgeHover}
          />
        ) : null}
      </div>
      {stays || placed === undefined || waiting === undefined ? null : (
        <WaitingView
          layout={placed}
          model={model}
          waiting={waiting}
          viewport={viewport}
          size={size}
          selected={selectedPlacement}
          selectedLabel={selectedLabel}
          onReveal={() => {
            focusDrawing();
            moveFocus(selectedPlacement?.id);
          }}
          onTidy={onTidy}
        />
      )}
      {tools}
      {legend === undefined ? null : (
        <div className={styles.key}>
          {keyOpen ? <GraphKey title={legend.title} entries={keyEntries} time={time} /> : null}
          <Button
            size="compact"
            aria-expanded={keyOpen}
            onClick={() => {
              setKeyChoice(!keyOpen);
            }}
          >
            {legend.title}
          </Button>
        </div>
      )}
      <div className={styles.footer}>
        {shaped === undefined ? null : (
          <FlowTools
            reductions={shaped.reductions}
            restacks={restacks}
            onRestack={restack}
            nouns={nouns}
            groups={focusedGroups}
            waitingLabel={waitingLabel}
            cyclesLabel={cyclesLabel}
            activity={waiting?.activity}
            onCollapse={requestGroup}
            openList={(key) => {
              changeView('list', key);
            }}
          />
        )}
        {bottom}
      </div>
      {choices === undefined ? null : (
        <div
          ref={chooser}
          className={styles.bundle}
          onFocusCapture={() => {
            focusWithin.current = true;
          }}
          onKeyDown={(event) => {
            if (event.key === 'Escape') {
              event.preventDefault();
              event.stopPropagation();
              setOpenLine(undefined);
            }
          }}
          onBlur={(event) => {
            if (
              event.relatedTarget !== null &&
              !event.currentTarget.contains(event.relatedTarget)
            ) {
              focusWithin.current = false;
              returnToGraph.current = false;
              setOpenLine(undefined);
            }
          }}
        >
          <RovingGroup
            key={choicePage}
            label={`${countText(choices.length)} merged ${edgePlural}`}
            kind="column"
            gap={4}
          >
            {choices
              .slice(choicePage * CHOICE_PAGE, (choicePage + 1) * CHOICE_PAGE)
              .map((id, index) => (
                <button
                  key={id}
                  type="button"
                  className={styles.member}
                  data-ov-edge={id}
                  aria-pressed={selectedEdgeId === id}
                  onClick={() => {
                    setOpenLine(undefined);
                    selectEdge(id, 'line');
                  }}
                >
                  {`${String(choicePage * CHOICE_PAGE + index + 1)}. ${choiceLabels!.get(id)!}`}
                </button>
              ))}
          </RovingGroup>
          {choicePages > 1 ? (
            <div className={styles.choicePages}>
              <Button
                size="row"
                disabledReason={choicePage === 0 ? words.atStart : undefined}
                onClick={() => {
                  setChoiceAt({ of: choices, page: choicePage - 1 });
                }}
              >
                {words.previousPage}
              </Button>
              <span aria-live="polite" aria-atomic="true">
                {words.listPage(choicePage + 1, choicePages)}
              </span>
              <Button
                size="row"
                disabledReason={choicePage === choicePages - 1 ? words.atEnd : undefined}
                onClick={() => {
                  setChoiceAt({ of: choices, page: choicePage + 1 });
                }}
              >
                {words.nextPage}
              </Button>
            </div>
          ) : null}
          <Button
            size="row"
            onClick={() => {
              setOpenLine(undefined);
            }}
          >
            Cancel
          </Button>
        </div>
      )}
      <div className={styles.live} role="status" aria-live="polite">
        {announcement?.text}
      </div>
      <div className={styles.live} role="status" aria-live="polite" data-ov-part="status">
        {liveStatus}
      </div>
    </>
  );
}

/**
 * A flow that waits for its worker has nothing to show yet, and the first run of the canvas's own code is most of its mount. That runs in the task after the one the
 * host mounts it in, and React stops for input and paint between its steps. Until then the canvas is its ground. A host's banner is something to show, and has one
 * place in the tree, in the body: a canvas with one does not wait.
 */
function ReadyGate({ canvas, label, root }: BodyProps) {
  const [open, setOpen] = useState(
    () =>
      canvas.layout !== 'flow' ||
      canvas.view === 'list' ||
      Boolean(canvas.overlay) ||
      layoutEngine() === undefined,
  );
  const [patience] = useState(newPatience);
  const [gate] = useState(() => patientSetter(setOpen, patience));
  const [mounted] = useState(canvas);
  if (!open && canvas !== mounted) {
    // The host updates the canvas before its first run is done: each update would start that again.
    setOpen(true);
  }

  useLayoutEffect(() => {
    gate.committed(open);
  }, [gate, open]);
  useEffect(() => {
    if (!open) {
      gate.soon(true);
    }

    return gate.stop;
  }, [gate, open]);
  return open ? (
    <ReadyBody canvas={canvas} label={label} root={root} patience={patience} />
  ) : (
    <div className={styles.tools}>
      <div className={styles.toolRow} />
    </div>
  );
}

/**
 * A graph canvas: a node and a ring for each thing and its neighbours, a line for each connection, laid out the same way for the same input and kept where it is while it changes (see `layout` and `fit`), with pan and zoom, a keyboard model, a text alternative
 * (`view="list"`), a key, and room for the banners a host draws over it. It owns the picture and what the person does to it (viewport, focus, hover), and nothing else: the data, the selection (a node or a connection), the view
 * and what the things are called (`nouns`) are the caller's, and every change goes out as a callback. Time is not its business, but a canvas that shows the past looks like it (`time`).
 *
 * Flow fits a new drawing once. Live changes leave surviving nodes and the camera in place. Tidy makes room for waiting nodes and closes holes in the current order. Re-arrange makes a new layout; Fit changes only the camera.
 *
 * A flow draws a reduced graph. Choose a count to reach the original members and connections in the list, even without a host view switch: the list opens on the first of them, whatever is selected, and selects nothing. Click a stack or summary, or press Enter, to open it. An opened stack or docked set is closed again by its command under the drawing, or `-`; the selected and failing members stay out. With `onCollapse`, the caller
 * controls which frames are closed through `groups`; selecting a member in the list keeps it in the drawing. Picking a merged line opens its original connections, a page at a time when there are many. Choose one with the arrows and Enter, or Escape to return without changing the selection.
 * After selecting a connection in the list, Enter or Space on the graph selects that same original. A long list is shown in pages, on the page of the selection or of the original the keyboard reached. If the input exceeds the drawing limits, or a flow cannot fold
 * enough nodes safely, the canvas shows the full list instead and explains why. The requested view resumes when the graph fits again.
 *
 * The part is in one of four states (`state`): `loading`, `empty`, `failed` or `ready`. A host may supply another drawing engine (`engine`) for very large graphs; it draws the scene the part makes, and when it cannot, the
 * part draws the graph itself. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon waypoints
 */
export function GraphCanvas(props: GraphCanvasProps) {
  const { label, time = 'live', overlay, overlayAt = 'top', ...rest } = props;
  const legend = props.state === 'ready' && props.legend !== undefined;
  const root = useRef<HTMLDivElement>(null);
  return (
    <div
      {...dataAttributes(rest)}
      ref={root}
      className={styles.root}
      data-ov-part="graph-canvas"
      data-ov-state={props.state}
      data-ov-time={time}
      data-ov-legend={legend ? 'true' : undefined}
      data-ov-presentation={
        props.state === 'ready' && props.layout === 'flow' ? props.presentation : undefined
      }
    >
      {props.state === 'loading' ? <LoadingBody label={label} /> : null}
      {props.state === 'empty' ? (
        <div className={styles.centred}>
          <EmptyState
            icon={props.icon ?? 'waypoints'}
            title={props.title}
            hint={props.hint}
            action={props.action}
            compact
          />
        </div>
      ) : null}
      {props.state === 'failed' ? (
        <div className={styles.centred}>
          <Notice
            tone="error"
            live="alert"
            title={props.title}
            actions={
              <Button size="compact" onClick={props.onRetry}>
                {WORDS.retry}
              </Button>
            }
          >
            {props.message}
          </Notice>
        </div>
      ) : null}
      {props.state === 'ready' ? <ReadyGate canvas={props} label={label} root={root} /> : null}
      {props.state !== 'ready' && overlay ? (
        <div className={styles.overlay} data-ov-at={overlayAt}>
          {overlay}
        </div>
      ) : null}
    </div>
  );
}
