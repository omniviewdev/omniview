import type { VisualRef } from '../../shared/visualRef';
import type { TimeInstant, TimeSpan, TimeZoneMode } from '../TimeAxis';

/**
 * What happened, as a sign and a word on the rail: `created` (+ Created), `first-seen` (+ First seen), `removed` (− Removed), `updated`
 * (≠ Updated) and `relationship` (↔ Relationship). The first thing the history recorded is `first-seen`, never `created`: the thing may
 * be older than the history.
 */
export type HistoryChangeKind = 'created' | 'first-seen' | 'removed' | 'updated' | 'relationship';

/** The tone of a chip: what it says changed. A tone is never the only cue: the text names the change. */
export type HistoryChipTone = 'added' | 'removed' | 'changed' | 'info' | 'muted';

/** One word of what changed: `Restarts 0 → 1`, `Labels 3`. A row draws at most three, then a count. */
export type HistoryChip = {
  readonly text: string;
  readonly tone?: HistoryChipTone | undefined;
};

/** The time of a change: known (`at`), or not (a change found after a gap): then `between` says when it must have happened. */
type KnownTime = { readonly at: TimeInstant; readonly between?: undefined };
type UnknownTime = { readonly at?: undefined; readonly between?: TimeSpan | undefined };

/** The parts of a change row that a list of versions and a list of changes share. */
export type HistoryChange = (KnownTime | UnknownTime) & {
  readonly kind: 'change';
  /** Names the row among the others, stably: the selection, the compare marks and the focus are kept by it. Unique in the list. */
  readonly id: string;
  readonly change: HistoryChangeKind;
  /** A second muted line under the headline: `Was running for 3 d 3 h`. */
  readonly detail?: string | undefined;
  /** What changed, in words. At most three are drawn, then a count of the rest. */
  readonly chips?: readonly HistoryChip[] | undefined;
  /**
   * What the row is drawn as: a 16 px glyph before the headline, resolved by the window's visual source from the keys in the reference
   * (the thing's own, then its type's) and drawn as `fallback` until it has one. It is decorative: the words carry the meaning. A dense row
   * draws none.
   */
  readonly visual?: VisualRef | undefined;
};

/**
 * One version of one thing, in a `HistoryList`: a short headline (`Rollout finished`) and what changed. When the rail's sign and the chips already say what the headline says (a `≠` and `Restarts 1 → 2` under the headline "Changed"), pass `showTitle: false`: the row
 * draws its chips as its content and no headline, and the headline stays the row's accessible name and its copy. A row with no chips draws its headline whatever `showTitle` says.
 */
export type HistoryVersion = HistoryChange & {
  readonly title: string;
  readonly showTitle?: boolean | undefined;
};

/** One change to one of many things, in a `ChangeList`: what it happened to (`Deployment checkout-api`) and what changed. */
export type ChangeEntry = HistoryChange & {
  readonly subject: {
    /** The kind of the thing, in words: it leads the headline in bold. */
    readonly type: string;
    readonly name: string;
  };
};

/**
 * A stretch of time in which nothing was observed. A gap is always drawn, in its place, and says that changes in it are unknown, not
 * absent: it can never be mistaken for "nothing changed". It sits where it happened, between the rows around it.
 */
export type HistoryGap = {
  readonly kind: 'gap';
  readonly id: string;
  readonly span: TimeSpan;
  /** Why nothing was observed, in a sentence: `The connection was lost.` */
  readonly reason: string;
};

/**
 * The point where the history begins: nothing before it was recorded. It is drawn in its place (the oldest end of a list that is
 * newest first), says so in words, and can never be mistaken for "nothing happened before".
 */
export type HistoryStart = {
  readonly kind: 'start';
  readonly id: string;
  readonly at: TimeInstant;
  /** Why it begins there, in a sentence: `Older history was removed to keep 14 days.` */
  readonly text?: string | undefined;
};

/** A row of a `HistoryList`, in the order it is drawn. */
export type HistoryRow = HistoryVersion | HistoryGap | HistoryStart;

/** A row of a `ChangeList`, in the order it is drawn. */
export type ChangeListRow = ChangeEntry | HistoryGap | HistoryStart;

/** The row kinds the list engine draws, whichever list it is for. */
export type TimelineRow = TimelineChange | HistoryGap | HistoryStart;

/** A change row as the engine reads it: a headline from the title of a version, or from the subject of a change. */
export type TimelineChange = HistoryChange & { readonly title?: string | undefined; readonly showTitle?: boolean | undefined; readonly subject?: ChangeEntry['subject'] | undefined };

/** Why a list is empty. Each says a different thing, and the part never merges them: not seeing a change does not mean nothing happened. */
export type HistoryEmptyReason = 'observed' | 'not-observed' | 'before-start';

/** The one command that leads out of an empty list, in the caller's words. */
export type HistoryAction = {
  readonly label: string;
  readonly onSelect: () => void;
};

/**
 * The list holds only part of what exists. The footer says how many are shown and how many exist at least, and offers the way out:
 * more rows (`onLoadMore`), or the caller's own advice (`advice`: `Narrow the window`).
 */
