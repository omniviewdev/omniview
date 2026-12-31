import type { PageOperation } from '@omniviewdev/kit';
import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react';

/** How long a refresh the user asked for is felt at least, even when the read is instant (slice 1a plan 1.4; the mock's `FELT`). */
export const FELT_MS = 700;

/**
 * How long a refresh the user asked for is waited for. A read that has not answered by then is given up on: the header says `Refresh did not finish`, with a Retry, and the command is available again (S3 of the review of HM3b). Thirty seconds is as long as the host
 * waits for a plugin's bundle to load, longer than any read of a healthy plugin takes (a slow remote API answers in seconds), and short enough that a person who pressed Refresh once is not left at an unavailable button for a minute, which they cannot cancel.
 */
export const REFRESH_LIMIT_MS = 30_000;

/** How long after a refresh ended the source's confirmation of it is waited for. */
const LATE_MS = 1000;

const LIMIT_SAID = `did not answer in ${String(REFRESH_LIMIT_MS / 1000)} s`;

/** `ended`: the source has the request and the command is back. What it brought is not known until the rows were read, and for a moment after. */
type Phase = 'idle' | 'running' | 'ended' | 'updated' | 'failed';

/** An ask, from the click until the page has said its end. It is over once, by its answer, its failure or the limit: what comes after that is a late answer, which is nobody's. */
type Asked = {
  readonly at: number;
  /** Which scope it was asked for, by number. */
  readonly turn: number;
  /** How the read ended: well, or why it did not finish. */
  end?: 'well' | { readonly said: string; readonly detail?: unknown };
};

export type RefreshFeedback = {
  /** The page header's operation slot: `null` at rest (the slot stays, empty, so nothing moves when it fills), else the record to present. */
  readonly operation: PageOperation | null;
  /** The polite announcement of both ends of a felt refresh, for a live region that is always in the page. Empty at rest. */
  readonly announcement: string;
  /** The user's Refresh was asked and has not been acknowledged yet. */
  readonly felt: boolean;
  /** The user asks for a refresh. Ignored while one is felt: one read, one acknowledgement. */
  ask(): void;
};

type Options = {
  /** The plural name of what is listed: "Items". It names the operation and words the announcement. */
  readonly title: string;
  /**
   * The read. It resolves when it is over and never rejects (the contract of `DetailSource.refresh` and `ListSource.refresh`), but a plugin's may reject, throw, or never answer: one that does, or has not answered in `REFRESH_LIMIT_MS`, is a refresh
   * that did not finish.
   */
  readonly refresh: () => Promise<void>;
  /** The source is failed now. Read when the felt time ends, so a failed refresh is not acknowledged as an update. */
  readonly failed: boolean;
  /** Rows stay on the page that may be out of date. A refresh that leaves them so did not finish. */
  readonly stale?: boolean | undefined;
  /** The rows are read again now: what the refresh brought is known after that. */
  readonly reading?: boolean | undefined;
  /** A confirmed scope replaces the previous one. A read gap is undefined; an access denial revokes the scope with null. */
  readonly scope?: string | null | undefined;
  /** Whether a refresh that ended well is acknowledged in the slot with "Updated" (the default). `false`: the slot says nothing then; "Refreshing…" while it runs, a refresh that did not finish and the polite announcement are said all the same. */
  readonly acknowledge?: boolean | undefined;
  /** Whether the source confirmed what is shown for a refresh asked at that time (`Date.now()`). One that did not is not said to have updated anything. Absent: every refresh that ended well did. */
  readonly confirmed?: ((asked: number) => boolean) | undefined;
};

/**
 * The user's own Refresh, felt (plan 1.4; ch14 P2): the page header's slot says "Refreshing…" from the click until the read is over and at
 * least `FELT_MS` have passed, then "Updated", a calm outcome that the presenter clears by itself. A refresh nobody asked for (the live
 * feed's resynchronisation) is silent: the slot is the acknowledgement of a command, not a log. The same two moments are announced politely.
 *
 * A read that rejects or throws, or that has not answered in `REFRESH_LIMIT_MS`, is said too (S3): the slot says "Refresh did not finish", a failure that stays until it is dismissed, with a Retry that asks again, and the command is available again.
 * The words are the page's own and the plugin's go to the log. The list page and the detail page, and so an overview, draw this one hook, so they all say it. A read that is given up on and answers later changes nothing: what was said stays said.
 * A page whose tab is left is kept, and its effects are taken down (`Activity`): no clock runs meanwhile. Once it is back, a read that still runs is waited for again, for what is left of the limit; one that failed is said then; and one that ended
 * well is not, as "Updated" would come long after it.
 * An acknowledgement belongs to the scope that asked for it. A new confirmed scope retires it, but a provisional receipt gap does not.
 */
