/**
 * Where a handle goes: the keyboard model as plain functions over counts of microseconds, and the one rule that keeps a
 * handle out of the places the caller forbade. The instant a handle is moved to is a plain `bigint`; nothing here reads a clock.
 */
import type { Band } from './coverage';
import { MICROS, clamp } from './instant';

/** One thing a key does to a handle. */
export type Move =
  | 'step-back'
  | 'step-forward'
  | 'ten-back'
  | 'ten-forward'
  | 'day-back'
  | 'day-forward'
  | 'change-back'
  | 'change-forward'
  | 'start'
  | 'end';

export type KeyInfo = {
  readonly key: string;
  readonly shiftKey: boolean;
  readonly altKey: boolean;
  readonly ctrlKey: boolean;
  readonly metaKey: boolean;
};

/**
 * The move a key makes, or `undefined` for a key that is not the handle's. Arrows step by one bucket (ten with Shift, the previous or
 * next change with Alt); the Page keys step by a day, as a slider's do (Page Up goes to a later time); Home goes to the start of the
 * record and End to now. A chord with Control or Command is the browser's.
 */
export function moveOfKey(event: KeyInfo): Move | undefined {
  if (event.ctrlKey || event.metaKey) {
    return undefined;
  }

  switch (event.key) {
    case 'ArrowLeft':
    case 'ArrowDown':
      return event.altKey
        ? event.key === 'ArrowLeft'
          ? 'change-back'
          : undefined
        : event.shiftKey
          ? 'ten-back'
          : 'step-back';
    case 'ArrowRight':
    case 'ArrowUp':
      return event.altKey
        ? event.key === 'ArrowRight'
          ? 'change-forward'
          : undefined
        : event.shiftKey
          ? 'ten-forward'
          : 'step-forward';
    case 'PageDown':
      return 'day-back';
    case 'PageUp':
      return 'day-forward';
    case 'Home':
      return 'start';
    case 'End':
      return 'end';
    default:
      return undefined;
  }
}

export type MoveContext = {
  /** The lowest instant a handle can stand at: the start of the range. */
  readonly lowest: bigint;
  /** The highest: the end of the range, or now when that comes first. */
  readonly highest: bigint;
  /** What one arrow press moves: one bucket. */
  readonly step: bigint;
  /** Where Home goes: where the record begins, else the start of the range. */
  readonly start: bigint;
  readonly bands: readonly Band[] | undefined;
  readonly allowGaps: boolean;
  readonly allowBeforeStart: boolean;
  /** The change before or after an instant, if there is one. */
  readonly changeAt:
    | ((from: bigint, direction: 'previous' | 'next') => bigint | undefined)
    | undefined;
};

/** The band that forbids standing at `instant`, if the caller forbade one there. */
function forbiddenAt(instant: bigint, context: MoveContext): Band | undefined {
  if (context.bands === undefined || (context.allowGaps && context.allowBeforeStart)) {
    return undefined;
  }

  for (const band of context.bands) {
    if (band.from > instant) {
      break;
    }

    const forbidden =
      (band.kind === 'not-observed' && !context.allowGaps) ||
      (band.kind === 'before-start' && !context.allowBeforeStart);
    if (forbidden && (instant < band.to || (instant === band.to && band.to === context.highest))) {
      return band;
    }
  }

  return undefined;
}

/**
 * The nearest instant to `target` where a handle may stand, searching the way it is moving: forward (`1`) to the end of a forbidden
 * band, backward (`-1`) to just before it, or either way, the nearer (`0`, a pointer). A band that runs to the end of the range has
 * no far edge on the way, so the handle stops at the near one. `undefined` when there is no place at all.
 */
export function settle(
  target: bigint,
  direction: -1 | 0 | 1,
  context: MoveContext,
): bigint | undefined {
  let at = clamp(target, context.lowest, context.highest);
  for (let guard = 0; guard < 4096; guard += 1) {
    const band = forbiddenAt(at, context);
    if (band === undefined) {
      return at;
    }

    const before = band.from - 1n;
    const after = band.to;
    const canGoBefore = before >= context.lowest;
    const canGoAfter =
      after < context.highest ||
      (after === context.highest && forbiddenAt(after, context) === undefined);
    let towardBefore: boolean;
    if (direction < 0) {
      towardBefore = canGoBefore || !canGoAfter;
    } else if (direction > 0) {
      towardBefore = !canGoAfter && canGoBefore;
    } else {
      towardBefore = canGoBefore && (!canGoAfter || target - before <= after - target);
    }

    if (towardBefore ? !canGoBefore : !canGoAfter) {
      return undefined;
    }

    at = towardBefore ? before : after;
  }

  return undefined;
}

/**
 * Where `move` takes a handle that stands at `current`. The result is inside the range and out of every place the caller forbade;
 * when there is nowhere to go the handle stays (`current`). `undefined` only for a jump to a change when there is none.
 */
export function targetOf(move: Move, current: bigint, context: MoveContext): bigint | undefined {
  let raw: bigint;
  let direction: -1 | 1 = 1;
  switch (move) {
    case 'step-back':
      raw = current - context.step;
      direction = -1;
      break;
    case 'step-forward':
      raw = current + context.step;
      break;
    case 'ten-back':
      raw = current - 10n * context.step;
      direction = -1;
      break;
    case 'ten-forward':
      raw = current + 10n * context.step;
      break;
    case 'day-back':
      raw = current - MICROS.day;
      direction = -1;
      break;
    case 'day-forward':
      raw = current + MICROS.day;
      break;
    case 'change-back':
    case 'change-forward': {
      const found = context.changeAt?.(current, move === 'change-back' ? 'previous' : 'next');
      if (found === undefined) {
        return undefined;
      }

      raw = found;
      direction = move === 'change-back' ? -1 : 1;
      break;
    }

    case 'start':
      return settle(context.start, 1, context) ?? current;
    case 'end':
      return settle(context.highest, -1, context) ?? current;
  }

  const settled = settle(raw, direction, context) ?? current;
  // A forbidden band that holds the handle itself must not turn a step back into a step forward.
  return direction < 0
    ? settled > current
      ? current
      : settled
    : settled < current
      ? current
      : settled;
}
