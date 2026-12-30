import { useEffect, useState, useSyncExternalStore } from 'react';
import { createPortal } from 'react-dom';
import type { LogViewModel } from '../../log/logViewModel';
import { behindText, droppedNote, sourcesRead, statParts, statText } from '../../log/statText';
import type { LogFeedSource, LogFeedState } from '../../log/types';
import { Button } from '../Button';
import styles from './LogView.module.css';

type StatusStripProps = {
  readonly model: LogViewModel;
  readonly state: LogFeedState;
  /** The feed's own pause flag, "whatever `state` says": a feed paused while it starts is `starting` and paused. */
  readonly paused: boolean;
  /** A sentence the host adds after the state (how the session ended, what a change of sources could not do). Absent or only white space: none. */
  readonly hostNote?: string | undefined;
  /** What the view says of how it lays its lines out, when the host has said nothing: that a list that wraps shows fewer than 50 rows of a long line (`wrapCapNote`). Absent: nothing to say. */
  readonly wrapNote?: string | undefined;
  /** The sources the feed lists (`LogFeedSnapshot.sources`): the strip says which of them are not read while the session goes on. */
  readonly sources: readonly LogFeedSource[] | undefined;
  readonly following: boolean;
  /**
   * The view has no strip of its own: the numbers are drawn in this element (`null`: nowhere, as another view has it), and what must not be missed stands over the end of the last line. Absent: the strip.
   */
  readonly seat?: Element | null | undefined;
  /** Lets the feed's lines through again. */
  readonly onResume: () => void;
  /** Back to the live end of the log; the caller moves the focus to the list. */
  readonly onJumpToLatest: () => void;
};

/** What the strip says of a log that is over: the mock's words. */
const OVER: Partial<Record<LogFeedState, string>> = {
  ended: 'Stream ended',
  failed: 'Session failed',
};

/** How long a sentence about the sources has stayed before a screen reader is told of it, in ms. */
const SETTLED_MS = 1000;

/** `value`, once it has been the same for `ms`: a value that comes and goes faster than that is never given. */
function useSettled(value: string | undefined, ms: number): string | undefined {
  const [settled, setSettled] = useState<string>();
  useEffect(() => {
    if (settled === value) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setSettled(value);
    }, ms);
    return () => {
      clearTimeout(timer);
    };
  }, [value, settled, ms]);
  return settled;
}

/**
 * The status strip (the mock's `.ptool__status`, S116): a fixed 28 px lane that says what the session is doing: how many lines, how fast, whether the list
 * follows, what was dropped (one total: the lines the view evicted and the ones the feed never gave it; what it is made of is the tooltip and the accessible description), and the one way back to the live end, which is drawn only while the list is not there (scrolled back, or paused), so it never
 * covers a line. Its note says one sentence, the host's when it has one, else the view's own: that a list that wraps shows fewer than 50 rows of a long line because the log would be too tall for more; the view's own gives way while no source is read. With no note, what the sources of a session that is not over
 * say when not all of them are read (`sourcesRead`) comes after the numbers, so that they do not move while sources come and go, and is told to a screen reader only once it has stayed so for a second. While none is read the strip says no rate and no Following: nothing is coming, and the view's Follow and Pause are what they were. Its numbers come from their own subscription, told at most four times a second and only when one changed, so a stream does not render it
 * once per frame.
 */
export function StatusStrip({
  model,
  state,
  paused: flagged,
  hostNote,
  wrapNote,
  sources,
  following,
  seat,
  onResume,
  onJumpToLatest,
}: StatusStripProps) {
  const stats = useSyncExternalStore(model.subscribeStats, model.getStats);
  const over = OVER[state];
  // A log that is over has no pause to lift (the view lifts it); any other is paused when the feed says so, in whatever state it is, and a paused log is a live one.
  const paused = over === undefined && (flagged || state === 'paused');
  const live = state === 'streaming' || paused;
  const note = droppedNote(stats);
  const read = over === undefined && live ? sourcesRead(sources) : undefined;
  const quiet = read?.none === true;
  const fromHost = hostNote === undefined || hostNote.trim() === '' ? undefined : hostNote;
  // While no source is read, why the log is still says more than how its lines are laid out.
  const said = fromHost ?? (quiet ? undefined : wrapNote);
  const unread = said === undefined ? read?.sentence : undefined;
  const heard = useSettled(unread, SETTLED_MS);
  const input = { ...stats, live: live && !quiet, paused, following };
  const floats = seat !== undefined;
  const parts = statParts(input);
  // Where no place has the numbers, what a person must not miss of them is here: that the log is over. That older lines are gone is said with the numbers, once the log has the place: it is so of every long log, and would cover its last line for good.
  const unsaid = seat === null ? (over ?? '') : '';
  const behind =
    [floats && live ? behindText(input) : undefined, unsaid].filter(Boolean).join(' · ') ||
    undefined;
  return (
    <div
      className={floats ? styles.float : styles.strip}
      data-ov-area={floats ? 'floating' : undefined}
      role="group"
      aria-label="Session status"
      data-ov-shown={
        said !== undefined || unread !== undefined || behind !== undefined ? '' : undefined
      }
    >
      {floats || over === undefined ? null : <span className={styles.state}>{over}</span>}
      {/* Always in the strip, empty at rest: a live region that appears together with its text is not announced, so the text is put into a region that was already there. */}
      <span className={styles.note} role="status" data-ov-tip={said}>
        {said}
      </span>
      {seat === undefined ? (
        <span className={styles.stat} aria-live="off" aria-description={note} data-ov-tip={note}>
          {statText(input)}
        </span>
      ) : null}
      {behind === undefined ? null : <span className={styles.behind}>{behind}</span>}
      {seat === undefined || seat === null
        ? null
        : createPortal(
            <span
              className={styles.numbers}
              aria-live="off"
              aria-description={note}
              data-ov-tip={note}
              data-ov-part="log-numbers"
            >
              <span>{over ?? parts.state}</span>
              <span>{parts.lines}</span>
              <span>{parts.rate}</span>
              {parts.dropped === '' ? null : <span>{parts.dropped}</span>}
            </span>,
            seat,
          )}
      {unread === undefined ? null : (
        <span
          className={styles.unread}
          data-ov-part="log-unread"
          data-ov-tip={unread}
          aria-hidden="true"
        >
          {unread}
        </span>
      )}
      {/* The sentence above as a screen reader is told it: in a region that is always there, and only once it has settled. */}
      <span className={styles.heard} aria-live="polite" aria-atomic="true">
        {heard}
      </span>
      {paused ? (
        <span className={styles.actions}>
          <Button size="row" icon="play" onClick={onResume}>
            Resume
          </Button>
        </span>
      ) : live && !following ? (
        <span className={styles.actions}>
          <Button size="row" icon="arrow-down-to-line" onClick={onJumpToLatest}>
            Jump to latest
          </Button>
        </span>
      ) : null}
    </div>
  );
}
