import { DURATIONS } from '../../generated/tokenNames';
import type { GraphRect, GraphScene, GraphSceneEdge, GraphSceneNode } from './engine';
import { compare, sameStatus, type GraphModel } from './model';
import { orderedGroups } from './shape';
import type { GraphGroup } from './types';

export type MotionIntent = 'live' | 'tidy' | 'rearrange' | 'collapse' | 'expand';

/** Only the drawn projection and its explicit identity links. Never match on labels, positions or synthetic id prefixes. */
export type MotionScene = {
  readonly scene: GraphScene;
  /** Original id to the innermost drawn placement frame. */
  readonly placement?: ReadonlyMap<string, string> | undefined;
  readonly groupForSummary?: ReadonlyMap<string, string> | undefined;
  /** Explicit old to new original ids, if the source knows a replacement. */
  readonly replacements?: ReadonlyMap<string, string> | undefined;
};

type Options = {
  readonly enabled: boolean;
  /** Either reduced-motion gate is closed (`reducedMotion`): every step is instant. */
  readonly reduced?: boolean;
  /** Time remaining for a coalesced batch, including any pulse. */
  readonly budgetMs?: number;
};

type Target = 'node' | 'edge' | 'group';
type Stage = 'exit' | 'move' | 'enter' | 'status';
type Travel = {
  readonly kind: 'move' | 'ghost' | 'join' | 'leave';
  readonly dx: number;
  readonly dy: number;
  readonly scaleX?: number;
  readonly scaleY?: number;
  readonly fromX?: number;
  readonly fromY?: number;
  readonly distance?: number;
};

type Effect = {
  stage: Stage;
  kind: Travel['kind'] | 'exit' | 'enter' | 'draw' | 'status' | 'pulse' | 'fade-in' | 'fade-out';
  target: Target;
  id: string;
  delay: number;
  duration: number;
  dx: number;
  dy: number;
  scaleX: number;
  scaleY: number;
  fromX: number;
  fromY: number;
};

/** Centre-relative transforms in graph units. Exit, join and ghost act on the old picture; a ghost starts at fromX/fromY. */
export type MotionEffect = Readonly<Effect>;
export type MotionPlan = {
  readonly mode: 'instant' | 'fade' | 'full';
  /** Supersedes an active sequence. A no-op projection, in contrast, can leave it running. */
  readonly overLimit?: true;
  readonly duration: number;
  readonly moving: number;
  readonly effects: readonly MotionEffect[];
};

export const MAX_MOTION_MS = DURATIONS.pulse;
export const MAX_MOVING = 60;
const MAX_CHANGES = 150;
const GHOST_MS = 300;
const REST: MotionPlan = { mode: 'instant', duration: 0, moving: 0, effects: [] };
const OVER_LIMIT: MotionPlan = { ...REST, overLimit: true };

/**
 * Each drawn card's nearest `placement` frame, by original id: what makes a transfer between two hosts a travelling ghost and not just a card that left and a card that came. A label, a scope or a
 * line is not a placement: only the real frame that holds the card counts, also when a custom frame is nested inside it. Nothing for a stack or a summary, and nothing at all without a placement frame.
 */
export function placementFrames(
  model: GraphModel,
  groups: readonly GraphGroup[],
): ReadonlyMap<string, string> | undefined {
  if (!groups.some((group) => group.kind === 'placement')) {
    return undefined;
  }

  const frames = new Map(orderedGroups(groups).map((group) => [group.id, group]));
  let placement: Map<string, string> | undefined;
  for (const node of model.nodes) {
    if (node.groupId === undefined || node.form === 'stack' || node.form === 'summary') {
      continue;
    }

    let frame = frames.get(node.groupId);
    while (frame !== undefined && frame.kind !== 'placement') {
      frame = frame.parentId === undefined ? undefined : frames.get(frame.parentId);
    }

    if (frame !== undefined) {
      (placement ??= new Map()).set(node.id, frame.id);
    }
  }

  return placement;
}

/** Only the latest scene is pending. A later observation must not erase the command that moved its surviving nodes. */
export function coalesceIntent(
  pending: MotionIntent | undefined,
  next: MotionIntent,
): MotionIntent {
  return next === 'live' ? (pending ?? next) : next;
}

type Node = Pick<
  GraphSceneNode,
  'id' | 'form' | 'box' | 'x' | 'y' | 'state' | 'status' | 'rollup' | 'failures' | 'members'
>;
type Index = {
  readonly nodes: ReadonlyMap<string, Node>;
  readonly frames: ReadonlyMap<string, GraphRect>;
  readonly summaries: ReadonlyMap<string, Node>;
};
type Change = {
  readonly target: Target;
  readonly id: string;
  readonly side: 'old' | 'new' | 'both' | 'replace';
  readonly travel?: Travel | undefined;
  readonly fade?: boolean;
  readonly ink?: boolean;
  readonly pulse?: boolean;
};

