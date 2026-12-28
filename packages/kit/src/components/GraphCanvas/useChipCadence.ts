import { useLayoutEffect, useState } from 'react';
import type { GraphScene, GraphSceneNode } from './engine';
import { sameChips } from './scene';
import type { GraphChip } from './types';

/** One card repaints its chips at most four times a second. */
const PAINT_INTERVAL = 250;

/** A card whose latest chips wait for its own clock: its place in the source's nodes, what to show meanwhile, and when it may paint. */
type Held = { readonly index: number; readonly node: GraphSceneNode; readonly due: number };
type Paint = {
  readonly source: GraphScene;
  readonly shown: GraphScene;
  readonly held: readonly Held[];
  /** The earliest `due` of `held`, or `Infinity` at rest. */
  readonly due: number;
  /** The first moment each card painted since pacing began may paint again. */
  readonly deadlines: ReadonlyMap<string, number> | undefined;
};

// A missing fact is a gap, not a slow update. Withdraw only the missing chips immediately; all
// replacements, additions and changes of order still share one budget for the entire card.
function surviving(
  before: readonly GraphChip[] | undefined,
  after: readonly GraphChip[],
): readonly GraphChip[] | undefined {
  if (before === undefined || before.every((chip, index) => after[index]?.id === chip.id)) {
    return before;
  }

  const ids = new Set(after.map((chip) => chip.id));
  const kept = before.filter((chip) => ids.has(chip.id));
  return kept.length === before.length ? before : kept.length === 0 ? undefined : kept;
}

/** Reuse the immutable card (or whole scene) when only the held field changed. */
function sameExcept<T extends Record<string, unknown>>(a: T, b: T, except: keyof T): boolean {
  for (const key in a) {
    if (key !== except && a[key] !== b[key]) {
      return false;
    }
  }

  for (const key in b) {
    if (key !== except && !(key in a)) {
      return false;
    }
  }

  return true;
}

function withHeld(source: GraphScene, held: readonly Held[]): GraphScene {
  if (held.length === 0) {
    return source;
  }

  const nodes = source.nodes.slice();
  for (const { index, node } of held) {
    nodes[index] = node;
  }

  return { ...source, nodes };
}

/** Project just the chip rows over the current scene. The first drawing needs no scheduled work. */
function project(source: GraphScene, before: Paint | undefined): Paint {
  if (before === undefined) {
    return { source, shown: source, held: [], due: Infinity, deadlines: undefined };
  }

  if (source.nodes === before.source.nodes) {
    return {
      ...before,
      source,
      shown: before.held.length === 0 ? source : { ...source, nodes: before.shown.nodes },
    };
  }

  const prior = before.shown.nodes;
  let same = prior.length === source.nodes.length;
  let byId: Map<string, GraphSceneNode> | undefined;
  let deadlines: Map<string, number> | undefined;
  const held: Held[] = [];
  let due = Infinity;
  for (let index = 0; index < source.nodes.length; index += 1) {
    const node = source.nodes.at(index)!;
    const previous = prior.at(index);
    const deadline = before.deadlines?.get(node.id);
    if (deadline !== undefined) {
      deadlines ??= new Map();
      deadlines.set(node.id, deadline);
    }

    if (node === previous) {
      continue;
    }

    let shown = node;
    // A card with no chips, or none it can still draw, has nothing to pace: a stale or removed fact hides at once.
    if (node.chips !== undefined && node.chips.length > 0) {
      // The common paint-only observation keeps order. Only a structural edit needs an index.
      let card = previous;
      if (card?.id !== node.id) {
        byId ??= new Map(prior.map((entry) => [entry.id, entry]));
        card = byId.get(node.id);
      }

      if (card !== undefined && !sameChips(card.chips, node.chips)) {
        const chips = surviving(card.chips, node.chips);
        if (chips === card.chips || !sameChips(chips, node.chips)) {
          shown =
            chips === card.chips && sameExcept(card, node, 'chips') ? card : { ...node, chips };
          held.push({ index, node: shown, due: deadline ?? 0 });
          due = Math.min(due, deadline ?? 0);
        }
      }
    }

    same &&= shown === previous;
  }

  const shown =
    same && sameExcept(before.shown, source, 'nodes') ? before.shown : withHeld(source, held);
  return { source, shown, held, due, deadlines };
}

/** One frame releases every eligible card from the latest observation, not a queue of old values. */
function release(before: Paint, now: number): Paint {
  const deadlines = new Map(before.deadlines);
  const held: Held[] = [];
  let due = Infinity;
  for (const entry of before.held) {
    if (entry.due <= now) {
      deadlines.set(entry.node.id, now + PAINT_INTERVAL);
    } else {
      due = Math.min(due, entry.due);
      held.push(entry);
    }
  }

  return { source: before.source, shown: withHeld(before.source, held), held, due, deadlines };
}

/**
 * Pace the chip rows of a flow's cards. A card repaints its chips at most once per frame and four times a second, however many sources feed it:
 * its newest row waits for the card's own clock, any row it replaced before the paint is never drawn, and every other change of the scene
 * (geometry, status, findings, another card's own clock aside) is drawn at once. A fact that goes missing is withdrawn at once, because a gap is a gap and not a slow update.
 * With `active` false (a list, rings, a history) the scene is drawn as it comes and every pending row is dropped. The only wakeup is one timeout or frame
 * while a row waits, so a canvas at rest holds no timer.
 */
export function useChipCadence(
  scene: GraphScene | undefined,
  active: boolean,
): GraphScene | undefined {
  const source = active ? scene : undefined;
  const [previous, setPaint] = useState<Paint>();
  let paint = previous;
  if (previous?.source !== source) {
    paint = source === undefined ? undefined : project(source, previous);
    setPaint(paint);
  }

  // A burst can replace every pending value without restarting the wakeup. There is at most one
  // timeout or frame for this canvas, and none after the last pending row has been painted.
  const due = paint?.due ?? Infinity;
  useLayoutEffect(() => {
    if (due === Infinity) {
      return undefined;
    }

    let frame: number | undefined;
    let timer: number | undefined;
    const queue = () => {
      frame = requestAnimationFrame(() => {
        // The timer says that `due` has come, even where a coarse clock still reads earlier. A row never waits for the next update.
        const now = Math.max(performance.now(), due);
        setPaint((current) =>
          current !== undefined && current.due <= now ? release(current, now) : current,
        );
      });
    };

    const delay = due - performance.now();
    if (delay > 0) {
      timer = window.setTimeout(queue, Math.ceil(delay));
    } else {
      queue();
    }

    return () => {
      window.clearTimeout(timer);
      if (frame !== undefined) {
        cancelAnimationFrame(frame);
      }
    };
  }, [due]);
  return paint?.shown ?? scene;
}
