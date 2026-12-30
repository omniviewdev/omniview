import type { Subject } from '../subject';

// What the Problems tool lists (ch16 S74, S121): what is wrong now. The host keeps the list (its registry, which the window reads page by page through its problems service) and the tool only draws what it answered:
// the window merges, orders and counts nothing. The tool knows no plugin and no product.

/** How bad it is, in the host's scale. Each that is open counts on the tab, whose number has the tone of the worst; an `info` one that could be evaluated is a note, which does not count. */
export type Severity = 'fatal' | 'error' | 'warning' | 'info';

/** A finding of a check, by what the host names it with: what a row of one opens. */
export type FindingRef = {
  readonly plugin: string;
  readonly connection: string;
  readonly id: string;
};

export type Condition = {
  /** The host's id of the row: its identity for as long as the problem lasts. */
  readonly key: string;
  readonly severity: Severity;
  /** The Condition column's word. The cell clips it with an ellipsis. */
  readonly label: string;
  /** The full sentence: the tooltip of the Condition cell, and what a screen reader reads of the row. */
  readonly title: string;
  /** The plugin it comes from, as a person reads it. */
  readonly source: { readonly id: string; readonly name: string };
  /** What it is about: a connection's name, or the plugin's own name. `undefined` when it is about nothing in particular (the Target column says so). */
  readonly target: string | undefined;
  /** The name of the connection the row is of, while there is another to mistake it for. */
  readonly connection?: string | undefined;
  /** Which connection `connection` names: a row that goes nowhere has one too. */
  readonly connectionOf?: { readonly plugin: string; readonly key: string } | undefined;
  /** Where the row goes (`../subject`), or `undefined` when the problem has no page of its own. */
  readonly subject: Subject | undefined;
  /** Where the problem stands when it is not simply open: clearing, silenced by a rule, snoozed, or what was seen before and cannot be confirmed now. */
  readonly state?: 'resolving' | 'suppressed' | 'snoozed' | 'not confirmed' | undefined;
  /** Of a snoozed one, when it shows again: absent for one that does when what it says changes. */
  readonly snoozedUntil?: string | undefined;
  /** Catalog commands offered for this problem. They never replace Open. */
  readonly fixes?: Fixes | undefined;
  /** The finding the row is of, or names: it has a sheet. */
  readonly finding?: FindingRef | undefined;
  /** The row is not the finding's own, it is of a run that names it: the sheet opens by the finding's ids alone. */
  readonly linked?: boolean | undefined;
  /** The finding's check declares a fix that runs: its sheet says what it offers. */
  readonly fixable?: boolean | undefined;
  /** A row that stands for what one check says of the things of one owner: how many of what, and whether they are listed under it. */
  /** With `under`, the head of the problems that are because of it: the count is of those, and `worst` is the worst severity among them where that is worse than its own. */
  readonly group?:
    | {
        readonly id: string;
        readonly count: number;
        readonly owner: string;
        readonly things: string;
        readonly open: boolean;
        readonly under?: boolean | undefined;
        readonly worst?: Severity | undefined;
        readonly loading?: boolean | undefined;
      }
    | undefined;
  /** What the problem is because of, or with `part` what it is part of. Said of a row that does not stand under it. `id` is of a cause that is a problem. */
  readonly cause?:
    | {
        readonly id?: string | undefined;
        readonly name: string;
        readonly label?: string | undefined;
        readonly probable: boolean;
        readonly part: boolean;
        readonly reason?: string | undefined;
      }
    | undefined;
  /** Of a cause that draws nothing under it, how many problems of it are rows of the list. */
  readonly inList?: number | undefined;
  /** Of a muted cause, or one that resolved with what was under it: how many, where nothing is listed under it. */
  readonly under?: number | undefined;
  /** A row listed two steps in: under a folded row that is itself under a head. */
  readonly deep?: boolean | undefined;
  /** A row listed under its group. */
  readonly member?: boolean | undefined;
  /** Of one that resolved: when, as the row says it in the place of its state; then how often, and its connection where no column says it. */
  readonly resolved?: string | undefined;
  readonly more?: string | undefined;
  /** A row that is no problem: the head of what resolved, the times a connection was not read, or one of them. It fills the first column alone, and is a button where `open` says whether what is under it is listed. */
  readonly line?: { readonly text: string; readonly open?: boolean | undefined } | undefined;
};

export type Fixes = ReadonlyArray<{
  readonly label: string;
  readonly disabledReason?: string | undefined;
  readonly destructive?: boolean | undefined;
  readonly run: () => void;
}>;

/** How many of the matching problems have one value of a facet. */
export type FacetCount = { readonly value: string; readonly count: number };

