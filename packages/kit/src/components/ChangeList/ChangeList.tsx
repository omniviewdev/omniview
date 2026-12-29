import type { DataAttributes } from '../../shared/dataAttributes';
import { TimelineList } from '../TimelineList/TimelineList';
import type {
  ChangeListRow,
  HistoryListEmpty,
  HistoryListFailed,
  HistoryListFrame,
  HistoryListLoading,
  HistoryListReady,
} from '../TimelineList/types';

/** The rows of a `ChangeList`, and what a person can do with them. A change is a change row with a subject; a gap and the start of the history are rows in their own right. */
export type ChangeListReadyProps = HistoryListReady<ChangeListRow>;

/**
 * The props of a `ChangeList`: what every state takes, and one of four states. Each state has its own words, and none stands in for another: a list
 * that failed, that was partly observed or that saw nothing is never an empty list.
 */
export type ChangeListProps = HistoryListFrame &
  DataAttributes &
  (ChangeListReadyProps | HistoryListLoading | HistoryListEmpty | HistoryListFailed);

/**
 * The changes of many things in a window of time, newest first, grouped by calendar day under a header that sticks to the top while its day scrolls and
 * says how many changes and gaps the day holds when the list spans more than one day. Each change has a time, a sign on the rail with its word, what it happened to (a glyph from the
 * window's visual source, the kind in bold and the name), an optional second line and chips for what changed (at most three, then a count). Time that
 * nobody observed is kept in line as a gap row (a hatched divider with how long it lasted; its tip and accessible name say from when to when, why, and that changes in it are unknown, not absent), and a change
 * found after a gap has no time (a tilde, and the span in its tip and its name). The footer is the count: `3 changes`, or `500 of 1,204+ changes`, and offers more or the caller's
 * own advice when the list holds only part; in a list of one day, whose header says no count, it also says the gaps as a mark with a number.
 *
 * Built for windows of thousands of changes: past a few hundred rows only the rows in view are mounted, measured as they mount (a row may wrap to three
 * lines, and a gap's words wrap at the width of the pane). The list reads nothing, keeps no selection and never sorts; instants are text, the decimal
 * digits of microseconds since the Unix epoch. Give it a box with a height: it scrolls inside the room it is given.
 *
 * It is a listbox with one Tab stop (the active row is the focus, so a row that is not mounted never loses it). Tab lands on the selected row, or the
 * first; Up and Down move one row and gap rows take the focus; Home and End the first and last (End asks for more when the rows are paged); Page Up and
 * Page Down about one screen; Enter or Space chooses the row, and Enter on a gap asks the caller to move its time to the start of the gap. Command-C copies
 * the row under the focus as one line of text. Every row is named in full: the words it draws, in the order it draws them, and the ones it keeps for its tip. Nothing here offers to open a thing
 * that was removed. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Logs & history
 * @icon git-branch
 */
export function ChangeList(props: ChangeListProps) {
  return <TimelineList variant="changes" list={props} />;
}