function centreX(box: GraphRect): number {
  return (box.x0 + box.x1) / 2;
}

function centreY(box: GraphRect): number {
  return (box.y0 + box.y1) / 2;
}

/** The overflow pill is a count, not another leaf. Never consult unpainted originals for ink. */
function index({ scene, groupForSummary }: MotionScene): Index {
  const nodes = new Map<string, Node>();
  const summaries = new Map<string, Node>();
  const frames = new Map<string, GraphRect>();
  for (const group of scene.groups ?? []) {
    frames.set(group.id, group.box);
  }

  for (const node of scene.nodes) {
    nodes.set(node.id, node);
    if (node.form === 'summary' && node.state === 'group' && node.members !== undefined) {
      const group = groupForSummary?.get(node.id);
      if (group !== undefined) {
        summaries.set(group, node);
      }
    }

    for (let i = 0; i < (node.dockedVisuals?.length ?? 0); i += 1) {
      const leaf = node.docked!.at(i)!;
      const box = node.dockedBoxes!.at(i)!;
      nodes.set(leaf.id, {
        id: leaf.id,
        state: leaf.state,
        form: 'pill',
        box,
        x: centreX(box),
        y: centreY(box),
        ...(leaf.status === undefined ? undefined : { status: leaf.status }),
      });
    }
  }

  return { nodes, frames, summaries };
}

/** Only additions and removals can cross a fold. Status-only updates need not visit thousands of hidden members. */
function holders(view: Index): ReadonlyMap<string, Node> {
  const result = new Map<string, Node>();
  for (const node of view.nodes.values()) {
    if (node.state === 'group' && node.members !== undefined) {
      for (const member of node.members) {
        if (member.state === 'present') {
          result.set(member.id, node);
        }
      }
    }
  }

  return result;
}

function resize(old: GraphRect, next: GraphRect): Travel | undefined {
  const dx = centreX(old) - centreX(next);
  const dy = centreY(old) - centreY(next);
  const width = old.x1 - old.x0;
  const height = old.y1 - old.y0;
  const w = next.x1 - next.x0;
  const h = next.y1 - next.y0;
  const distance = Math.max(Math.hypot(dx, dy), Math.abs(width - w), Math.abs(height - h));
  return distance === 0
    ? undefined
    : { kind: 'move', dx, dy, scaleX: width / w, scaleY: height / h, distance };
}

/** Steady placement can keep the original card fixed. Travel between the two actual frames, not between its identical coordinates. */
function transfer(
  old: Node,
  next: Node,
  before: MotionScene,
  after: MotionScene,
  a: Index,
  b: Index,
): Travel | undefined {
  if (old.state !== 'present' || next.state !== 'present') {
    return undefined;
  }

  const from = before.placement?.get(old.id);
  const to = after.placement?.get(next.id);
  if (from === undefined || to === undefined || from === to) {
    return undefined;
  }

  const start = a.frames.get(from);
  const end = b.frames.get(to);
  if (start === undefined || end === undefined) {
    return undefined;
  }

  return {
    kind: 'ghost',
    fromX: centreX(start) - old.x,
    fromY: centreY(start) - old.y,
    dx: centreX(end) - old.x,
    dy: centreY(end) - old.y,
  };
}

function current(node: Node | undefined): node is Node {
  return (
    node !== undefined &&
    (node.state === 'present' || (node.state === 'group' && node.members !== undefined))
  );
}

function inkChanged(old: Node, next: Node): boolean {
  return (
    current(old) &&
    current(next) &&
    (!sameStatus(old.status, next.status) ||
      old.members?.length !== next.members?.length ||
      old.rollup?.role !== next.rollup?.role ||
      old.rollup?.affected !== next.rollup?.affected ||
      old.rollup?.moving !== next.rollup?.moving ||
      old.rollup?.total !== next.rollup?.total ||
      old.failures?.role !== next.failures?.role ||
      old.failures?.count !== next.failures?.count)
  );
}

function lineInk(edge: GraphSceneEdge, view: Index) {
  if (
    edge.state !== 'present' ||
    edge.weak ||
    !current(view.nodes.get(edge.from)) ||
    !current(view.nodes.get(edge.to))
  ) {
    return false;
  }

  const role = edge.status?.role;
  return role === 'error' || role === 'attention' ? role : undefined;
}

