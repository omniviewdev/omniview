import type { DataPhase } from './state';

/** What one event that a view applied did, as far as the count of fresh answers is concerned. */
export interface AppliedEvent {
  /** The event carries an answer that the host does not withhold (not an event that tells only a status, and not one whose own state is a withdrawal). */
  readonly accepted: boolean;
  /** The answer changed what the reader holds: the data is another object, or a record that it holds was edited. */
  readonly changed: boolean;
  /** The phase of the binding's state after the event. */
  readonly phase: DataPhase;
}

/** The count of fresh answers of one binding, and the means to tell it what happened. */
export interface FreshAnswers {
  /** How many fresh answers there have been. */
  readonly count: () => number;
  /** Counts one event that the view applied, and answers the count after it. */
  readonly applied: (event: AppliedEvent) => number;
}

/**
 * The count of fresh answers of one binding: the `generation` that a reader is given. An accepted answer is fresh, and counts once, when it changes what the reader holds, or when the binding was not steadily `ready` since the last
 * fresh answer (it has been told none yet, or an event left it in a state that is not `ready`, even if a later status says `ready` again): then even an answer that equals the data held is the first of a new delivery. An equal answer
 * told while the binding is steadily `ready` on that data is nothing, so it renders nothing. Every event is counted once, so that the answers that are told before one notification are all counted: a reader that is told once sees the
 * total. It is the one rule of the store, the schema view and the graph view, and of the doubles of the host that tests use, so that none of them can drift from it.
 */
export function freshAnswers(): FreshAnswers {
  let answers = 0;
  let disturbed = true;
  return {
    count: () => answers,
    applied: ({ accepted, changed, phase }) => {
      const fresh = accepted && (disturbed || changed);
      if (fresh) answers += 1;
      disturbed = (disturbed && !fresh) || phase !== 'ready';
      return answers;
    },
  };
}
