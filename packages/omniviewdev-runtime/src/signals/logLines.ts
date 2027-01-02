/**
 * The payloads of a log as the host writes them (`backend/pkg/signals/desktop/log_reader.go` and `log_lines.go`), read into what the session of a log works with. The lines are columns: a line is made one object here and nothing of it is read again. The places to
 * color of a line stay the short text that they came as, which a view reads when it draws the line.
 */

import type { SessionSource } from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/models';
import type { LogLineLevel, LogSourceReplay } from './logTypes';

/** The level that the digit of a line names. */
const LEVELS: ReadonlyArray<LogLineLevel | undefined> = [
  undefined,
  'trace',
  'debug',
  'info',
  'warn',
  'error',
  'fatal',
];

/** The flags of a line. */
export const MARKER = 1;
export const PREVIOUS = 2;
export const SYSTEM = 4;
export const REPLAY = 8;

/** A source as a payload says it: what a report says, its number in the lines, where it stands in its replay, and whether it left the session. */
export type HostSource = SessionSource & {
  readonly n: number;
  readonly replay: LogSourceReplay;
  readonly retired: boolean;
};

export interface LogState {
  readonly fresh?: boolean;
  readonly status: 'starting' | 'streaming' | 'ended';
  readonly cause: string;
  readonly opening: { readonly ready: number; readonly of: number } | null;
  readonly sources?: readonly HostSource[];
  readonly gone?: readonly number[];
  readonly summary?: Readonly<Record<string, unknown>>;
}

/** What one line of a payload is. */
export interface HostLine {
  readonly seq: number;
  /** The number of its source. */
  readonly source: number;
  readonly flags: number;
  readonly atUs: number | undefined;
  readonly text: string;
  readonly level: LogLineLevel | undefined;
  /** The places to color; undefined for none. */
  readonly spans: string | undefined;
}

const unreadable = (): never => {
  throw new Error('signals: lines that the window cannot read');
};
const list = <Item>(value: unknown, length: number): readonly Item[] =>
  Array.isArray(value) && value.length === length ? (value as Item[]) : unreadable();

/** How the log stands. A status that this window does not know cannot be shown, and ends the session. */
export function stateOf(value: unknown): LogState {
  const state = value as LogState | null;
  return state?.status === 'starting' || state?.status === 'streaming' || state?.status === 'ended'
    ? state
    : unreadable();
}

const DIGITS = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';

/** The flags of lines: a number of a source map for each, whose every digit but the last is 32 or more. */
function flagsOf(text: string, length: number): number[] {
  const flags: number[] = [];
  let value = 0;
  let shift = 0;
  for (const digit of text) {
    const bits = DIGITS.indexOf(digit);
    value |= (bits & 31) << shift;
    shift += 5;
    if (bits < 32) {
      flags.push(value);
      value = 0;
      shift = 0;
    }
  }

  return flags.length === length ? flags : unreadable();
}

/** Gives each line of a payload in turn. */
export function eachLine(value: unknown, take: (line: HostLine) => void): void {
  const columns = value as {
    readonly first: number;
    readonly levels: string;
    readonly flags: string;
    readonly sources: unknown;
    readonly times: unknown;
    readonly texts: unknown;
    readonly spans: unknown;
  };
  const { first, levels } = columns;
  if (!Number.isSafeInteger(first) || typeof levels !== 'string') {
    unreadable();
  }

  const { length } = levels;
  const flags = flagsOf(columns.flags, length);
  const sources = list<number>(columns.sources, length);
  const times = list<number | null>(columns.times, length);
  const texts = list<string>(columns.texts, length);
  const spans = list<string>(columns.spans, length);
  let at = 0;
  for (let index = 0; index < length; index += 1) {
    const step = times[index] as number | null;
    at += step ?? 0;
    take({
      seq: first + index,
      source: sources[index] as number,
      flags: flags[index] as number,
      atUs: step === null ? undefined : at,
      text: texts[index] as string,
      level: LEVELS[levels.charCodeAt(index) - 48],
      spans: spans[index] === '' ? undefined : (spans[index] as string),
    });
  }
}
