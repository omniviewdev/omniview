import type { ReactElement } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import type { ChipTone } from '../Chip';
import { Icon, type IconName } from '../Icon';
import { Link, type LinkTarget } from '../Link';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { MissingValue } from '../MissingValue';
import { ResourceGlyph } from '../ResourceGlyph';
import { tip } from '../TooltipHost';
import styles from './Matrix.module.css';

export type MatrixMark = {
  /** What the mark says, in words with its numbers ("Read as a variable, 3 times"): its accessible name and its tip. The glyph and the text are for the eye; this is what is read. */
  readonly label: string;
  /** A 16 px glyph from the registry: the relation, or the state of it. */
  readonly icon?: IconName | undefined;
  /** A short text after the glyph, or alone: a count, a code. One line, as short as a figure. */
  readonly text?: string | undefined;
  /** The state the mark is drawn in: its glyph and its text take the role's colour. Never the only cue: the glyph and the label say it. */
  readonly tone?: ChipTone | undefined;
};

export type MatrixHeader = {
  /** Names the row or the column to `cell`, and keys it. Unique among the rows, or among the columns. */
  readonly id: string;
  /** The name, in one line: cut in the middle when it is too long, so that its end stays (a column with a long name is turned upright). */
  readonly label: string;
  /** Where the name goes: it is a link to the destination, through the window's `LinkProvider`. Absent: text. */
  readonly to?: LinkTarget | undefined;
  /** The glyph of the thing the header stands for, as the window's visual store has it, drawn before the name. */
  readonly visual?: VisualRef | undefined;
};

export type MatrixProps = {
  /** What the matrix relates ("Sources used by each unit"): the name of the table and of its scrolling region. */
  readonly label: string;
  /** What the rows are ("Units"): printed in the corner. */
  readonly corner: string;
  readonly rows: readonly MatrixHeader[];
  readonly columns: readonly MatrixHeader[];
  /** The relation of one row to one column, by their ids: a mark, several marks, or `null` for none (a dash). Called once for each pair on every render, so it must be cheap and have no effect. */
  readonly cell: (row: string, column: string) => MatrixMark | readonly MatrixMark[] | null;
} & DataAttributes;

/** How many marks a cell draws before it counts the rest. */
const MOST_MARKS = 3;

/** A column name of more than this many characters turns every column name upright. */
const LEVEL_NAME_LENGTH = 12;

const marksOf = (value: MatrixMark | readonly MatrixMark[] | null): readonly MatrixMark[] => (value === null ? [] : 'label' in value ? [value] : value);

function Mark({ mark }: { readonly mark: MatrixMark }) {
  return (
    <span {...dataAttributes(tip(mark.label))} className={styles.mark} role="img" aria-label={mark.label} data-ov-part="mark" data-ov-tone={mark.tone}>
      {mark.icon === undefined ? null : <Icon name={mark.icon} />}
      {mark.text === undefined || mark.text === '' ? null : (
        <span className={styles.text} data-ov-part="mark-text">
          {mark.text}
        </span>
      )}
    </span>
  );
}

type CellProps = { readonly row: MatrixHeader; readonly column: MatrixHeader; readonly value: MatrixMark | readonly MatrixMark[] | null };

/** What stands where a row and a column cross: a dash for no mark, the mark, or its group of marks with the count of the ones left out. */
function Relation({ row, column, value }: CellProps) {
  const marks = marksOf(value);
  const [first, second] = marks;
  if (first === undefined) {
    return <MissingValue name={`${row.label}, ${column.label}: none`} />;
  }

  if (second === undefined) {
    return <Mark mark={first} />;
  }

  const left = marks.slice(MOST_MARKS);
  const words = left.map((mark) => mark.label);
  return (
    <span className={styles.marks} role="group" aria-label={`${row.label}, ${column.label}`} data-ov-part="marks">
      {marks.slice(0, MOST_MARKS).map((mark, index) => (
        <Mark key={index} mark={mark} />
      ))}
      {left.length === 0 ? null : (
        <span {...dataAttributes(tip(words.join('\n')))} className={styles.more} role="img" aria-label={`${String(left.length)} more: ${words.join(', ')}`} data-ov-part="more">
          {`+${String(left.length)}`}
        </span>
      )}
    </span>
  );
}

/** The name of a row: its glyph, when it has one, and a line that is cut in the middle, or a link. */
function RowName({ header }: { readonly header: MatrixHeader }) {
  const name = <MiddleEllipsis>{header.label}</MiddleEllipsis>;
  return (
    <span className={styles.rowName} data-ov-part="row-name">
      {header.visual === undefined ? null : <ResourceGlyph visual={header.visual.visual} type={header.visual.type} fallback={fallbackOf(header.visual)} size={16} />}
      {header.to === undefined ? name : <Link to={header.to}>{name}</Link>}
    </span>
  );
}

/** The name of a column: its glyph, when it has one, and its text or a link, which the column turns upright when any column name is long and then cuts in the middle (`MiddleEllipsis`) with the whole name as its tip. The glyph and the text are two pieces of one heading: only the text is turned, so that the glyph stays upright on the text's axis. */
function ColumnName({ header, upright }: { readonly header: MatrixHeader; readonly upright: boolean }) {
  const name = upright ? <MiddleEllipsis {...dataAttributes(tip(header.label))}>{header.label}</MiddleEllipsis> : header.label;
  return (
    <span {...dataAttributes(upright ? tip(header.label) : {})} className={styles.heading} data-ov-part="heading">
      {header.visual === undefined ? null : (
        <span className={styles.glyph} data-ov-part="glyph">
          <ResourceGlyph visual={header.visual.visual} type={header.visual.type} fallback={fallbackOf(header.visual)} size={16} />
        </span>
      )}
      <span className={styles.headingText} data-ov-part="heading-text">
        {header.to === undefined ? name : <Link to={header.to}>{name}</Link>}
      </span>
    </span>
  );
}

/**
 * Rows and columns are things, and each cell is one mark of how a row relates to a column (a glyph with a short text, in a state), or a dash for none. It is a table that is as wide as its content and scrolls, with
 * the row names kept in view, in a region that a keyboard can scroll; a mark is an image named by its words and has its words as its tip; a cell with more than three marks counts the rest. A column name longer than twelve
 * characters turns every column name upright, so that the columns stay as narrow as their marks; an upright name that does not fit 96 px is cut in the middle, so that its end stays, and has the whole name as its tip. Row and
 * column names may be links and may have a glyph. It draws nothing without a row or a column. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function Matrix({ label, corner, rows, columns, cell, ...rest }: MatrixProps): ReactElement | null {
  if (rows.length === 0 || columns.length === 0) {
    return null;
  }

  const upright = columns.some((column) => Array.from(column.label.trim()).length > LEVEL_NAME_LENGTH);
  return (
    <div {...dataAttributes(rest)} className={styles.root} role="region" aria-label={label} tabIndex={0} data-ov-part="matrix">
      <table className={styles.table} aria-label={label} data-ov-vertical={upright ? 'true' : undefined}>
        <thead>
          <tr>
            <th className={styles.corner} scope="col" data-ov-part="corner">
              {corner}
            </th>
            {columns.map((column) => (
              <th key={column.id} className={styles.column} scope="col" data-ov-part="column">
                <ColumnName header={column} upright={upright} />
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.id} className={styles.row} data-ov-part="row">
              <th className={styles.rowHeader} scope="row" data-ov-part="row-header">
                <RowName header={row} />
              </th>
              {columns.map((column) => (
                <td key={column.id} className={styles.cell} data-ov-part="cell">
                  <Relation row={row} column={column} value={cell(row.id, column.id)} />
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
