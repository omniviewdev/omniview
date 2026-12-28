// The first screen of a log that follows several sources (LOGS-MS 4.2, D6a). A log that opens with many sources replays what each of them already held, and the replays do not come together: the sources are
// opened a few at a time and each catches up at its own pace. A view that showed lines as they came would draw a first screen out of order and then add the rest above or below it. So it holds every line until
// each source that was started at open has caught up, ended or failed (or said it will not say), or 3 s have gone, or 10,000 lines are held; then it shows them in the order of their clocks, and says on the way
// how far it is: "Loading the latest lines of 12 of 20 sources".
//
// This is a decision over what the feed lists and the time, with no lines in it: the model gives it the listing, the clock and how many lines are held, and the lines wait in the ordering stage.
import type { LogFeedSource } from './types';

/** How long the first screen waits for the sources that were started at open, in ms. */
export const OPENING_MS = 3_000;
/** The most lines held for the first screen. */
export const OPENING_CAP = 10_000;

/** How far the first screen is: the sources that were started at open that no longer hold it back, and all of them. */
export type OpeningProgress = { readonly ready: number; readonly of: number };

export type OpeningOptions = {
  /** Default `OPENING_MS`. */
  readonly ms?: number | undefined;
  /** Default `OPENING_CAP`. */
  readonly cap?: number | undefined;
};

/**
 * A source the first screen waits for: it was started and says its replay is not over. A source that waits for a slot, is not openable yet, is known and not selected, or reconnects delivers nothing now; one that
 * says nothing of its replay (or that it will say nothing) cannot be waited for.
 */
function isWaitedFor(source: LogFeedSource): boolean {
  return (
    source.replay === 'replaying' &&
    (source.state === undefined || source.state === 'connecting' || source.state === 'streaming')
  );
}

export class OpeningHold {
  private readonly ms: number;
  private readonly cap: number;
  /** `new`: not decided: nothing is waited for yet and no line has been taken in. `holding`: lines wait. `done`: the first screen is shown, or there was nothing to wait for: it does not come back. */
  private phase: 'new' | 'holding' | 'done' = 'new';
  /** The sources that were waited for, by id, as the listings named them while the hold lasted. */
  private readonly expected = new Set<string>();
  private since = 0;
  private info: OpeningProgress | undefined;

  constructor(options: OpeningOptions = {}) {
    this.ms = options.ms ?? OPENING_MS;
    this.cap = options.cap ?? OPENING_CAP;
  }

  /** Lines are held for the first screen. */
  get holding(): boolean {
    return this.phase === 'holding';
  }

  /** The first screen is decided and over: shown, or there was nothing to wait for. It does not come back, and the listing is not looked at for it again. */
  get over(): boolean {
    return this.phase === 'done';
  }

  /** How far it is while it holds, undefined otherwise. The same object until a number changes. */
  get progress(): OpeningProgress | undefined {
    return this.info;
  }

  /** The time the hold ends at by the clock, while it holds. */
  get deadline(): number | undefined {
    return this.phase === 'holding' ? this.since + this.ms : undefined;
  }

  /**
   * Looks at what the feed lists, the time and how many lines are held. A look that finds a source that was started and is replaying begins the hold; later ones follow the sources that were waited for, and any that
   * are listed and replaying while the hold lasts. A look that finds none leaves the first screen undecided until the first lines have been taken in (`taken`): a source that is started is listed as replaying no later
   * than its first line, so lines are never waited for on a listing that came before the sources said it, and are never held for one that comes after them. Returns true when the hold ended in this look: what is held goes now.
   */
  look(
    sources: readonly LogFeedSource[] | undefined,
    now: number,
    held: number,
    taken: boolean,
  ): boolean {
    if (this.phase === 'done') {
      return false;
    }

    let waiting = 0;
    if (sources !== undefined) {
      for (const source of sources) {
        if (isWaitedFor(source)) {
          waiting += 1;
          this.expected.add(source.id);
        }
      }
    }

    if (this.phase === 'new') {
      if (waiting === 0) {
        if (taken) {
          this.phase = 'done';
        }

        return false;
      }

      this.phase = 'holding';
      this.since = now;
    }

    const of = this.expected.size;
    // A source that was waited for and is not waited for now has caught up, ended, failed, been removed, stopped delivering or gone from the listing.
    const ready = of - waiting;
    if (ready === of || now - this.since >= this.ms || held >= this.cap) {
      return this.end();
    }

    if (this.info?.ready !== ready || this.info.of !== of) {
      this.info = { ready, of };
    }

    return false;
  }

  /** The first screen needs no more waiting (a pause, a Clear, the end of the feed, lines shown already). Says whether it was holding. */
  end(): boolean {
    const was = this.phase === 'holding';
    this.phase = 'done';
    this.info = undefined;
    this.expected.clear();
    return was;
  }
}
