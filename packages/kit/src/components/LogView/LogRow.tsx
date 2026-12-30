import { memo } from 'react';
import { LEVEL_SEVERITY } from '../../log/level';
import { formatStamp, lineInstant, timeText } from '../../log/time';
import { matchRanges, rowRuns, type RowRun } from '../../log/runs';
import { wholeEnd, type SourceTag } from '../../log/sources';
import { structuredOf, textOf, type Structured } from '../../log/structured';
import type { LogEntry, LogLevel, LogTimestamps, PaintedRun } from '../../log/types';
import { SEVERITY_PRESENTATION } from '../../signals/severity';
import { Icon, type IconName } from '../Icon';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { MissingValue } from '../MissingValue';
import styles from './LogView.module.css';

/** The glyph is the severity scale's own for the level's step (`SEVERITY_PRESENTATION`: six glyphs, none shared), the word the level in the capitals a log's level column and a copied line say it in (`TRACE` to `FATAL`, five letters at most). */
const levelOf = (level: LogLevel): { readonly glyph: IconName; readonly word: string } => ({
  glyph: SEVERITY_PRESENTATION[LEVEL_SEVERITY[level]].glyph,
  word: level.toUpperCase(),
});

/** The glyph and the word of each level. The tone is the stylesheet's: a row says its level in `data-ov-level`, and `LogView.module.css` paints the glyph, the word and the edge of the row from it. */
export const LEVELS: Readonly<
  Record<LogLevel, { readonly glyph: IconName; readonly word: string }>
> = {
  trace: levelOf('trace'),
  debug: levelOf('debug'),
  info: levelOf('info'),
  warn: levelOf('warn'),
  error: levelOf('error'),
  fatal: levelOf('fatal'),
};

const NUMBER = new Intl.NumberFormat('en-US');

export type LogRowProps = {
  readonly entry: LogEntry;
  /** The element id: the list's `aria-activedescendant` names it. */
  readonly id: string;
  /** The row's place in the grid, from 1 at the header: the index of the entry in the list plus 2. It is `aria-rowindex`, and it changes when the head goes. */
  readonly position: number;
  readonly selected: boolean;
  /** The row holds the current search match: its matches take the accent. */
  readonly current: boolean;
  /** The pattern to mark matches with. Given only to a line that HAS a match, so a keystroke renders those rows and no other (HLT-12). */
  readonly pattern: RegExp | undefined;
  /** The log has a source column (it has more than one source): every row has a cell for it, and a marker spans one more column. Without one a row is what it was before the column existed. */
  readonly sourceColumn: boolean;
  /** The log has a time column: every log but an excerpt in which no line has a time. */
  readonly timeColumn: boolean;
  /** The log has a level column: every log but an excerpt in which no line has a level. */
  readonly levelColumn: boolean;
  /** The source of the line, drawn in its cell; undefined for a line that names none. The same object for a source until its label changes, so it widens the memo's comparison without adding a render (HLT-2). */
  readonly source: SourceTag | undefined;
  /** The clock the row shows: the viewer's own, or UTC with a Z after it. A choice of the view, the same for every row, so a change draws the rows that are mounted and no other work. */
  readonly timestamps: LogTimestamps;
  /** A line that is JSON is drawn as its message and fields, and not as it was written. */
  readonly formatted: boolean;
};

/** One piece of a row's text: bare text when it has no paint and no mark, one span when it has. */
function Run({ run }: { readonly run: RowRun | PaintedRun }) {
  const mark = 'mark' in run ? run.mark : undefined;
  if (run.hue === undefined && run.bold !== true && mark === undefined) {
    return run.text;
  }

  return (
    <span
      data-ov-hue={run.hue}
      data-ov-bold={run.bold === true ? 'true' : undefined}
      data-ov-mark={mark}
    >
      {run.text}
    </span>
  );
}

/** The text of a line: a string and nothing else for the common line, its painted runs, and the runs a search match cuts. The wrapped row draws it in a block of its own (LogWrappedRow). */
export function Text({
  text,
  runs,
  current,
  pattern,
}: {
  readonly text: string;
  readonly runs: readonly PaintedRun[] | undefined;
  readonly current: boolean;
  readonly pattern: RegExp | undefined;
}) {
  if (pattern === undefined) {
    // The common line: a string and nothing else (HLT-3).
    return runs === undefined ? text : runs.map((run, index) => <Run key={index} run={run} />);
  }

  return rowRuns(text, runs, matchRanges(text, pattern), current ? 'current' : 'found').map(
    (run, index) => <Run key={index} run={run} />,
  );
}

