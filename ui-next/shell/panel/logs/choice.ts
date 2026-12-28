import type { LogSelectionResult, LogSourceSelection } from './catalog';
import { failureNote } from './sources';

// What a person has chosen of the sources of a session, between the moment they ask and the moment the feed answers (LOGS-MS S4b). A chip is on the screen at once (D7a: chips apply at once), so the host holds the choice itself
// and tells the feed after: the selection it asked for, the sources it turned on and off (until the feed's own listing says the same), and a note when the feed refuses. The calls to the feed go one after the other, each when the one
// before it was answered, so the feed hears them in the order they were asked. A request is a UNIT: a change that needs more than one call (Retry of a source that is pinned already: unpin, then pin) is accepted as a whole or not
// at all. A call the feed refuses puts the selection back as the feed holds it, drops the requests that came after it (they were asked on top of a choice the feed did not take) and says what happened; when the refused call was
// not the first of its request, the feed took some of it, so the selection from before the request is sent again, and the note says whether the sources were put back or changed in part. A session that cannot choose its sources any
// more (it ended) is told nothing: the calls that wait are dropped and a refusal that comes after the end is not the person's news. Framework-free: `subscribe` and `getSnapshot` are what `useSyncExternalStore` takes. It has no
// end of its own: what is in flight when its session goes is told to nobody.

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
  /** The sources the reader hides in the view alone: a source that is gone from the catalog has nothing to stop, but what it wrote is in the log. */
  readonly hidden: ReadonlySet<string>;
  /**
   * What the reader chose to show when the strip is the view's own filter (a feed that has no calls to choose with, and a session that is over): a selection, kept and applied to every source the feed lists, now and later.
   * None until the reader chooses.
   */
  readonly view: LogSourceSelection | undefined;
};

export type LogChoiceStore = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => LogChoiceState;
  /**
   * The person asked for a change: the choice is the last step's selection at once, with `overlay` merged into what is shown on trust, and the steps are sent to the feed in order, as one unit. Nothing happens for a feed that
   * has no calls to choose with, for no step, and for a session that cannot choose its sources any more.
   */
  readonly request: (
    steps: readonly LogChoiceStep[],
    overlay?: ReadonlyMap<string, boolean>,
  ) => void;
  /** Hides sources in the view (or shows them again): a new set only when one changed. */
  readonly hide: (ids: Iterable<string>, hidden: boolean) => void;
  /** What the reader chose to show, in the view alone. */
  readonly setView: (selection: LogSourceSelection) => void;
  /** Drops what the strip says of a change the feed refused: the news of another thing the reader asked for (a reading of the log again) comes after it. Nothing changes when there is none. */
  readonly dismiss: () => void;
};

const NOTHING: ReadonlyMap<string, boolean> = new Map();
const NO_IDS: ReadonlySet<string> = new Set();

/** What the feed holds of the choice: the selection it accepted last, and the limit it answered with (none until it answered one). */
type Held = { readonly selection: LogSourceSelection; readonly limit: number | undefined };

/** The feed's call that changes the selection. */
type Select = (selection: LogSourceSelection, limit?: number) => Promise<LogSelectionResult>;

/** What became of one request: the feed took all of it, the session ended before it could (nothing is said of that), or the feed refused a step, after it had taken `taken` of them. */
type Sent =
  | { readonly kind: 'taken' }
  | { readonly kind: 'ended' }
  | { readonly kind: 'refused'; readonly error: unknown; readonly taken: number };

/**
 * Makes the choice of a session that starts as `initial`; `select` is the feed's call, or none for a feed that has none. `canSelect` says whether the session can still choose its sources (it ends, fails, is stopped or held
 * and cannot): it is asked before each call and when a call is refused, so a session that went is told nothing.
 */
export function createLogChoice(
  initial: LogSourceSelection,
  select: Select | undefined,
  canSelect: () => boolean = () => true,
): LogChoiceStore {
  let state: LogChoiceState = {
    selection: initial,
    overlay: NOTHING,
    pending: 0,
    revision: undefined,
    note: undefined,
    hidden: NO_IDS,
    view: undefined,
  };
  /** What the feed holds: what a refusal puts back, and what a request that was cut short starts from. */
  let held: Held = { selection: initial, limit: undefined };
  let queue: Array<readonly LogChoiceStep[]> = [];
  let running = false;
  const listeners = new Set<() => void>();

  const set = (next: LogChoiceState): void => {
    state = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  /** What is left of the choice when the feed cannot be told of it any more, or when a request was cut short: the feed's selection, nothing shown on trust, nothing waiting, and the note when there is one. */
  const settle = (
    note: string | undefined,
    revision: number | undefined = state.revision,
  ): void => {
    queue = [];
    set({ ...state, selection: held.selection, overlay: NOTHING, pending: 0, revision, note });
  };

  /** Sends the steps of one request in order, each when the one before was answered. */
  const send = async (choose: Select, unit: readonly LogChoiceStep[]): Promise<Sent> => {
    let taken = 0;
    for (const step of unit) {
      if (!canSelect()) {
        return { kind: 'ended' };
      }

      try {
        const result = await choose(step.selection, step.limit);
        held = { selection: step.selection, limit: result.limit };
        taken += 1;
        set({ ...state, pending: Math.max(0, state.pending - 1), revision: result.revision });
      } catch (error) {
        return { kind: 'refused', error, taken };
      }
    }

    return { kind: 'taken' };
  };

  const pump = async (choose: Select): Promise<void> => {
    if (running) {
      return;
    }

    running = true;
    while (queue.length > 0) {
      const unit = queue.shift();
      if (unit === undefined) {
        break;
      }

      const before = held;
      const sent = await send(choose, unit);
      if (sent.kind === 'taken') {
        continue;
      }

      // The request was cut short: what was asked after it was asked on top of a choice that the feed did not take, so none of it is sent. A session that ended is told nothing, and a refusal that comes after its end is not news.
      if (sent.kind === 'ended' || !canSelect()) {
        settle(undefined);
        break;
      }

      if (sent.taken === 0) {
        settle(failureNote(sent.error));
        break;
      }

      // The feed took some of the request: the selection from before it is sent again, so that the sources are not left half changed.
      try {
        const result = await choose(before.selection, before.limit);
        held = { selection: before.selection, limit: result.limit };
        settle(canSelect() ? failureNote(sent.error, 'restored') : undefined, result.revision);
      } catch {
        settle(canSelect() ? failureNote(sent.error, 'partial') : undefined);
      }

      break;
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
      if (select === undefined || last === undefined || !canSelect()) {
        return;
      }

      // What was turned on and off by calls that are still on their way stays shown; once they are all answered, the feed's listing is the truth and a new change starts from it.
      const kept = state.pending > 0 ? state.overlay : NOTHING;
      set({
        ...state,
        selection: last.selection,
        overlay: kept.size === 0 ? overlay : new Map([...kept, ...overlay]),
        pending: state.pending + steps.length,
        note: undefined,
      });
      queue.push(steps);
      void pump(select);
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

    setView: (selection) => {
      set({ ...state, view: selection });
    },

    dismiss: () => {
      if (state.note !== undefined) {
        set({ ...state, note: undefined });
      }
    },
  };
}