export type HistoryTruncation = {
  /** How many exist at the least: more than the list shows. */
  readonly atLeast: number;
  /** Asks the caller for the next rows. The footer's `Load more` and the End key at the last row call it. */
  readonly onLoadMore?: (() => void) | undefined;
  /** The next rows are being read: `Load more` is busy and does nothing. */
  readonly loadingMore?: boolean | undefined;
  /** Another way out, in the caller's words. */
  readonly advice?: HistoryAction | undefined;
};

/** The two ends of a comparison, in the order they were marked: A, then B. */
export type HistoryCompare = readonly [string | undefined, string | undefined];

/**
 * What only a list of versions takes: the two ends of a comparison, marked A and B on their rows. Space marks the row under the focus, as A and then as
 * B, and a third mark moves A; a mark pressed again is taken off; Escape clears both. Command-click or Control-click does the same for a pointer. The
 * list keeps no marks of its own: `compare` is the caller's, and `onCompareChange` asks for the next pair, so a caller that ignores it changes nothing.
 */
export type HistoryListComparing = {
  /** The ends, in the order they were marked: A, then B. The caller decides which is the earlier. */
  readonly compare?: HistoryCompare | undefined;
  /** The ends change: Space, Command-click, Control-click, or Escape (both undefined). Without it the list is not a comparison and draws only the marks it is given. */
  readonly onCompareChange?: ((ends: HistoryCompare) => void) | undefined;
};

/**
 * How tall a row is: `comfortable` puts the headline, the detail and the chips on their own lines, with the icon before the headline;
 * `dense` puts the headline and the chips on one line and leaves out the icon and the detail, so every fact of a dense row is a chip.
 */
export type HistoryListDensity = 'comfortable' | 'dense';

/** What every state of a list takes. */
export type HistoryListFrame = {
  /** Names the list: `Changes between Dec 4, 00:00 and Dec 5, 00:00`, `Versions of checkout-api`. It says the scope; the list reports its own size. */
  readonly 'aria-label': string;
  /**
   * Which wall clock every time is read and written in: the viewer's own (`local`, the default) or `utc`. It is the choice the time axis takes, so one
   * Local/UTC toggle can drive both.
   */
  readonly zone?: TimeZoneMode | undefined;
  /** The IANA name of the zone `local` means (`America/Chicago`); the viewer's own when left out. The day a row is grouped under, its clock and the words that name it follow it. */
  readonly timeZone?: string | undefined;
  /** Default: `dense` for versions, `comfortable` for changes. */
  readonly density?: HistoryListDensity | undefined;
  /** The name of one row in the headers' and the footer's counts (`change`, `version`). Default follows the list. */
  readonly noun?: string | undefined;
  /** The name of several (`changes`, `versions`). Default follows the list. */
  readonly plural?: string | undefined;
};

/** The rows are being read. Static bars stand in for them; nothing is announced until they arrive. */
export type HistoryListLoading = { readonly state: 'loading' };

/**
 * There are no rows, and the caller says why in its own words. `why` picks the glyph and keeps the three apart: not seeing a change never
 * reads as "nothing changed". `observed` is allowed only when every moment of the window was observed and nothing was left out.
 */
export type HistoryListEmpty = {
  readonly state: 'empty';
  readonly why: HistoryEmptyReason;
  readonly title: string;
  /** One sentence more, for a caller that can carry one. A surface that carries no prose leaves it out: the glyph and the title say which empty it is. */
  readonly text?: string | undefined;
  readonly action?: HistoryAction | undefined;
};

/** A read failed. The rows it replaces are gone, because they no longer match the window; an empty list is never drawn for a failure. */
export type HistoryListFailed = {
  readonly state: 'failed';
  /** What went wrong, in a sentence or two, behind a Details button on the notice. The part adds the heading; without it the heading and the way to try again are all there is. */
  readonly message?: string | undefined;
  readonly onRetry: () => void;
};

/** The rows, and what a person can do with them. */
export type HistoryListReady<Row> = {
  readonly state: 'ready';
  /**
   * In the order they are drawn: the list is never sorted, because where a row sits is the caller's to say (a change found after a gap sits
   * at the gap, and a sort by time would give it a time). Keep the array and the rows stable between renders: the grouping is worked out
   * again when the array changes.
   */
  readonly rows: readonly Row[];
  /** The row shown in full elsewhere. It takes the focus when Tab enters the list, and is scrolled into view when it changes. */
  readonly selectedId?: string | undefined;
  /** A row is chosen, with a click or Enter. Without it the rows cannot be chosen. */
  readonly onSelect?: ((id: string) => void) | undefined;
  /** A gap row is chosen: Enter, or a click. The caller moves its time to the start of the gap. */
  readonly onGapActivate?: ((span: TimeSpan) => void) | undefined;
  /** The list holds part of what exists: the footer says so and offers the way out. */
  readonly truncated?: HistoryTruncation | undefined;
  /** The caller's words at the end of the footer: `Window: Dec 4`. */
  readonly note?: string | undefined;
};
