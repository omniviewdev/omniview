// The sentences of the log view that are decisions, not layout. The mock's words (shell-panel.js `countText`, `syncEmpty`, `failureText`) in plain
// functions of state, so a test pins each.
import type { SearchSnapshot } from './logViewModel';
import type { OpeningProgress } from './openingHold';
import type { LogFeedCause, LogFeedState } from './types';

const NUMBER = new Intl.NumberFormat('en-US');

export type CountInput = Pick<
  SearchSnapshot,
  'options' | 'status' | 'count' | 'position' | 'capped' | 'deepening'
>;

/**
 * The text of the find count, the lane inside the field (design 16 FBR1: a lane of fixed width, so a count that appears, changes or goes moves no
 * control): which match of how many, "No results", "Search stopped", "Invalid pattern", or nothing. "No results" says the whole log was searched; a search
 * a bound stopped before it found a line has not searched the whole log, and says it stopped (the mock has no such state: its search ends at "5,000+"
 * with matches, and this one can also be stopped by its clock on a slow pattern).
 */
export function countText({
  options,
  status,
  count,
  position,
  capped,
  deepening,
}: CountInput): string {
  if (status === 'invalid') {
    return 'Invalid pattern';
  }

  // The lines as written are searched and their drawn text still is: what is there, and that there may be more, in the room of the lane.
  if (deepening) {
    return count === 0 ? 'Searching…' : `${NUMBER.format(count)} · Searching…`;
  }

  if (options.query === '' || (status === 'scanning' && count === 0)) {
    return '';
  }

  if (count === 0) {
    return capped ? 'Search stopped' : 'No results';
  }

  return `${NUMBER.format(position)} of ${NUMBER.format(count)}${capped ? '+' : ''}`;
}

export type EmptyInput = {
  readonly state: LogFeedState;
  /** The level filter is on. */
  readonly filtered: boolean;
  /** Lines the view holds, whatever the filter shows. */
  readonly buffered: number;
  /** The first screen is held for the sources that were started at open: how many have caught up, of how many. */
  readonly opening?: OpeningProgress | undefined;
  /** The sources the reader hides hold every line the view has. */
  readonly sourcesHidden?: boolean | undefined;
  /** What the host says of why nothing streams ("No source is streaming · 2 failed: Forbidden"): said when the log holds no line and nothing above explains the empty list. */
  readonly notice?: string | undefined;
  /** The feed is still starting and has said nothing for a while. */
  readonly unanswered?: boolean | undefined;
};

/**
 * What the list says when it has no row, and what it offers: the way back from a level filter that hides every line (`clear`), or the choice of sources when the sources the reader hides are every line the log holds
 * (`choose`, absent when it is not offered). The sources come before the level, since the way back from the level would show nothing. A log that holds no line says the host's notice when it has one, with the choice of
 * sources: the host knows why nothing streams (every source failed), which the view cannot, and the words of the state ("Waiting for lines…") would hide it.
 */
export function emptyText({
  state,
  filtered,
  buffered,
  opening,
  sourcesHidden,
  notice,
  unanswered,
}: EmptyInput): { readonly text: string; readonly clear: boolean; readonly choose?: true } {
  // The first screen of a log of several sources is held until they have caught up (LOGS-MS 4.2): the list says how far it is, whatever else is true.
  if (opening !== undefined) {
    return {
      text: `Loading the latest lines of ${NUMBER.format(opening.ready)} of ${NUMBER.format(opening.of)} sources…`,
      clear: false,
    };
  }

  if (sourcesHidden === true && buffered > 0) {
    return { text: 'No lines from the shown sources', clear: false, choose: true };
  }

  if (filtered && buffered > 0) {
    return { text: 'No lines match the filters.', clear: true };
  }

  if (notice !== undefined && notice.trim() !== '') {
    return { text: notice, clear: false, choose: true };
  }

  if (state === 'starting') {
    return { text: unanswered === true ? 'No answer yet.' : 'Connecting…', clear: false };
  }

  return {
    text:
      state === 'streaming' || state === 'paused' ? 'Waiting for lines…' : 'There are no lines.',
    clear: false,
  };
}

/**
 * How a failed stream is told: what failed, then the cause as the source said it (design 16 S116, X3: the cause in the user's terms, one or two
 * sentences). `established` is whether the stream had started: a stream that ran and stopped is not one that never started. The caller says it from the cause's stage (a creation that
 * failed never started) or from the lines it holds.
 */
export function failureWords(
  cause: LogFeedCause,
  established: boolean,
): { readonly title: string; readonly message: string } {
  const said = cause.message.trim();
  return {
    title: established ? 'The log stream stopped' : "Couldn't start the log stream",
    message: said === '' ? 'The source gave no reason.' : /[.!?]$/.test(said) ? said : `${said}.`,
  };
}