/** A line that is JSON: its message, then its other fields, quieter. A search is marked over both as one text, so a match may run from one into the other. */
function Fields({
  structured: { message, fields },
  current,
  pattern,
}: {
  readonly structured: Structured;
  readonly current: boolean;
  readonly pattern: RegExp | undefined;
}) {
  const rest = fields === '' ? '' : ` ${fields}`;
  if (pattern === undefined) {
    return (
      <>
        {message}
        {rest === '' ? null : <span className={styles.fields}>{rest}</span>}
      </>
    );
  }

  const whole = message + rest;
  const runs = rowRuns(
    whole,
    [{ text: message }, { text: rest }],
    matchRanges(whole, pattern),
    current ? 'current' : 'found',
  );
  let first = 0;
  for (let at = 0; at < message.length; first += 1) {
    at += runs[first]?.text.length ?? message.length;
  }

  return (
    <>
      {runs.slice(0, first).map((run, index) => (
        <Run key={index} run={run} />
      ))}
      <span className={styles.fields}>
        {runs.slice(first).map((run, index) => (
          <Run key={index} run={run} />
        ))}
      </span>
    </>
  );
}

/**
 * One line of the log, or the marker where the feed dropped lines. Memoised on what it draws: the entry (immutable, made once at ingest), whether it is
 * selected or current, the pattern when it has a match, its source when the log has a source column, and the zone of the clock. A flush that appends lines renders none of the rows that
 * were already there (HLT-2, MNR-L3). A plain row is the row, three cells, the level's glyph and its text: no per-row style, no per-row handler (HLT-3, T-07); with a
 * source column it has a cell more, the source's words in a chip whose swatch takes the hue of its value in the series (the mock's `chipOf`); the whole label is the tip of the name when the words are not it, and is
 * otherwise the tip only while the name is cut. The clock is `HH:MM:SS.mmm` in the viewer's time, or `HH:MM:SS.mmmZ`
 * in UTC; its tip is the line's own timestamp (the source's text: the date, the zone and every digit of the fraction), an attribute the one tooltip of the window reads, so a row adds no element and no handler for it.
 */
export const LogRow = memo(function LogRow({
  entry,
  id,
  position,
  selected,
  current,
  pattern,
  sourceColumn,
  timeColumn,
  levelColumn,
  source,
  timestamps,
  formatted,
}: LogRowProps) {
  if (entry.kind !== 'line') {
    return (
      <div
        role="row"
        id={id}
        aria-rowindex={position}
        aria-selected={selected ? 'true' : undefined}
        data-ov-chosen={selected ? '' : undefined}
        className={styles.marker}
        data-n={entry.n}
        data-ov-kind={entry.kind}
      >
        <span
          role="gridcell"
          aria-colspan={1 + Number(timeColumn) + Number(levelColumn) + Number(sourceColumn)}
          className={styles.markerCell}
        >
          <Icon name="status-info" />
          {entry.kind === 'gap'
            ? `${NUMBER.format(entry.dropped)} ${entry.dropped === 1 ? 'line' : 'lines'} dropped`
            : entry.text}
        </span>
      </div>
    );
  }

  const level = entry.level === undefined ? undefined : LEVELS[entry.level];
  const clock = formatStamp(lineInstant(entry), timestamps);
  const read = formatted ? structuredOf(entry) : undefined;
  // A search is shown where it matched: a line that matches only as written is drawn as written.
  const structured =
    read !== undefined &&
    pattern !== undefined &&
    matchRanges(textOf(read), pattern, 1).length === 0
      ? undefined
      : read;
  return (
    <div
      role="row"
      id={id}
      aria-rowindex={position}
      aria-selected={selected ? 'true' : undefined}
      data-ov-chosen={selected ? '' : undefined}
      className={styles.row}
      data-n={entry.n}
      data-ov-level={entry.level}
      data-ov-current={current ? 'true' : undefined}
    >
      {timeColumn ? (
        <span
          role="gridcell"
          className={styles.time}
          data-ov-tip={clock === '' ? undefined : timeText(entry)}
        >
          {clock}
        </span>
      ) : null}
      {levelColumn ? (
        <span role="gridcell" className={styles.level}>
          {level === undefined ? (
            <MissingValue name="No level" />
          ) : (
            <>
              <Icon name={level.glyph} />
              {level.word}
            </>
          )}
        </span>
      ) : null}
      {sourceColumn ? (
        <span role="gridcell" className={styles.source}>
          {source === undefined ? null : (
            <span className={styles.chip} data-ov-hue={source.hue}>
              <MiddleEllipsis
                tail={wholeEnd(source.text)}
                data-ov-tip={source.text === source.label ? undefined : source.label}
              >
                {source.text}
              </MiddleEllipsis>
            </span>
          )}
        </span>
      ) : null}
      <span role="gridcell" className={styles.text} data-ov-selectable>
        {structured === undefined ? (
          <Text text={entry.text} runs={entry.runs} current={current} pattern={pattern} />
        ) : (
          <Fields structured={structured} current={current} pattern={pattern} />
        )}
      </span>
    </div>
  );
});