function lineChanges(
  changes: Change[],
  before: GraphScene,
  after: GraphScene,
  a: Index,
  b: Index,
): void {
  if (before.edges === after.edges) {
    return;
  }

  const remaining = new Map<string, GraphSceneEdge>();
  for (const edge of before.edges) {
    remaining.set(edge.id, edge);
  }

  for (const edge of after.edges) {
    const { id } = edge;
    const old = remaining.get(id);
    remaining.delete(id);
    if (old === edge) {
      continue;
    }

    if (old === undefined) {
      changes.push({ target: 'edge', id, side: 'new' });
    } else if (old.from !== edge.from || old.to !== edge.to) {
      changes.push({ target: 'edge', id, side: 'replace' });
    } else if (old.status?.role !== edge.status?.role) {
      const from = lineInk(old, a);
      const to = lineInk(edge, b);
      if (from !== false && to !== false && from !== to) {
        changes.push({ target: 'edge', id, side: 'both', ink: true });
      }
    }

    if (changes.length > MAX_CHANGES) {
      return;
    }
  }

  for (const id of remaining.keys()) {
    changes.push({ target: 'edge', id, side: 'old' });
    if (changes.length > MAX_CHANGES) {
      return;
    }
  }
}

/** Compare the last committed target with the final coalesced scene. Intermediate additions that vanished have no representation here. */
export function planMotion(
  before: MotionScene,
  after: MotionScene,
  intent: MotionIntent,
  options: Options,
): MotionPlan {
  const budget = Math.min(MAX_MOTION_MS, options.budgetMs ?? MAX_MOTION_MS);
  if (
    !options.enabled ||
    options.reduced === true ||
    !(budget > 0) ||
    (before.scene === after.scene && before.placement === after.placement) ||
    (before.scene.nodes.length > 0 && before.scene.nodes[0]?.form === undefined) ||
    (after.scene.nodes.length > 0 && after.scene.nodes[0]?.form === undefined)
  ) {
    return REST;
  }

  const a = index(before);
  const b = index(after);
  const changes: Change[] = [];
  let newHolders: ReadonlyMap<string, Node> | undefined;
  let oldHolders: ReadonlyMap<string, Node> | undefined;
  for (const [id, old] of a.nodes) {
    const next = b.nodes.get(id);
    if (next === undefined) {
      const into = old.state === 'present' ? (newHolders ??= holders(b)).get(id) : undefined;
      const replacement = after.replacements?.get(id);
      const target =
        replacement === undefined || a.nodes.has(replacement)
          ? undefined
          : b.nodes.get(replacement);
      const travel =
        into?.form === 'stack'
          ? { kind: 'join' as const, dx: into.x - old.x, dy: into.y - old.y }
          : target === undefined
            ? undefined
            : transfer(old, target, before, after, a, b);
      const fade =
        (intent === 'collapse' && into?.form === 'summary') ||
        (intent === 'expand' && old.form === 'summary');
      changes.push({ target: 'node', id, side: 'old', travel, fade });
    } else if ((old.members === undefined) !== (next.members === undefined)) {
      changes.push({ target: 'node', id, side: 'replace' });
    } else {
      let travel = transfer(old, next, before, after, a, b);
      if (travel === undefined && intent !== 'live' && (old.x !== next.x || old.y !== next.y)) {
        travel = { kind: 'move', dx: old.x - next.x, dy: old.y - next.y };
      }

      const ink = old !== next && inkChanged(old, next);
      if (travel !== undefined || ink) {
        const role = next.rollup?.role ?? next.status?.role;
        const pulse =
          ink &&
          (role === 'error' || role === 'attention') &&
          role !== (old.rollup?.role ?? old.status?.role);
        changes.push({ target: 'node', id, side: 'both', travel, ink, pulse });
      }
    }

    if (changes.length > MAX_CHANGES) {
      return OVER_LIMIT;
    }
  }

  for (const [id, node] of b.nodes) {
    if (a.nodes.has(id)) {
      continue;
    }

    const from = node.state === 'present' ? (oldHolders ??= holders(a)).get(id) : undefined;
    let travel: Travel | undefined;
    if (from?.form === 'stack') {
      travel = { kind: 'leave', dx: from.x - node.x, dy: from.y - node.y };
    } else if (intent === 'collapse' && node.form === 'summary') {
      const group = after.groupForSummary?.get(id);
      const frame = group === undefined || b.frames.has(group) ? undefined : a.frames.get(group);
      if (frame !== undefined) {
        travel = resize(frame, node.box!);
      }
    }

    changes.push({
      target: 'node',
      id,
      side: 'new',
      travel,
      fade: intent === 'expand' && from?.form === 'summary',
    });
    if (changes.length > MAX_CHANGES) {
      return OVER_LIMIT;
    }
  }

  if (intent !== 'live') {
    for (const [id, frame] of b.frames) {
      const previous = a.frames.get(id);
      const summary = intent === 'expand' ? a.summaries.get(id) : undefined;
      const box = previous ?? summary?.box;
      const travel = box === undefined ? undefined : resize(box, frame);
      if (travel !== undefined) {
        changes.push({
          target: 'group',
          id,
          side: previous === undefined ? 'new' : 'both',
          travel,
        });
        if (changes.length > MAX_CHANGES) {
          return OVER_LIMIT;
        }
      }
    }
  }

  lineChanges(changes, before.scene, after.scene, a, b);
  return changes.length > MAX_CHANGES
    ? OVER_LIMIT
    : changes.length === 0
      ? REST
      : schedule(changes, budget);
}