/** What the tool reads. Every member keeps its identity while it says the same: a row that did not change is the very object it was, so a view that reads one member renders only when that member changed. */
export type ProblemsSnapshot = {
  /** The problems that are confirmed, in the host's order. */
  readonly rows: readonly Condition[];
  /** What the host could not evaluate or cannot confirm any more: never on the tab. */
  readonly unsure: readonly Condition[];
  /** How many match, of which `rows` and `unsure` are the first page. */
  readonly total: number;
  /** The ones of `total` that the host could not evaluate or cannot confirm. */
  readonly unsureTotal: number;
  /** How many matching problems are under a head, which `total` does not count. */
  readonly under: number;
  /** What the host could not read of causes, a line for each reason. */
  readonly notRead: readonly string[];
  /** How many of `total` somebody snoozed or suppressed, the ones that could not be evaluated left out: they are none of `open`. */
  readonly putAway: number;
  /** How many problems the host left out, its list being full. */
  readonly leftOut: number;
  readonly severities: readonly FacetCount[];
  readonly categories: readonly FacetCount[];
  /** The search as it was last asked for. */
  readonly query: string;
  /** The search that `rows` and `unsure` answer: another than `query` while its answer is out. */
  readonly answered: string;
  /** Why the host would not run the search, in its words. */
  readonly refusal: string | undefined;
  /** The last read failed: what is listed may be old, and an empty list says nothing. */
  readonly failed: boolean;
  /** A read has answered. */
  readonly loaded: boolean;
  /** What a list with no row says while it is not known of every connection, else `undefined`: it does not say there is nothing. */
  readonly checking: string | undefined;
  /** The connections whose checks are turned off, each as its plugin and its key with a line break between. */
  readonly off: readonly string[];
  /** How many problems are open, whatever is searched for: the number on the tool's tab. */
  readonly open: number;
  /** The open ones that are under a head, which `open` does not count: a search can list them as rows of their own. */
  readonly openUnder: number;
  /** How many rows the search of the notes lists, the stale ones among them, whatever is searched for. A note says what may break later or is weakly secured: it is no problem and is none of `open`. */
  readonly notes: number;
};

/** A problem that resolved: the row it was. `resolved` says when (`02:14 – 02:31`, or `by 06:40` where only the latest it can have been is known), and `times` how often where that was more than once. */
export type ResolvedCondition = Condition & {
  readonly resolved: string;
  readonly times?: string | undefined;
};

/** The times one connection was not read. */
export type GapLine = {
  readonly key: string;
  readonly connection: string;
  /** `Not seen 3 times · 4 h`. */
  readonly summary: string;
  /** `Not seen 4 h`: the time of its gaps together. */
  readonly unseen: string;
  readonly spans: readonly string[];
  /** The latest of its gaps lasts: the host does not see the connection now. */
  readonly lasts: boolean;
};

export type ResolvedSnapshot = {
  /** The latest first, at most one page. */
  readonly rows: readonly ResolvedCondition[];
  readonly total: number;
  readonly gaps: readonly GapLine[];
  /** What the list is from, as a person reads it: empty before the first answer. */
  readonly since: string;
  /** `Not seen 4 h`, the time in which any connection was not read; empty without one. */
  readonly unseen: string;
  /** The rows under the open problems: the head of the group, and where it is open what it lists. Empty while there is nothing to say. */
  readonly listed: readonly Condition[];
  /** The head is to be brought into view. */
  readonly reveal: boolean;
  /** The last read failed: what is here may be old, or nothing. */
  readonly failed: boolean;
};

/** What resolved, as the host keeps it. Each member keeps its identity while it says the same. */
export type Resolved = {
  readonly getSnapshot: () => ResolvedSnapshot;
  readonly subscribe: (listener: () => void) => () => void;
  /** Lists what is under a line, or stops listing it. */
  readonly toggle: (key: string) => void;
  /** Opens the group and asks for it to be brought into view. */
  readonly showAll: () => void;
  readonly revealed: () => void;
  /** Reads again after a read that failed. */
  readonly retry: () => void;
};

export type Problems = {
  /** The same object until something in it changes. */
  readonly getSnapshot: () => ProblemsSnapshot;
  /** Called once after each change of what the tool says. Answers the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Lists what matches this search, in the host's query language: the text is sent as it is. */
  readonly search: (query: string) => void;
  /** Opens what is under a head from elsewhere than its row, folding the list anew where no row draws it. */
  readonly showUnder: (group: string) => void;
  /** Lists the members of a group under its row, or stops listing them. */
  readonly toggle: (group: string) => void;
  /** Reads the list again. */
  readonly retry: () => void;
};

/** How much of what there is to look at is looked at now: what an empty list may claim. */
export type Coverage = {
  /** The connections that count, and how many of them are read now. */
  readonly total: number;
  readonly read: number;
  /** The ones that are not, each with what a person can do about it; with no `run` there is nothing to do now. */
  readonly unread: ReadonlyArray<{
    readonly id: string;
    readonly label: string;
    readonly state: string;
    readonly run?: (() => void) | undefined;
  }>;
  /** The ones that are lost now: not those a person left off, nor those that were never read. */
  readonly lost?: Coverage['unread'] | undefined;
  /** The list of connections is not known. */
  readonly failed: boolean;
  /** The connections were not listed yet: nothing is claimed. */
  readonly pending: boolean;
  /** With `pending`: what the host has of them could not be read, and this asks again. */
  readonly retry?: (() => void) | undefined;
};
