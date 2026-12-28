// The wire of log contract v2, as the runtime reads and writes it: the payloads of the two topics of a session (backend/pkg/plugin/logsv2/doc.go) and the requests of the service's calls. Pure functions, with no state of a session in them.
//
// What comes in is read leniently. A payload is JSON that the host wrote, and the host may be newer than this runtime: a member that is absent, of another type, or a name this runtime does not know leaves the value out and never throws. What goes out is
// written exactly as the host decodes it (strictly: a member it does not list is refused).

import type {
  LogLineLevel,
  LogLineOrigin,
  LogSessionCause,
  LogSessionSourceState,
  LogSessionSummary,
  LogSessionWaitingReason,
  LogSourceFilter,
  LogSourceSelection,
} from './logSessionTypes';

/** The labels of a source that has none: one frozen object, so that a change attempted anywhere fails at once and cannot hand the next source labels. */
export const NO_LABELS: Readonly<Record<string, string>> = Object.freeze({});

/** The level a line's number names; a number the host's contract has not given a name is none. */
export const LEVELS: ReadonlyArray<LogLineLevel | undefined> = [
  undefined,
  'trace',
  'debug',
  'info',
  'warn',
  'error',
  'fatal',
];
/** Where a line's number says it comes from: unspecified and the source's current instance are `current`; a number a newer plugin sends is read as `current` too. */
export const ORIGINS: readonly LogLineOrigin[] = ['current', 'current', 'previous', 'system'];

/** A JSON object: what is neither null nor an array. */
export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** A string that says something: what is empty, or no string, is none. */
const text = (value: unknown): string | undefined =>
  typeof value === 'string' && value !== '' ? value : undefined;

/** A count the plugin may not know: a number is it, and null (the host leaves an unknown count out, which Go's nil pointer makes null) and anything else is not. */
const count = (value: unknown): number | undefined =>
  typeof value === 'number' ? value : undefined;

/** A number the host always sends; one that is absent is 0. */
const whole = (value: unknown): number => (typeof value === 'number' ? value : 0);

export function positiveInteger(name: string, value: number): number {
  if (!Number.isInteger(value) || value < 1) {
    throw new RangeError(`${name} must be a positive integer`);
  }
  return value;
}

export function nonNegativeInteger(name: string, value: number): number {
  if (!Number.isInteger(value) || value < 0) {
    throw new RangeError(`${name} must be a non-negative integer`);
  }
  return value;
}

export function required(name: string, value: unknown): string {
  if (typeof value !== 'string' || value === '') {
    throw new TypeError(`${name} is required`);
  }
  return value;
}

/** The labels of a source, or the shared empty object when it has none. A record that is read is frozen, so that the snapshot and the table of the session can share it. */
export function labelsOf(value: unknown): Readonly<Record<string, string>> {
  if (!isRecord(value)) {
    return NO_LABELS;
  }
  for (const key in value) {
    if (Object.prototype.hasOwnProperty.call(value, key)) {
      return Object.freeze(value as Record<string, string>);
    }
  }
  return NO_LABELS;
}

/** Whether two sets of labels hold the same values. */
export function sameLabels(
  a: Readonly<Record<string, string>>,
  b: Readonly<Record<string, string>>,
): boolean {
  if (a === b) {
    return true;
  }
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length && keys.every((key) => a[key] === b[key]);
}

// The second that the last time was in, and the text of that second up to its fraction: lines come in bursts, and a burst is a few seconds.
let secondSeen = -1;
let secondText = '';

/**
 * A line's time as the kit reads it: RFC 3339 in UTC, with the microseconds the host gave (`2026-11-19T10:00:00.123456Z`). The host writes epoch microseconds, and 0 when a line has no time (it fits a JavaScript number until the year 2255).
 * A number that is no time, and what is no number, is '', which is how a line with no time is told.
 */
