// The levels of a log are the steps of the severity scale (`SEVERITIES`), in logs' own words: the runtime's log session spells the fourth step `warn` where the scale says `warning`, and the other five are the same word
// (the SDK's severity package sets the mapping out). The view keeps the log's spelling, which its feeds, its rows' `data-ov-level` and an export speak, and reads a glyph, a word and a rank through this table.
import { SEVERITY_RANK } from '../signals/severity';
import type { Severity } from '../signals/vocabulary';
import type { LogLevel } from './types';

/** The step of the scale each level of a log is. */
export const LEVEL_SEVERITY: Readonly<Record<LogLevel, Severity>> = {
  trace: 'trace',
  debug: 'debug',
  info: 'info',
  warn: 'warning',
  error: 'error',
  fatal: 'fatal',
};

const rankOf = (level: LogLevel): number => SEVERITY_RANK[LEVEL_SEVERITY[level]];

/**
 * The rank of each level, the scale's own: trace 1 up to fatal 6, the numbers a log line's level has on the wire. A minimum rank keeps the lines at or above it, and 0 (no minimum) keeps all of them; a line that says
 * no level counts as `info` (the mock's `LEVEL_RANK[level] ?? 1`).
 */
export const LEVEL_RANK: Readonly<Record<LogLevel, number>> = {
  trace: rankOf('trace'),
  debug: rankOf('debug'),
  info: rankOf('info'),
  warn: rankOf('warn'),
  error: rankOf('error'),
  fatal: rankOf('fatal'),
};
