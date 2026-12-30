import { memo } from 'react';
import { cutRuns } from '../../log/runs';
import { wholeEnd, type SourceTag } from '../../log/sources';
import { formatStamp, lineInstant, timeText } from '../../log/time';
import type { LineEntry, LogTimestamps } from '../../log/types';
import type { RowControl } from '../../log/wrapLayout';
import { Icon } from '../Icon';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { MissingValue } from '../MissingValue';
import { LEVELS, Text } from './LogRow';
import styles from './LogView.module.css';

/** Why the line stays cut when the reader asked to expand it: what an engine can scroll is the most the rows may be. */
const REFUSED = 'The log is too tall to expand this line.';

export type LogWrappedRowProps = {
  readonly entry: LineEntry;
  /** The element id: the list's `aria-activedescendant` names it. */
  readonly id: string;
  /** The row's place in the grid, from 1 at the header: the index of the entry in the list plus 2. */
  readonly position: number;
  readonly selected: boolean;
  /** The row holds the current search match: its matches take the accent. */
  readonly current: boolean;
  /** The row is the list's active line (`aria-activedescendant`): a screen reader says its description, which tells that the line is cut and what Enter does, because the control is not a Tab stop. */
  readonly active: boolean;
  /** The pattern to mark matches with. Given only to a line that HAS a match, so a keystroke renders those rows and no other (HLT-12). */
  readonly pattern: RegExp | undefined;
  readonly sourceColumn: boolean;
  readonly timeColumn: boolean;
  readonly levelColumn: boolean;
  readonly source: SourceTag | undefined;
  readonly timestamps: LogTimestamps;
  /** The height of the row, in px: the layout's, which is the row's own height (the text is clipped to it, and a row is never what the browser makes of it). */
  readonly height: number;
  /** The rows of text the row draws: 50 for a line that is cut. */
  readonly rows: number;
  /** The control of a line that is cut: "Show more" while it is cut, "Show less" while it is drawn whole. The list's one click handler answers it, and Enter on the active line does. It is not a Tab stop: the list is the grid's one. */
  readonly control: RowControl | undefined;
  /** The reader asked to expand the line and the content would pass what an engine scrolls: the row says why, beside its control, in a status that is announced. */
  readonly refused: boolean;
  /** The characters of the line to draw while it is cut (a line of a million characters draws the first rows of it and not the rest); 0 draws all of it. */
  readonly cut: number;
  /** The list measures the block of the text when this row is mounted (its text holds a character that is not one cell wide), and says what it measured to the model. */
  readonly measure: boolean;
};

/**
 * One line of a log that wraps (LOGS-MS D11): the row of `LogRow` with the height the layout gave it, and its text in a block of its own, as wide as the columns the layout counted and as high as the rows it counted, so that the browser breaks the line
 * where the model did; the block is what the list measures for a line the arithmetic cannot size. A line of more than 50 rows draws the first of them and a control after them, a real button that is not a Tab stop (the list is the one stop of the grid,
 * and Enter on its active line is the key of the control, which the active row says in its description); the list's click handler answers the button, as it answers the row, so a row has no handler of its own (T-07). The text is the same entry, drawn the same way: the
 * colours of its escapes, the marks of a match, the clock and the tip of it. Memoised on what it draws, as `LogRow` is (HLT-2, MNR-L3): what the layout says is a few numbers, so an append draws no row that was there, and the control is the same button when the line is expanded.
 */
export const LogWrappedRow = memo(function LogWrappedRow({
  entry,
  id,
  position,
  selected,
  current,
  active,
  pattern,
  sourceColumn,
  timeColumn,
  levelColumn,
  source,
  timestamps,
  height,
  rows,
  control,
  refused,
  cut,
  measure,
}: LogWrappedRowProps) {
  const level = entry.level === undefined ? undefined : LEVELS[entry.level];
  const clock = formatStamp(lineInstant(entry), timestamps);
  const text = cut > 0 ? entry.text.slice(0, cut) : entry.text;
  const runs = cut > 0 && entry.runs !== undefined ? cutRuns(entry.runs, cut) : entry.runs;
  const description =
    !active || control === undefined
      ? undefined
      : control === 'more'
        ? `This line is cut after ${String(rows)} rows. Press Enter to show more.`
        : 'This line is shown whole. Press Enter to show less.';
  return (
    <div
      role="row"
      id={id}
      aria-rowindex={position}
      aria-selected={selected ? 'true' : undefined}
      data-ov-chosen={selected ? '' : undefined}
      aria-description={description}
      className={styles.row}
      data-n={entry.n}
      data-ov-level={entry.level}
      data-ov-current={current ? 'true' : undefined}
      data-ov-measure={measure ? 'true' : undefined}
      style={{ '--_h': height, '--_rows': rows }}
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
      <span role="gridcell" className={styles.text}>
        <span className={styles.body} data-ov-body data-ov-selectable>
          <Text text={text} runs={runs} current={current} pattern={pattern} />
        </span>
        {control === undefined ? null : (
          <span className={styles.controls}>
            <button
              type="button"
              tabIndex={-1}
              className={styles.more}
              data-ov-more
              aria-expanded={control === 'less'}
            >
              {control === 'more' ? 'Show more' : 'Show less'}
            </button>
            {/* In the row before it has a word to say: a live region that appears together with its words is not announced. */}
            <span role="status" className={styles.refusal}>
              {refused ? REFUSED : null}
            </span>
          </span>
        )}
      </span>
    </div>
  );
});