export function timestampOf(micros: unknown): string {
  const all = typeof micros === 'number' ? Math.floor(micros) : 0;
  if (!(all >= 1) || all > Number.MAX_SAFE_INTEGER) {
    return '';
  }
  const second = Math.floor(all / 1_000_000);
  if (second !== secondSeen) {
    secondText = new Date(second * 1000).toISOString().slice(0, 19);
    secondSeen = second;
  }
  return `${secondText}.${String(all - second * 1_000_000).padStart(6, '0')}Z`;
}

/** The id that a source's lines and listing carry: the id the plugin gave it, and for a session with several origins that id after its origin's number and a slash. */
export function sourceIdOf(origin: number, id: string, several: boolean): string {
  return several ? `${String(origin)}/${id}` : id;
}

/** The reference of a source on the wire. */
export interface SourceRefWire {
  readonly origin: number;
  readonly id: string;
}

const ORIGIN_PREFIX = /^(\d+)\/([\s\S]*)$/;

/** The reference of a source from the id that names it (the inverse of `sourceIdOf`: an origin has no slash in it, so the first slash ends it). */
export function refOf(sourceId: string, several: boolean): SourceRefWire {
  if (!several) {
    return { origin: 0, id: sourceId };
  }
  const match = ORIGIN_PREFIX.exec(sourceId);
  if (match === null) {
    throw new TypeError(
      `A source of a session with several origins is named by its origin and its id, as "0/${sourceId}"; got "${sourceId}"`,
    );
  }
  return { origin: Number(match[1]), id: match[2] ?? '' };
}

/** A source, as a listing, a page or an event says it, once it is read. */
export interface ParsedSource {
  /** What lines name: see `sourceIdOf`. */
  readonly id: string;
  readonly origin: number;
  /** The id the plugin gave it, inside its origin. */
  readonly plain: string;
  readonly kind: string;
  readonly default: boolean;
  readonly label: string;
  readonly labels: Readonly<Record<string, string>>;
  readonly state: LogSessionSourceState;
  readonly message: string | undefined;
  readonly code: string | undefined;
  readonly waitingReason: LogSessionWaitingReason | undefined;
  readonly selected: boolean;
  readonly pinned: boolean;
}

const STATES: readonly LogSessionSourceState[] = [
  'available',
  'waiting',
  'pending',
  'connecting',
  'streaming',
  'reconnecting',
  'ended',
  'failed',
  'removed',
];

/**
 * A source as the host writes it (`SourceInfo`), or undefined when it is not one this runtime can place: no id, or a state it does not know (the host says "unknown" for a state its own contract has not named). A source with no label is
 * named by its id.
 */
export function parseSource(value: unknown, several: boolean): ParsedSource | undefined {
  if (!isRecord(value) || typeof value.id !== 'string') {
    return undefined;
  }
  const state = STATES.find((each) => each === value.state);
  if (state === undefined) {
    return undefined;
  }
  const origin = typeof value.origin === 'number' ? value.origin : 0;
  const id = sourceIdOf(origin, value.id, several);
  return {
    id,
    origin,
    plain: value.id,
    kind: typeof value.kind === 'string' ? value.kind : '',
    default: value.default === true,
    label: text(value.label) ?? id,
    labels: labelsOf(value.labels),
    state,
    message: text(value.failure_message) ?? text(value.ended_message),
    code: text(value.failure_code),
    waitingReason:
      value.waiting_reason === 'limit' || value.waiting_reason === 'breaker'
        ? value.waiting_reason
        : undefined,
    selected: value.selected === true,
    pinned: value.pinned === true,
  };
}

/** The counts of a session as the host writes them (`Summary`), or undefined when the value is none. */
export function parseSummary(value: unknown): LogSessionSummary | undefined {
  if (!isRecord(value)) {
    return undefined;
  }
  return {
    total: count(value.total),
    selected: count(value.selected),
    streaming: whole(value.streaming),
    waiting: count(value.waiting),
    pending: count(value.pending),
    failed: count(value.failed),
    failureClass: text(value.failure_class) ?? '',
    limit: whole(value.limit),
    ceiling: whole(value.ceiling),
    revision: whole(value.revision),
    catalogStopped: value.catalog_stopped === true,
  };
}

