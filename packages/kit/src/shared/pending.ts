import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState } from 'react';

/**
 * Whether the collection a toolbar belongs to has nothing to work on yet (its rows are on their way). A `DataView` provides it from its `loading` state, so the controls in its toolbar
 * (a search, a filter bar) are unavailable without the caller passing it to each; a control's own `pending` prop wins where it is given.
 */
export const PendingContext = createContext(false);

/** The pending state of a control: its own prop, else the collection's. */
export function usePending(own: boolean | undefined): boolean {
  const inherited = useContext(PendingContext);
  return own ?? inherited;
}

/** How long a wait runs before its indicator shows: the stylesheets' 250 ms, as one constant. A load that is quicker never shows one. */
export const PENDING_DELAY_MS = 250;

/** How long a skeleton takes to fade in (`reveal.module.css`): one that has begun to show stays for as long. */
export const PENDING_FADE_MS = 150;

/** How long a standalone indicator, once shown, stays: it is not drawn for a blink and gone. */
export const PENDING_MIN_VISIBLE_MS = 300;

/** How long a wait runs before it is called slow ("Still loading…"); also how long a command is busy before its icon becomes the loader. */
export const SLOW_PENDING_MS = 1000;

/** A stable source of raw pending edges. Subscribing does not itself render: `usePendingVisible` publishes only visible changes. */
export type PendingSource = {
  readonly getSnapshot: () => boolean;
  readonly subscribe: (listener: () => void) => () => void;
};

export type PendingVisibleOptions = {
  /** How long the wait runs before the indicator shows. `PENDING_DELAY_MS` when absent. */
  readonly delayMs?: number | undefined;
  /** How long a shown indicator stays after its wait ended early. `PENDING_MIN_VISIBLE_MS` when absent; 0 for an indicator the real state replaces (the real state is then the thing that stays). */
  readonly minVisibleMs?: number | undefined;
};

type Phase = 'idle' | 'waiting' | 'shown' | 'holding';

type Machine = {
  phase: Phase;
  /** The one timer there is: the delay while waiting, the rest of the minimum while holding. */
  timer: ReturnType<typeof setTimeout> | undefined;
  shownAt: number;
};

/**
 * Whether the indicator of a wait is on screen: the wait must run for `delayMs` before it shows, and a shown indicator stays for `minVisibleMs`
 * from the moment it showed, so a quick load draws nothing and a slow one never blinks. One timer at a time: idle, waiting (the delay), shown,
 * holding (the rest of the minimum), idle. A wait shorter than the delay makes no render of its own; a longer one makes two (show, hide).
 * A subscribable boolean feeds the same timer directly: changing its raw snapshot need not rerender a collection or its controls.
 */
export function usePendingVisible(
  pending: boolean | PendingSource,
  { delayMs = PENDING_DELAY_MS, minVisibleMs = PENDING_MIN_VISIBLE_MS }: PendingVisibleOptions = {},
): boolean {
  const [visible, setVisible] = useState(false);
  const machine = useRef<Machine>({ phase: 'idle', timer: undefined, shownAt: 0 });

  // In the commit that draws the answer, and not after it: on a busy machine an overdue delay runs before any passive effect, and would put the indicator over what was just drawn.
  useLayoutEffect(() => {
    const update = (busy: boolean) => {
      const state = machine.current;
      if (busy) {
        if (state.phase === 'holding') {
          // The wait is back inside the minimum: the indicator never left, and it stays.
          clearTimeout(state.timer);
          state.phase = 'shown';
        } else if (state.phase === 'idle') {
          state.phase = 'waiting';
          state.timer = setTimeout(() => {
            state.phase = 'shown';
            state.shownAt = Date.now();
            setVisible(true);
          }, delayMs);
        }

        return;
      }

      if (state.phase === 'waiting') {
        clearTimeout(state.timer);
        state.phase = 'idle';
        return;
      }

      if (state.phase !== 'shown') {
        return;
      }

      const rest = minVisibleMs - (Date.now() - state.shownAt);
      if (rest <= 0) {
        state.phase = 'idle';
        setVisible(false);
        return;
      }

      state.phase = 'holding';
      state.timer = setTimeout(() => {
        state.phase = 'idle';
        setVisible(false);
      }, rest);
    };

    if (typeof pending === 'boolean') {
      update(pending);
      return undefined;
    }

    const sync = () => {
      update(pending.getSnapshot());
    };

    const unsubscribe = pending.subscribe(sync);
    sync();
    return unsubscribe;
  }, [pending, delayMs, minVisibleMs]);

  // The timer belongs to the machine, not to one run of the effect above (which would clear a holding timer when the wait ends): only the effects going away clear it. An unmount does, and so does a hidden tab (`Activity` cleans
  // its effects up and keeps its state): what was shown goes with the machine, so a tab that is shown again draws no indicator of a wait that ended meanwhile, and a wait that goes on counts its delay again.
  useEffect(
    () => () => {
      clearTimeout(machine.current.timer);
      machine.current.phase = 'idle';
      setVisible(false);
    },
    [],
  );

  // With no minimum nothing is held: the commit that ends the wait already draws nothing, before the effect says so.
  return visible && (pending !== false || minVisibleMs > 0);
}
