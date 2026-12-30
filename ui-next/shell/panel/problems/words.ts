import { timeText } from '@omniviewdev/kit';
import type { StatusRole } from '@omniviewdev/kit';
import type { Condition, Severity } from './types';

// The words of the Problems tool's body (ch16 S121; the mock's shell-panel.js 2211-2238): what its table is called, what its footer counts, what a missing target and a row with no page say, and how a row's open button is
// named. One place, so the body and its tests say the same words. The words of the tool's tab and of its empty state are in `./tool.ts`.

/** The table's name: the view's one scroll region, and the plural of what it lists. */
export const PROBLEMS_LABEL = 'Problems';

/** The name of the search field. */
export const SEARCH_LABEL = 'Search problems';

/** The name of the group of what the host could not evaluate. */
export const UNSURE_LABEL = "Couldn't evaluate";

/** What a search that matches nothing says, and what a list that could not be read says: never that there is nothing wrong. */
export const NO_MATCH = 'No problem matches';
export const READ_FAILED = "Couldn't read the list of problems";

/** The group of what resolved, under the open ones; also the word of Home's card. */
export const RESOLVED_LABEL = 'Resolved';

export const RETRY_LABEL = 'Retry';

/** What the tool says of the problems that the host's list had no room for. */
export const leftOutLabel = (count: number): string =>
  `${String(count)} more ${count === 1 ? 'problem is' : 'problems are'} not listed: the list is full.`;

/** Until when a snoozed problem is hidden: the time that the host says, or none for one that shows again when what it says changes. */
export const snoozedWords = (until: string | undefined): string =>
  until === undefined || until === ''
    ? 'Snoozed until it changes'
    : `Snoozed until ${timeText(Date.parse(until), 'near')}`;

/** What the footer counts: `1 problem`, `8 problems`. The footer prints the nouns as they are written here. */
export const PROBLEM_NOUNS = { one: 'problem', other: 'problems' } as const;
/** What the foot counts where a search found notes alone, and where it found both. */
export const NOTE_NOUNS = { one: 'note', other: 'notes' } as const;
export const MIXED_NOUNS = { one: 'problem or note', other: 'problems and notes' } as const;

/** The word of the chip of the notes, beside their number: their severity. */
export const NOTES_CHIP = 'info';

/** What the dash of an empty Connection cell is named by. */
export const NO_CONNECTION = 'No connection';

/** What the dash of an empty Target cell is named by: the dash is drawn, the words are read (`MissingValue`). */
export const NO_TARGET = 'No target';

/** Why a row whose condition has no subject cannot be opened: the button stays where it is and says so, to the keyboard and a screen reader as well as to the pointer. */
export const NO_PAGE = 'This problem has no page of its own';

/** The kit's role of each severity: the glyph of the Condition cell is the role's, and the word beside it is the condition's own. A warning is `attention`: it needs a look, and nothing is broken. */
export const ROLE_OF: Readonly<Record<Severity, StatusRole>> = {
  fatal: 'error',
  error: 'error',
  warning: 'attention',
  info: 'info',
};

/** What a row is about, and its connection where the row names one that the object does not. */
const aboutOf = (
  condition: Condition,
): { readonly object: string; readonly connection: string | undefined } => {
  const object = condition.target ?? condition.source.name;
  return { object, connection: condition.connection === object ? undefined : condition.connection };
};

const within = (connection: string | undefined): string =>
  connection === undefined ? '' : ` (${connection})`;

/** The name of the button of a folded row, which is pressed while its members are listed. */
export const membersLabel = (group: NonNullable<Condition['group']>, connection?: string): string =>
  `List the ${String(group.count)} ${group.things} of ${group.owner}${within(connection)}`;

export const underIt = (count: number): string =>
  `${String(count)} ${count === 1 ? 'problem' : 'problems'} under it`;
export const inTheList = (count: number): string =>
  `${String(count)} ${count === 1 ? 'problem' : 'problems'} of it in the list`;
export const headLabel = (condition: Condition, count: number): string =>
  `${String(count)} ${count === 1 ? 'problem' : 'problems'} under ${condition.label}${condition.target === undefined ? '' : ` (${condition.target})`}${within(condition.connection)}`;
export const causeLabel = (cause: NonNullable<Condition['cause']>): string =>
  `${cause.part ? 'Part of' : cause.probable ? 'Probably caused by' : 'Caused by'} ${cause.name}`;

/** How many problems rows stand for: a folded row for all of its members, which are not counted again where they are listed. */
export const problemCount = (rows: readonly Condition[]): number =>
  rows.reduce(
    (count, row) =>
      row.member === true
        ? count
        : count + (row.group === undefined || row.group.under === true ? 1 : row.group.count),
    0,
  );

export const DETAILS_ICON = 'info';

/** The name of the button that opens a finding's sheet: what is wrong, and with what. */
const whichOf = (condition: Condition): string => {
  const { object, connection } = aboutOf(condition);
  return `${condition.label} (${connection === undefined ? object : `${object}, ${connection}`})`;
};

export const detailsLabel = (condition: Condition): string => `Details of ${whichOf(condition)}`;

export const FIX_ICON = 'wrench';

/** The name of the button that opens the sheet of a finding with a fix: the fix is chosen there. */
export const fixLabel = (condition: Condition): string => `Fix ${whichOf(condition)}`;

/** The name of a row's open button: the action and its object (`Open north`), the object being what the row is about, else the plugin it is from. */
export const openLabel = (condition: Condition): string => {
  const { object, connection } = aboutOf(condition);
  return `Open ${object}${within(connection)}`;
};
