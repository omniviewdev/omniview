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
import { MarkDetails } from './MarkDetails';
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
  /** A detail of this exact relation. Hover or focus previews its values; pressing the mark opens them for keyboard scrolling. */
  readonly details?: { readonly label: string; readonly values: readonly string[] } | undefined;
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
  /** Rows only: consecutive rows with this group id share a single row-group heading, in a separate column. */
  readonly group?: { readonly id: string; readonly label: string } | undefined;
};

export type MatrixProps = {
  /** What the matrix relates ("Sources used by each unit"): the name of the table and of its scrolling region. */
  readonly label: string;
  /** What the rows are ("Units"): printed in the corner. An empty string omits the visible heading; assistive technology still names the target column. */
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

function Mark({ mark }: { readonly mark: MatrixMark }) {
  const face = (
    <>
      {mark.icon === undefined ? null : <Icon name={mark.icon} />}
      {mark.text === undefined || mark.text === '' ? null : (
        <span className={styles.text} data-ov-part="mark-text">
          {mark.text}
        </span>
      )}
    </>
  );
  if (mark.details !== undefined && mark.details.values.length > 0) {
    return <MarkDetails mark={mark} details={mark.details}>{face}</MarkDetails>;
  }

  return (
    <span {...dataAttributes(tip(mark.label))} className={styles.mark} role="img" aria-label={mark.label} data-ov-part="mark" data-ov-tone={mark.tone}>
      {face}
    </span>
  );
}

type CellProps = { readonly row: MatrixHeader; readonly column: MatrixHeader; readonly value: MatrixMark | readonly MatrixMark[] | null };

/** What stands where a row and a column cross: a dash for no mark, the mark, or its group of marks with the count of the ones left out. */
function Relation({ row, column, value }: CellProps) {
  if (value !== null && 'label' in value) {
    return <Mark mark={value} />;
  }

  const first = value?.[0];
  if (value === null || first === undefined) {
    return <MissingValue name={`${row.label}, ${column.label}: none`} />;
  }

  if (value.length === 1) {
    return <Mark mark={first} />;
  }

  const shown: ReactElement[] = [];
  const omitted: string[] = [];
  for (const mark of value) {
    // Counting ordinary overflow is enough. A count must not make another mark's actionable details unreachable.
    if (shown.length < MOST_MARKS || (mark.details !== undefined && mark.details.values.length > 0)) {
      shown.push(<Mark key={shown.length} mark={mark} />);
    } else {
      omitted.push(mark.label);
    }
  }

  return (
    <div className={styles.marks} role="group" aria-label={`${row.label}, ${column.label}`} data-ov-part="marks">
      {shown}
      {omitted.length === 0 ? null : (
        <span {...dataAttributes(tip(omitted.join('\n')))} className={styles.more} role="img" aria-label={`${String(omitted.length)} more: ${omitted.join(', ')}`} data-ov-part="more">
          {`+${String(omitted.length)}`}
        </span>
      )}
    </div>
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

/** Native row groups keep a spanning heading associated with just its contiguous run, even if the same id recurs later. */
function MatrixRows({ rows, columns, cell, grouped }: Pick<MatrixProps, 'rows' | 'columns' | 'cell'> & { readonly grouped: boolean }) {
  const bodies: ReactElement[] = [];
  for (let start = 0; start < rows.length;) {
    const first = rows.at(start)!;
    const group = first.group;
    let end = grouped ? start + 1 : rows.length;
    while (end < rows.length && rows[end]?.group?.id === group?.id) {
      end++;
    }

    const lines: ReactElement[] = [];
    for (let i = start; i < end; i++) {
      const row = rows.at(i)!;
      lines.push(
        <tr key={row.id} className={styles.row} data-ov-part="row">
          {grouped && i === start ? (
            <th className={styles.groupHeader} scope="rowgroup" rowSpan={end - start} data-ov-part="group-header">
              {group === undefined ? <span className={styles.visuallyHidden}>Ungrouped</span> : <span className={styles.groupName} {...dataAttributes(tip(group.label))}><MiddleEllipsis>{group.label}</MiddleEllipsis></span>}
            </th>
          ) : null}
          <th className={styles.rowHeader} scope="row" data-ov-part="row-header"><RowName header={row} /></th>
          {columns.map((column) => (
            <td key={column.id} className={styles.cell} data-ov-part="cell">
              <Relation row={row} column={column} value={cell(row.id, column.id)} />
            </td>
          ))}
        </tr>,
      );
    }

    bodies.push(<tbody key={first.id} data-ov-group={group?.id}>{lines}</tbody>);
    start = end;
  }

  return bodies;
}

function MatrixView({ label, corner, rows, columns, layout, cell, ...rest }: MatrixProps): ReactElement | null {
  if (rows.length === 0 || columns.length === 0) {
    return null;
  }

  const expanded = layout === 'expanded';
  const grouped = rows.some((row) => row.group !== undefined);
  const upright = !expanded && columns.some((column) => Array.from(column.label.trim()).length > LEVEL_NAME_LENGTH);
  return (
    <div {...dataAttributes(rest)} className={styles.root} role="region" aria-label={label} tabIndex={0} data-ov-part="matrix" data-ov-layout={layout}>
      <table className={styles.table} aria-label={label} data-ov-vertical={upright ? 'true' : undefined}>
        <thead>
          <tr>
            {grouped ? <th className={styles.groupCorner} scope="col" data-ov-part="group-corner"><span className={styles.visuallyHidden}>Group</span></th> : null}
            <th className={styles.corner} scope="col" data-ov-part="corner">
              {corner === '' ? <span className={styles.visuallyHidden}>Target</span> : corner}
            </th>
            {columns.map((column) => (
              <th key={column.id} className={styles.column} scope="col" data-ov-part="column">
                <ColumnName header={column} upright={upright} expanded={expanded} />
              </th>
            ))}
          </tr>
        </thead>
        <MatrixRows rows={rows} columns={columns} cell={cell} grouped={grouped} />
      </table>
    </div>
  );
}

/**
 * A table of relations: each cell holds one or more named marks, or a dash for none. Row names stay in view in a keyboard-scrollable region. The default layout fits its
 * content; a column name longer than twelve characters turns the column names upright and cuts them in the middle at 96 px, with a tip for the full name. The expanded
 * layout fills the available width and angles the full column names. Headers may have links and glyphs. Rows may share a group; a mark may open a preview of its own values.
 * It draws nothing without a row or a column. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export const Matrix: {
  (props: MatrixProps): ReactElement | null;
  /** The host supports details on individual marks; a consumer relying on those details can detect an older host. */
  readonly supportsCellDetails: true;
} = Object.assign(MatrixView, { supportsCellDetails: true as const });