export function useRefreshFeedback({
  title,
  refresh,
  failed,
  stale = false,
  reading = false,
  scope,
  acknowledge = true,
  confirmed,
}: Options): RefreshFeedback {
  const [phase, setPhase] = useState<Phase>('idle');
  const [scopeInForce, setScopeInForce] = useState(scope);
  const [turn, setTurn] = useState(0);
  const [askedAt, setAskedAt] = useState(0);
  if (scope !== undefined && scope !== scopeInForce) {
    setScopeInForce(scope);
    setTurn(turn + 1);
    setPhase('idle');
  }

  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  // The wait for the read, which `REFRESH_LIMIT_MS` bounds.
  const limit = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  // Set in the handler itself: two clicks in one frame both see the phase of the last render.
  const asked = useRef<Asked>(undefined);
  const isShown = useRef(false);

  /** Says how an ask ended, and has the command back. */
  const say = (mine: Asked): void => {
    if (mine.end === 'well') {
      timer.current = setTimeout(
        () => {
          asked.current = undefined;
          setPhase('ended');
        },
        Math.max(0, FELT_MS - (Date.now() - mine.at)),
      );
    } else if (mine.end !== undefined) {
      const { said, detail } = mine.end;
      console.error(
        `[page] the refresh of ${title} ${said}`,
        ...(detail === undefined ? [] : [detail]),
      );
      asked.current = undefined;
      setPhase('failed');
    }
  };

  const over = (mine: Asked, end: NonNullable<Asked['end']>): void => {
    // Only the current ask can end, and it ends once.
    if (asked.current !== mine || mine.end !== undefined) {
      return;
    }

    mine.end = end;
    clearTimeout(limit.current);
    if (isShown.current) {
      say(mine);
    }
  };

  const wait = (mine: Asked, left: number): void => {
    limit.current = setTimeout(() => {
      over(mine, { said: LIMIT_SAID });
    }, left);
  };

  const comeBack = useEffectEvent((): void => {
    const mine = asked.current;
    if (mine === undefined) {
      // An "Updated" that stood as the page was left is long past.
      // One whose rows are still read goes on.
      if (phase === 'updated' || (phase === 'ended' && !reading)) {
        setPhase('idle');
      }

      return;
    }

    const left = REFRESH_LIMIT_MS - (Date.now() - mine.at);
    if (mine.turn !== turn) {
      asked.current = undefined;
    } else if (mine.end === 'well') {
      asked.current = undefined;
      setPhase('idle');
    } else if (mine.end !== undefined) {
      say(mine);
    } else if (left <= 0) {
      over(mine, { said: LIMIT_SAID });
    } else {
      wait(mine, left);
    }
  });

  // The page is shown, for the first time or again, or another scope is.
  useLayoutEffect(() => {
    isShown.current = true;
    // oxlint-disable-next-line react/set-state-in-effect -- only an effect hears that the page is back
    comeBack();
    return () => {
      isShown.current = false;
      clearTimeout(timer.current);
      clearTimeout(limit.current);
    };
  }, [turn]);

  const ask = () => {
    if (asked.current !== undefined) {
      return;
    }

    const mine: Asked = { at: Date.now(), turn };
    asked.current = mine;
    setAskedAt(mine.at);
    setPhase('running');
    wait(mine, REFRESH_LIMIT_MS);
    let read: Promise<void>;
    try {
      read = Promise.resolve(refresh());
    } catch (error) {
      over(mine, { said: 'threw', detail: error });
      return;
    }

    void read.then(
      () => {
        over(mine, 'well');
      },
      (error: unknown) => {
        over(mine, { said: 'was rejected', detail: error });
      },
    );
  };

  // What a read that ended brought is decided once: what another window's refresh brings later is no answer to this one.
  const brought = !failed && !reading && confirmed?.(askedAt) !== false;
  if (phase === 'ended' && (brought || (failed && !stale && !reading))) {
    setPhase(brought ? 'updated' : 'idle');
  }

  const running = phase === 'running' || (phase === 'ended' && reading);
  useEffect(() => {
    if (phase !== 'ended') {
      return undefined;
    }

    // The word of the source may come a moment after the read, and where the rows are read again now, after that.
    const late = setTimeout(
      () => {
        setPhase(stale || reading ? 'failed' : 'idle');
      },
      reading ? Math.max(0, askedAt + REFRESH_LIMIT_MS - Date.now()) : LATE_MS,
    );
    return () => {
      clearTimeout(late);
    };
  }, [phase, stale, reading, askedAt]);
  const operation: PageOperation | null = running
    ? {
        title: `Refresh ${title}`,
        state: 'running',
        text: 'Refreshing…',
        progress: 'indeterminate',
      }
    : phase === 'updated'
      ? acknowledge
        ? {
            title: `Refresh ${title}`,
            state: 'succeeded',
            text: 'Updated',
            onDismiss: () => {
              setPhase('idle');
            },
          }
        : null
      : phase === 'failed'
        ? {
            title: `Refresh ${title}`,
            state: 'failed',
            text: 'Refresh did not finish',
            actions: [{ id: 'retry', label: 'Retry', kind: 'retry', onSelect: ask }],
            onDismiss: () => {
              setPhase('idle');
            },
          }
        : null;

  return {
    operation,
    announcement:
      phase === 'running'
        ? `Refreshing ${title}`
        : phase === 'updated'
          ? `${title} refreshed`
          : phase === 'failed'
            ? `${title} did not refresh`
            : '',
    felt: phase === 'running',
    ask,
  };
}