const order: Readonly<Record<Stage, number>> = { exit: 0, move: 1, enter: 2, status: 3 };

function byStage(a: Effect, b: Effect): number {
  return (
    order[a.stage] - order[b.stage] ||
    compare(a.id, b.id) ||
    compare(a.target, b.target) ||
    Number(a.kind === 'pulse') - Number(b.kind === 'pulse')
  );
}

/** At 200 graph units (about one card pitch), use the kit's normal move time. */
function moveTime(travel: Travel): number {
  const distance = travel.distance ?? Math.hypot(travel.dx, travel.dy);
  return Math.min(300, Math.round(200 + (distance * (DURATIONS.move - 200)) / 200));
}

function schedule(changes: readonly Change[], budget: number): MotionPlan {
  const effects: Effect[] = [];
  const spans = { exit: 0, move: 0, enter: 0, status: 0 };
  let moving = 0;
  let pulse = false;
  function add(
    { id, target }: Change,
    stage: Stage,
    kind: Effect['kind'],
    duration: number,
    travel?: Travel,
  ) {
    const scale =
      kind === 'exit' || kind === 'enter' || kind === 'join' || kind === 'leave' ? 0.96 : 1;
    effects.push({
      id,
      target,
      stage,
      kind,
      delay: 0,
      duration,
      dx: travel?.dx ?? 0,
      dy: travel?.dy ?? 0,
      scaleX: travel?.scaleX ?? scale,
      scaleY: travel?.scaleY ?? scale,
      fromX: travel?.fromX ?? 0,
      fromY: travel?.fromY ?? 0,
    });
    if (kind === 'pulse') {
      pulse = true;
    } else {
      spans[stage] = Math.max(spans[stage], duration);
      if (kind !== 'status' && kind !== 'fade-in' && kind !== 'fade-out') {
        moving += 1;
      }
    }
  }

  if (changes.length <= MAX_MOVING) {
    for (const change of changes) {
      const { side, travel, fade } = change;
      if (side === 'replace' || (side === 'old' && travel?.kind !== 'join')) {
        add(change, 'exit', fade ? 'fade-out' : 'exit', DURATIONS.exit);
      }

      if (travel !== undefined) {
        switch (travel.kind) {
          case 'join':
            add(change, 'exit', 'join', DURATIONS.exit, travel);
            break;
          case 'leave':
            add(change, 'enter', 'leave', DURATIONS.short, travel);
            break;
          case 'ghost':
            add(change, 'move', 'ghost', GHOST_MS, travel);
            break;
          case 'move':
            add(change, 'move', 'move', moveTime(travel), travel);
            break;
        }
      }

      if (side === 'replace' || (side === 'new' && travel === undefined)) {
        add(
          change,
          'enter',
          change.target === 'edge' ? 'draw' : fade ? 'fade-in' : 'enter',
          DURATIONS.short,
        );
      }

      if (change.ink) {
        add(change, 'status', 'status', DURATIONS.short);
      }

      if (change.pulse) {
        add(change, 'status', 'pulse', budget);
      }
    }
  }

  // A replacement can move two pictures of one id. Downgrade the entire batch rather than animating an arbitrary prefix.
  if (changes.length > MAX_MOVING || moving > MAX_MOVING) {
    effects.length = 0;
    const duration = Math.min(DURATIONS.short, budget);
    for (const change of changes) {
      if (change.side !== 'new') {
        add(change, 'exit', 'fade-out', duration);
      }

      if (change.side !== 'old') {
        add(change, 'enter', 'fade-in', duration);
      }
    }

    return { mode: 'fade', duration, moving: 0, effects: effects.sort(byStage) };
  }

  // Compress the shared stage boundaries, not each object's own timeline. The pulse starts at zero and never extends the deadline.
  const offsets = {
    exit: 0,
    move: spans.exit,
    enter: spans.exit + spans.move,
    status: spans.exit + spans.move + spans.enter,
  };
  const total = offsets.status + spans.status;
  const length = Math.min(total, budget);
  for (const effect of effects) {
    if (effect.kind !== 'pulse') {
      const offset = offsets[effect.stage];
      const end = Math.min(length, ((offset + effect.duration) * length) / total);
      effect.delay = (offset * length) / total;
      effect.duration = end - effect.delay;
    }
  }

  return {
    mode: 'full',
    duration: pulse ? budget : length,
    moving,
    effects: effects.sort(byStage),
  };
}