/** How a session's end shows: a state of the feed, the failure to say when it is one, and the words the end carried. */
export interface SessionEnd {
  readonly state: 'ended' | 'failed';
  readonly cause: LogSessionCause | undefined;
  /** The words the end carried, whatever its cause (a read that completed names the sources it did not read); none when it carried none. A failure's default words are its cause's and not these. */
  readonly message: string | undefined;
}

/**
 * What a session's end is, from the cause the host gives. A session that was closed, or ran out of work, or ended for a cause this runtime does not know has simply ended: the event that tells it says that nothing follows, whatever the cause. One
 * that its plugin failed, and one whose plugin stopped or whose connection to it was lost (which the plugin could not say, so the host does), has failed, in the host's words.
 */
export function endOf(cause: unknown, message: unknown): SessionEnd {
  const words = text(message);
  switch (cause) {
    case 'failed':
      return {
        state: 'failed',
        cause: { stage: 'session', message: words ?? 'The log session failed.' },
        message: words,
      };
    case 'plugin-stopped':
      return {
        state: 'failed',
        cause: { stage: 'session', message: words ?? 'The plugin stopped.' },
        message: words,
      };
    case 'connection-lost':
      return {
        state: 'failed',
        cause: { stage: 'session', message: words ?? 'The connection to the plugin was lost.' },
        message: words,
      };
    default:
      return { state: 'ended', cause: undefined, message: words };
  }
}

/** The number the host gave a payload of lines (`seq`, from 1), which the window acknowledges: a whole number above 0, and none for what is not one (a host that numbers no payload). */
export function seqOf(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : undefined;
}

/** How many lines of which `n` the host dropped, from the `dropped` member of a payload of lines: the pairs that are a number of a line and a count above 0. */
export function dropsOf(value: unknown): ReadonlyArray<readonly [n: number, count: number]> {
  if (!isRecord(value)) {
    return NO_DROPS;
  }
  const drops: Array<readonly [number, number]> = [];
  for (const key of Object.keys(value)) {
    const n = Number(key);
    const lost = value[key];
    // The key is the number written the way JSON writes it ("12"): "012", "1e1" and "" are no n.
    if (
      String(n) === key &&
      Number.isInteger(n) &&
      n >= 0 &&
      typeof lost === 'number' &&
      Number.isInteger(lost) &&
      lost > 0
    ) {
      drops.push([n, lost] as const);
    }
  }
  return drops;
}
const NO_DROPS: ReadonlyArray<readonly [n: number, count: number]> = [];

/** A filter as the host decodes it. */
export interface FilterWire {
  readonly key: string;
  readonly values: string[];
  readonly not: boolean;
}

/** The filters of a query or a rule as the host decodes them, each with its own copy of the values. */
export function filtersWire(filters: readonly LogSourceFilter[]): FilterWire[] {
  return filters.map(({ key, values, not }) => ({ key, values: [...values], not: not ?? false }));
}

/** A selection as the host decodes it. */
export interface SelectionWire {
  readonly rules: Array<{
    readonly defaults_only: boolean;
    readonly text: string;
    readonly where: FilterWire[];
  }>;
  readonly include: SourceRefWire[];
  readonly exclude: SourceRefWire[];
}

/** A selection as the host decodes it: the names of the sources it holds become their references, and a name that does not say its origin in a session of several origins throws. */
export function selectionWire(selection: LogSourceSelection, several: boolean): SelectionWire {
  return {
    rules: selection.rules.map((rule) => ({
      defaults_only: rule.defaultsOnly ?? false,
      text: rule.text ?? '',
      where: filtersWire(rule.where ?? []),
    })),
    include: selection.include.map((id) => refOf(id, several)),
    exclude: selection.exclude.map((id) => refOf(id, several)),
  };
}
