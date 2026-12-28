import type { DataAttributes } from '../../shared/dataAttributes';
import { TimelineList } from '../TimelineList/TimelineList';
import type {
  HistoryListComparing,
  HistoryListEmpty,
  HistoryListFailed,
  HistoryListFrame,
  HistoryListLoading,
  HistoryListReady,
  HistoryRow,
} from '../TimelineList/types';

/**
 * The rows of a `HistoryList`, and what a person can do with them. A version is a change row with a headline (`title`); a gap and the start of the
 * history are rows in their own right. Two ends of a comparison are marked with `compare` and `onCompareChange`.
 */
export type HistoryListReadyProps = HistoryListReady<HistoryRow> & HistoryListComparing;

/**
 * The props of a `HistoryList`: what every state takes, and one of four states. Each state has its own words, and none stands in for another: a list
 * that failed, that was partly observed or that saw nothing is never an empty list.
 */
export type HistoryListProps = HistoryListFrame &
  DataAttributes &
  (HistoryListReadyProps | HistoryListLoading | HistoryListEmpty | HistoryListFailed);

/**
 * The versions of one thing over time, newest first, grouped by calendar day under a header that sticks to the top while its day scrolls (and says how many versions and gaps the day holds when the list spans more than one day). Each
 * version has a time, a sign on the rail (created, removed, updated, relationship) with its word, a short headline and chips for what changed
 * (`Restarts 0 → 1`; at most three, then a count). Time that nobody observed is kept in line as a gap row: a hatched divider with how long it lasted and nothing else on the page, whose tip and
 * accessible name say from when to when, why, and that changes in it are unknown, not absent: a gap is never folded away and never reads as a quiet time. A version found after a gap has no
 * time (a tilde and a dashed sign): its tip and its name say the span it must have happened in. The start of the history is a row of its own, a tick with its time, whose tip says why it begins
 * there, and the first thing recorded says "first seen", not "created". The footer is the count: `5 versions`, or `500 of 1,204+ versions` when the list holds part; in a list of one day, whose header says no count, it also says the gaps as a mark with a number.
 *
 * The list is the caller's data in, the caller's callbacks out: it reads nothing, keeps no selection and no marks, and never sorts (where a row sits is
 * the caller's to say). Instants are text: the decimal digits of microseconds since the Unix epoch. A short list is drawn whole; past a few hundred rows
 * it mounts only the rows in view, measured as they mount, and the day header of the first row in view stays mounted so that it can stick.
 *
 * It is a listbox with one Tab stop: the focus stays on the list and the row it is on is the active descendant. Tab lands on the selected row, or the first.
 * Up and Down move one row (gap rows take the focus too, so they are read), Home and End the first and last (End asks for more when the rows are paged),
 * Page Up and Page Down about one screen. Enter chooses the row and asks the caller to open it; on a gap it asks the caller to move its time to the start of
 * the gap. Space marks the row as end A of a comparison, then B, and a third mark moves A (Escape clears them; Command-click does the same for a pointer).
 * Command-C copies the row under the focus as one line of text. Every row is named in full: the words it draws, in the order it draws them, and the ones it keeps for its tip. Nothing here offers
 * to open a thing that was removed: a row can show history and nothing else. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Logs & history
 * @icon history
 */
export function HistoryList(props: HistoryListProps) {
  return <TimelineList variant="versions" list={props} />;
}
