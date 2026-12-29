import type {
  LogViewCopy,
  LogViewModel,
  LogViewRow,
  LogViewRows,
  LogViewState,
} from '../../log/logViewModel';
import type { LogSourceCounts } from '../../log/sourceCounts';
import type { LogTimestamps } from '../../log/types';
import { addListener, tellAll } from '../../shared/listen';

export type { LogSourceCounts, LogViewCopy, LogViewRow, LogViewRows, LogViewState };

/**
 * The hands of a log view, for a toolbar that stands beside it (the mock's vertical toolbar: Follow, Pause, Clear, Copy). The toolbar makes one with `createLogViewControls`, gives it to the view
 * (`LogView`'s `controls`) and reads it as a store (`subscribe` and `getSnapshot`, the two functions `useSyncExternalStore` takes). It says little and says it rarely: the five facts of `LogViewState`, told
 * when one changes, never once a frame, so a toolbar is not drawn again for a line. Until a view is bound, and once it has gone, it says what it said last and does nothing when asked. The counts of the lines of each
 * source (`sourceCounts`, for the picker and the strip of sources) are their own read, at the pace of the strip, and no part of that store.
 */
export type LogViewControls = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => LogViewState;
  /** `true`: back to the live end of the log, following it, and a paused feed is let through (the strip's Jump to latest). `false`: stop following where the list is. */
  readonly follow: (on: boolean) => void;
  /** `true`: the feed holds its reads (it goes on holding the lines it is sent, and the strip counts them). `false`: they come. The pause is the feed's: its own status says it, to every control that reads it. */
  readonly pause: (on: boolean) => void;
  /** The view forgets everything made so far, the lines the feed holds and the view had not read included (the mock's Clear empties its queue too); a paused feed stays paused. What the view had dropped is not told again, and what is dropped from now is. */
  readonly clear: () => void;
  /** `true`: lines that are JSON are drawn as they were written. `false`: as their message and fields. Nothing where there is no such choice (`LogViewState.asWritten`). */
  readonly showAsWritten: (on: boolean) => void;
  /** To the next match of the search (`1`) or the previous one (`-1`), as Enter and Shift+Enter in the field. */
  readonly stepMatch: (by: 1 | -1) => void;
  /** What a Copy control writes: every line the list draws (the mock's Copy writes the lines of its view; the keyboard's copy is the selection's), the source of each included, in the clock `timestamps` names (the one the rows show). Undefined when the list draws no line. */
  readonly copy: (timestamps?: LogTimestamps) => LogViewCopy | undefined;
  /**
   * The rows of the list for a file (an export): the rows Copy writes, kept as they are when this is called and read a slice at a time (`LogViewRows`), so the write can take as many turns of the event loop as it needs while the log goes on, and let go of
   * a slice once it is written (`LogViewRows.release`), so that the rows pin neither the lines the view evicted since nor the view. The lines the view holds back to put them in the order of their clocks go in first. Undefined when the list draws no line, and while no view is bound.
   */
  readonly rows: () => LogViewRows | undefined;
  /**
   * What the view says of the lines of the source `id` (the id its lines carry; '' is the lines that name no source): how many it holds, how many it gave up to make room for newer ones, and how many the feed dropped
   * before the view read them, and whether that last is the feed's own word (`LogFeedBatch.droppedBySource`) or an estimate (`exact`). The one way the picker and the strip of sources read them. They move at the pace of
   * the strip, at most every 250 ms, and the same object is given until one of them moves, so a store can read it. Undefined for a source the view has not heard of, and while no view is bound.
   */
  readonly sourceCounts: (id: string) => LogSourceCounts | undefined;
  /** Told when the counts of any source moved: at most every 250 ms, in the frame that tells the strip, and only when one moved; and when a view is bound or lets go, since what `sourceCounts` says is then another view's. */
  readonly subscribeCounts: (listener: () => void) => () => void;
};

const NOT_BOUND: LogViewState = {
  following: true,
  drawn: false,
  held: false,
  paused: false,
  feed: 'starting',
};

/** The choice of how lines of JSON are drawn: what it is, and what changes it. */
type WrittenChoice = { readonly on: boolean; readonly set: (on: boolean) => void };

/** How the view that is given a control object attaches its model to it, and says the choice of JSON it offers. Kept out of the object's own shape: it is the view's, never the toolbar's. */
type Binding = {
  readonly model: (model: LogViewModel) => () => void;
  readonly written: (choice: WrittenChoice | undefined) => void;
};
const bindings = new WeakMap<LogViewControls, Binding>();

/** Makes the controls of one log view: give them to the view and to the toolbar. */
export function createLogViewControls(): LogViewControls {
  let model: LogViewModel | undefined;
  let written: WrittenChoice | undefined;
  let base: LogViewState = NOT_BOUND;
  let state = NOT_BOUND;
  const listeners = new Set<() => void>();
  const countsListeners = new Set<() => void>();
  const tellCounts = () => {
    tellAll(countsListeners);
  };

  const publish = () => {
    state = written === undefined ? base : { ...base, asWritten: written.on };
    tellAll(listeners);
  };

  const controls: LogViewControls = {
    subscribe: (listener) => addListener(listeners, listener),
    getSnapshot: () => state,
    follow: (on) => {
      if (on) {
        model?.jumpToLatest();
      } else {
        model?.followOff();
      }
    },
    pause: (on) => {
      model?.setPaused(on);
    },
    clear: () => {
      model?.clear();
    },
    showAsWritten: (on) => {
      written?.set(on);
    },
    stepMatch: (by) => {
      model?.stepMatch(by);
    },
    copy: (timestamps) => model?.copyLines(timestamps),
    rows: () => model?.rows(),
    sourceCounts: (id) => model?.sourceCounts(id),
    subscribeCounts: (listener) => addListener(countsListeners, listener),
  };

  bindings.set(controls, {
    written: (choice) => {
      const changed = choice?.on !== written?.on;
      written = choice;
      if (changed) {
        publish();
      }
    },
    model: (next) => {
      const read = () => {
        const now = next.getControls();
        if (now !== base) {
          base = now;
          publish();
        }
      };

      model = next;
      read();
      const stop = next.subscribeControls(read);
      const stopCounts = next.subscribeCounts(tellCounts);
      tellCounts();
      return () => {
        stop();
        stopCounts();
        if (model === next) {
          model = undefined;
        }

        tellCounts();
      };
    },
  });
  return controls;
}

/** Binds a view's model to the controls it was given; returns what unbinds it. Controls that were not made by `createLogViewControls` are bound to nothing. For `LogView`; not part of the kit's surface. */
export function bindLogViewControls(controls: LogViewControls, model: LogViewModel): () => void {
  return bindings.get(controls)?.model(model) ?? (() => undefined);
}

/** Tells the controls of a view the choice of JSON it offers, or that it offers none. For `LogView`; not part of the kit's surface. */
export function bindWrittenChoice(
  controls: LogViewControls,
  choice: WrittenChoice | undefined,
): void {
  bindings.get(controls)?.written(choice);
}
