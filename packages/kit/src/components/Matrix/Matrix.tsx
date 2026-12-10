import { useId, useState, type ReactElement } from 'react';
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
  /** The name. A row or an upright column cuts long text in the middle; an expanded column shows the full name on a slope. */
  readonly label: string;
  /** Where the name goes: it is a link to the destination, through the window's `LinkProvider`. Absent: text. */
  readonly to?: LinkTarget | undefined;
  /** The glyph of the thing the header stands for, as the window's visual store has it, drawn before the name. */
  readonly visual?: VisualRef | undefined;
  /** Row headers only: a condition shared by all marks in this row. The first value is shown in full, with a disclosure for any others. */
  readonly qualifier?: { readonly label: string; readonly values: readonly string[] } | undefined;
};

export type MatrixProps = {
  /** What the matrix relates ("Sources used by each unit"): the name of the table and of its scrolling region. */
  readonly label: string;
  /** What the rows are ("Units"): printed in the corner. */
  readonly corner: string;
  readonly rows: readonly MatrixHeader[];
  readonly columns: readonly MatrixHeader[];
  /** By default the matrix fits its content. `expanded` fills its container and angles column labels over their marks. Both layouts scroll when necessary. */
  readonly layout?: 'content' | 'expanded' | undefined;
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

type Qualifier = NonNullable<MatrixHeader['qualifier']>;

/** Only a row with multiple values needs disclosure state; only an open disclosure visits the remaining values. */
function MoreValues({ qualifier, row }: { readonly qualifier: Qualifier; readonly row: string }) {
  const [open, setOpen] = useState(false);
  const listId = useId();
  const caption = open ? 'Show fewer' : `+${String(qualifier.values.length - 1)}`;
  return (
    <>
      {' '}
      <button
        type="button"
        tabIndex={0}
        className={styles.toggle}
        aria-label={`${caption}: ${qualifier.label} for ${row}`}
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        onClick={() => setOpen(!open)}
      >
        {caption}
      </button>
      {open ? (
        <div id={listId} className={styles.values} data-ov-part="qualifier-values">
          {qualifier.values.slice(1).join('\n')}
        </div>
      ) : null}
    </>
  );
}

/** The name of a row: its glyph, when it has one, and a line that is cut in the middle, or a link. */
function RowName({ header }: { readonly header: MatrixHeader }) {
  const name = <MiddleEllipsis>{header.label}</MiddleEllipsis>;
  return (
    <>
      <span className={styles.rowName} data-ov-part="row-name">
        {header.visual === undefined ? null : <ResourceGlyph visual={header.visual.visual} type={header.visual.type} fallback={fallbackOf(header.visual)} size={16} />}
        {header.to === undefined ? name : <Link to={header.to}>{name}</Link>}
      </span>
      {header.qualifier !== undefined && header.qualifier.values.length > 0 ? (
        <div className={styles.qualifier} data-ov-part="row-qualifier">
          <span className={styles.qualifierLabel}>{header.qualifier.label}:</span>{' '}
          <span data-ov-part="qualifier-value">{header.qualifier.values[0]}</span>
          {header.qualifier.values.length > 1 ? <MoreValues qualifier={header.qualifier} row={header.label} /> : null}
        </div>
      ) : null}
    </>
  );
}

/** The glyph stays upright. Only the name (including its link) turns with the layout. */
function ColumnName({ header, upright, expanded }: { readonly header: MatrixHeader; readonly upright: boolean; readonly expanded: boolean }) {
  const name = upright ? <MiddleEllipsis {...dataAttributes(tip(header.label))}>{header.label}</MiddleEllipsis> : header.label;
  const text = (
    <span className={styles.headingText} data-ov-part="heading-text">
      {header.to === undefined ? name : <Link to={header.to}>{name}</Link>}
    </span>
  );
  return (
    <span {...dataAttributes(upright ? tip(header.label) : {})} className={styles.heading} data-ov-part="heading">
      {header.visual === undefined ? null : (
        <span className={styles.glyph} data-ov-part="glyph">
          <ResourceGlyph visual={header.visual.visual} type={header.visual.type} fallback={fallbackOf(header.visual)} size={16} />
        </span>
      )}
      {expanded ? <span className={styles.slope}>{text}</span> : text}
    </span>
  );
}

function MatrixView({ label, corner, rows, columns, layout, cell, ...rest }: MatrixProps): ReactElement | null {
  if (rows.length === 0 || columns.length === 0) {
    return null;
  }

  const expanded = layout === 'expanded';
  const upright = !expanded && columns.some((column) => Array.from(column.label.trim()).length > LEVEL_NAME_LENGTH);
  return (
    <div {...dataAttributes(rest)} className={styles.root} role="region" aria-label={label} tabIndex={0} data-ov-part="matrix" data-ov-layout={layout}>
      <table className={styles.table} aria-label={label} data-ov-vertical={upright ? 'true' : undefined}>
        <thead>
          <tr>
            <th className={styles.corner} scope="col" data-ov-part="corner">
              {corner}
            </th>
            {columns.map((column) => (
              <th key={column.id} className={styles.column} scope="col" data-ov-part="column">
                <ColumnName header={column} upright={upright} expanded={expanded} />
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

/**
 * A table of relations: each cell holds one or more named marks, or a dash for none. Row names stay in view in a keyboard-scrollable region. The default layout fits its
 * content; a column name longer than twelve characters turns the column names upright and cuts them in the middle at 96 px, with a tip for the full name. The expanded
 * layout fills the available width and angles the full column names. Headers may have links and glyphs. A row qualifier shows its first value and can reveal the rest.
 * It draws nothing without a row or a column. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export const Matrix: {
  (props: MatrixProps): ReactElement | null;
  /** The host renders row qualifiers. A consumer that relies on a qualifier for meaning must not drop it on an older host. */
  readonly supportsRowQualifiers: true;
} = Object.assign(MatrixView, { supportsRowQualifiers: true as const });
