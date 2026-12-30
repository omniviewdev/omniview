import type { TimeStyle } from '../../signals/formatTime';
import type { UnitId } from '../../signals/vocabulary';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import type { IconName } from '../Icon';
import type { LinkTarget } from '../Link';
import type { MissingValueState } from '../MissingValue';
import type { StatusRole } from '../Status';

// The closed set of values a page draws in a cell, a row of a section or a fact: `omniview.cell/v1`. A cell is a plain object with a `kind`: data, never a function, a node or a colour, so it can cross a
// boundary and be checked there (the runtime's `admitCell`, against the golden corpus in its `cell-corpus` directory). The vocabulary's id is named once by whatever carries cells (a document, an offer), so a cell has no
// tag of its own. `CellView` draws every kind; a cell a plugin draws in its own React code is typed and needs no admission.
//
// Amounts are in the base unit of an id of the signal vocabulary (`UnitId`): bytes, seconds, cores, a ratio of 0 to 1. The scaling to KiB, ms or millicores happens in `formatUnit` and nowhere else. An instant is epoch milliseconds.
// A missing value is the `none` cell and never an empty string, a zero or a phrase; its `state` tells what is not told from what is not there. An optional member that does not apply is left out.

/** Words: a name, an address, a version, a count of words. `tip` says what the cell cuts or abbreviates (the whole list behind `a, b +2`); without it the tip is the text. `mono`, which plugins built before 0.39 send, is admitted and draws nothing. */
export type TextCell = {
  readonly kind: 'text';
  readonly text: string;
  /** The text is code, or is compared letter by letter: a command, an expression, a hash, an ARN. The code face, except in a list, which has none. A name, a number, an address, a port and a version are words. */
  readonly code?: boolean;
  /** @deprecated Since 0.39 nothing is drawn for it: a name, a number, an address and a version are text. Say `code` for a command, an expression or a hash. */
  readonly mono?: boolean;
  readonly tip?: string;
};

/** A state: the glyph of its role beside the platform's own word. The role is one of the kit's seven; a cell never carries a colour. */
export type StatusCell = {
  readonly kind: 'status';
  readonly label: string;
  readonly role: StatusRole;
  /** Work that waits to start (a clock) rather than work under way (the loader). Only with the `progress` role. */
  readonly queued?: boolean;
  /** Says what the word alone does not. */
  readonly tip?: string;
};

/** The time since an instant, in one unit (`17d`), kept current by the page's one age clock; the instant and the span in words are the tip, read when the cell mounts. */
export type AgeCell = { readonly kind: 'age'; readonly at: number };

/** The span of a task or a run (`6 min 12 s`). Without `until` it is still going: the span since `since`, kept current by the page's one age clock. */
export type ElapsedCell = {
  readonly kind: 'elapsed';
  readonly since: number;
  readonly until?: number;
};

/** An instant as a wall clock, in the viewer's zone: the clock, the day or both (`datetime`, the default). */
export type TimeCell = { readonly kind: 'time'; readonly at: number; readonly show?: TimeStyle };

/** A reference to another thing: a link to its page, or plain text when there is none. `to` is a destination the plugin resolved when it made the row. */
export type RefCell = {
  readonly kind: 'ref';
  readonly text: string;
  readonly to?: LinkTarget;
  readonly tip?: string;
};

/**
 * No value. With no `state` there is none, or it does not apply: the dash, whose `reason` is for assistive technology and is not drawn. With one the value is not told: a quiet glyph, never the dash, whose tip says the word and the `reason`.
 */
export type NoneCell = {
  readonly kind: 'none';
  /** Why it is not told: `unknown`, nobody knows; `refused`, it is not shared with the plugin; `forbidden`, the person has no access. None of them is a warning. A host older than this member refuses the cell and draws the dash. */
  readonly state?: Exclude<MissingValueState, 'none'>;
  readonly reason?: string;
};

/** A figure, its digits all of one width: `unit` says how it reads (`percent`, `count`); none is a plain number. `precision` is the most fraction digits, 0 to 20. */
export type NumberCell = {
  readonly kind: 'number';
  readonly value: number;
  readonly unit?: UnitId;
  readonly precision?: number;
};

/** An amount with its unit: `1,558 MiB`, `250 m`, `2.5 min`. */
export type QuantityCell = {
  readonly kind: 'quantity';
  readonly value: number;
  readonly unit: UnitId;
};

/** One step of a ratio's tones: from `at` up (0 to 1), the meter takes `tone`. */
export type RatioThreshold = { readonly at: number; readonly tone: ChipTone };

/** A share of a whole on a meter. `label` names what is measured (it is not drawn); `text` is the amount in the plugin's words beside the bar (`1900m of 2`), the share as a percent when it is left out. The tone is the highest threshold at or below the value. */
export type RatioCell = {
  readonly kind: 'ratio';
  /** 0 to 1. */
  readonly value: number;
  readonly label: string;
  readonly text?: string;
  readonly thresholds?: readonly RatioThreshold[];
};

/** One tag: its words, the value that goes with them (`env: prod`), its tone and glyph, and where it leads. */
export type CellTag = {
  readonly text: string;
  readonly value?: string;
  readonly tone?: ChipTone;
  readonly icon?: IconName;
  readonly to?: LinkTarget;
};

/** A row of chips in one line: the first eight are drawn, and the ones that do not fit the cell, with the rest, are one `+N`. */
export type TagsCell = { readonly kind: 'tags'; readonly items: readonly CellTag[] };

/** A yes or a no. With its default words it reads as plain words; with words of the plugin's own (`Enabled`, `Disabled`) it is a state with a mark. Any other mapping of a word to a state is a `status`. */
export type BoolCell = {
  readonly kind: 'bool';
  readonly value: boolean;
  readonly trueLabel?: string;
  readonly falseLabel?: string;
};

/** What a check found: the most severe finding and how many there are. No finding is the `none` cell. The severities are the steps of the severity scale of the same names; a finding has no trace or debug, and a fatal one is an `error` here (the SDK's severity package sets out the mapping). */
export type FindingCell = {
  readonly kind: 'finding';
  readonly worst: 'error' | 'warning' | 'info';
  /** At least 1. */
  readonly count: number;
};

/** One mark of a matrix: `all` for every one, `some` for the ones the tip names, `none` for a column the row does not have (drawn blank). */
export type MarkCell = {
  readonly kind: 'mark';
  readonly state: 'all' | 'some' | 'none';
  readonly tip?: string;
};

/** The recent samples of a value, oldest first; `null` is a gap. `label` names the line and is read with the newest sample, in `unit`. */
export type SparklineCell = {
  readonly kind: 'sparkline';
  readonly label: string;
  readonly values: ReadonlyArray<number | null>;
  readonly unit?: UnitId;
};

/** One part of a bar. A part with no tone takes the next hue of the kit's data palette. */
export type StackBarCellPart = {
  readonly label: string;
  readonly value: number;
  readonly tone?: ChipTone | DataColor;
};

/** The parts of a whole in one thin bar. `label` names what the bar divides (it is not drawn). */
export type StackBarCell = {
  readonly kind: 'stackbar';
  readonly label: string;
  readonly parts: readonly StackBarCellPart[];
};

/** Every cell of the vocabulary. */
export type Cell =
  | TextCell
  | StatusCell
  | AgeCell
  | ElapsedCell
  | TimeCell
  | RefCell
  | NoneCell
  | NumberCell
  | QuantityCell
  | RatioCell
  | TagsCell
  | BoolCell
  | FindingCell
  | MarkCell
  | SparklineCell
  | StackBarCell;

export type CellKind = Cell['kind'];
