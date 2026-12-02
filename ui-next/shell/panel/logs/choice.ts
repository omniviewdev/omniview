import type { LogSelectionResult, LogSourceSelection } from './catalog';
import { failureNote } from './sources';

// What a person has chosen of the sources of a session, between the moment they ask and the moment the feed answers (LOGS-MS S4b). A chip is on the screen at once (D7a: chips apply at once), so the host holds the choice itself
// and tells the feed after: the selection it asked for, the sources it turned on and off (until the feed's own listing says the same), and a note when the feed refuses. The calls to the feed go one after the other, each when the one
// before it was answered, so the feed hears them in the order they were asked; a call that the feed refuses puts the selection back as the feed last accepted it, drops the calls that came after it (they were asked on top of a
// choice the feed did not take) and says what happened. Framework-free: `subscribe` and `getSnapshot` are what `useSyncExternalStore` takes. It has no end of its own: what is in flight when its session goes is told to nobody.

/** One call to the feed: the selection to select, and the limit when it names one. */
export type LogChoiceStep = {
  readonly selection: LogSourceSelection;
  readonly limit?: number | undefined;
};

/** What the choice is now. A new object when something in it changed. */
export type LogChoiceState = {
  /** The selection the person asked for last: the selection of the session until the feed refuses it. */
  readonly selection: LogSourceSelection;
  /** The sources the person turned on (`true`) and off (`false`), which the strip shows until the feed's own listing agrees: while a call is on its way, and until the summary has the revision the answer named. */
  readonly overlay: ReadonlyMap<string, boolean>;
  /** How many calls are queued or in flight. */
  readonly pending: number;
  /** The revision of the latest call the feed answered; a summary that has it, or a later one, says what the call did. */
  readonly revision: number | undefined;
  /** What the strip says of a change the feed refused; none once the person asks again. */
  readonly note: string | undefined;
  /** The sources the reader hides in the view alone: a source that is gone from the catalog (nothing to stop), or every source of a feed that has no calls to choose with. */
  readonly hidden: ReadonlySet<string>;
};

export type LogChoiceStore = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => LogChoiceState;
  /**
   * The person asked for a change: the choice is the last step's selection at once, with `overlay` merged into what is shown on trust, and the steps are sent to the feed in order. Nothing happens for a feed that has no
   * calls to choose with, and for no step.
   */
  readonly request: (steps: readonly LogChoiceStep[], overlay?: ReadonlyMap<string, boolean>) => void;
  /** Hides sources in the view (or shows them again): a new set only when one changed. */
  readonly hide: (ids: Iterable<string>, hidden: boolean) => void;
  /** Hides exactly these sources in the view. */
  readonly setHidden: (ids: ReadonlySet<string>) => void;
};

const NOTHING: ReadonlyMap<string, boolean> = new Map();
const NO_IDS: ReadonlySet<string> = new Set();

/** Makes the choice of a session that starts as `initial`; `select` is the feed's call, or none for a feed that has none. */
export function createLogChoice(initial: LogSourceSelection, select: ((selection: LogSourceSelection, limit?: number) => Promise<LogSelectionResult>) | undefined): LogChoiceStore {
  let state: LogChoiceState = { selection: initial, overlay: NOTHING, pending: 0, revision: undefined, note: undefined, hidden: NO_IDS };
  /** The selection the feed last accepted: what a refusal puts back. */
  let confirmed = initial;
  let queue: LogChoiceStep[] = [];
  let running = false;
  const listeners = new Set<() => void>();

  const set = (next: LogChoiceState): void => {
    state = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const pump = async (): Promise<void> => {
    if (running || select === undefined) {
      return;
    }

    running = true;
    while (queue.length > 0) {
      const step = queue.shift();
      if (step === undefined) {
        break;
      }

      try {
        const result = await select(step.selection, step.limit);
        confirmed = step.selection;
        set({ ...state, pending: Math.max(0, state.pending - 1), revision: result.revision });
      } catch (error) {
        queue = [];
        set({ ...state, selection: confirmed, overlay: NOTHING, pending: 0, note: failureNote(error) });
      }
    }

    running = false;
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },

    getSnapshot: () => state,

    request: (steps, overlay = NOTHING) => {
      const last = steps.at(-1);
      if (select === undefined || last === undefined) {
        return;
      }

      // What was turned on and off by calls that are still on their way stays shown; once they are all answered, the feed's listing is the truth and a new change starts from it.
      const kept = state.pending > 0 ? state.overlay : NOTHING;
      set({ ...state, selection: last.selection, overlay: kept.size === 0 ? overlay : new Map([...kept, ...overlay]), pending: state.pending + steps.length, note: undefined });
      queue.push(...steps);
      void pump();
    },

    hide: (ids, hidden) => {
      const next = new Set(state.hidden);
      let changed = false;
      for (const id of ids) {
        if (hidden ? !next.has(id) : next.has(id)) {
          changed = true;
          if (hidden) {
            next.add(id);
          } else {
            next.delete(id);
          }
        }
      }

      if (changed) {
        set({ ...state, hidden: next });
      }
    },

    setHidden: (ids) => {
      set({ ...state, hidden: ids });
    },
  };
}
