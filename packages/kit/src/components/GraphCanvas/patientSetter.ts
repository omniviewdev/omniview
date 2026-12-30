import { startTransition } from 'react';

/** How long a value may wait for its transition, in ms. */
export const OVERDUE_MS = 250;
/** How long after a value was overdue the values of the canvas are set without a transition, in ms. */
export const LATE_MS = 5000;

/** What the setters of one canvas share: a page too busy for one transition is too busy for the next, and a drawing needs several in turn. */
export type Patience = { lateUntil: number };

export const newPatience = (): Patience => ({ lateUntil: 0 });

export type PatientSetter<T> = {
  /** Sets the value in a transition: React stops for input and paint while it renders, and starts again after every other update. A value that is not committed in time is set outside one. */
  readonly soon: (value: T) => void;
  /** Sets the value outside a transition, over any that waits. */
  readonly now: (value: T) => void;
  /** Tells what was just committed: the newest value no longer waits, and after an older one the time of the newest starts again. */
  readonly committed: (value: T) => void;
  readonly stop: () => void;
};

/**
 * Sets a state in transitions, for a bounded time. On a page that is updated faster than it can render, each update would start the transition again for the 5 s until
 * React gives up on it. The time runs from the first value that waits, or from the last commit, and not from the newest value; then the newest is set.
 */
export function patientSetter<T>(set: (value: T) => void, patience: Patience): PatientSetter<T> {
  let waiting: { value: T; timer: ReturnType<typeof setTimeout> } | undefined;
  const stop = () => {
    clearTimeout(waiting?.timer);
    waiting = undefined;
  };

  const now = (value: T) => {
    stop();
    set(value);
  };

  const overdue = () =>
    setTimeout(() => {
      patience.lateUntil = performance.now() + LATE_MS;
      now(waiting!.value);
    }, OVERDUE_MS);

  return {
    soon: (value) => {
      if (performance.now() < patience.lateUntil) {
        now(value);
        return;
      }

      startTransition(() => {
        set(value);
      });
      if (waiting !== undefined) {
        waiting.value = value;
        return;
      }

      waiting = { value, timer: overdue() };
    },
    now,
    committed: (value) => {
      if (waiting === undefined) {
        return;
      }

      clearTimeout(waiting.timer);
      if (waiting.value === value) {
        waiting = undefined;
      } else {
        // The page gets through its values, if behind the newest one.
        waiting.timer = overdue();
      }
    },
    stop,
  };
}
