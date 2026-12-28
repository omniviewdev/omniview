import {
  memo,
  useMemo,
  useRef,
  useState,
  type ReactElement,
  type ReactNode,
  type RefObject,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import bars from '../../shared/placeholder.module.css';
import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { useMeasure } from '../DataTable/useMeasure';
import { Icon, type IconName } from '../Icon';
import { Link, type LinkTarget } from '../Link';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { MissingValue } from '../MissingValue';
import { ResourceGlyph } from '../ResourceGlyph';
import { tip } from '../TooltipHost';
import { MarkDetails } from './MarkDetails';
import { MatrixWindow } from './MatrixWindow';
import { useMatrixKeys } from './useMatrixKeys';
import { planRows, runAt, type RowPlan } from './rowGroups';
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
  /** Hover or focus previews the values of this relation. */
  readonly details?: { readonly label: string; readonly values: readonly string[] } | undefined;
  /** Takes precedence over `details`. The renderer runs only while the detail panel is open. */
  readonly detailContent?:
    | { readonly label: string; readonly render: () => ReactNode; readonly width?: number }
    | undefined;
};

export type MatrixHeader = {
  /** Names the row or the column to `cell`, and keys it. Unique among the rows, or among the columns. */
  readonly id: string;
  /** The name. A row or an upright column cuts long text in the middle; an expanded column shows the full name horizontally. */
  readonly label: string;
  /** Where the name goes: it is a link to the destination, through the window's `LinkProvider`. Absent: text. */
  readonly to?: LinkTarget | undefined;
  /** The glyph of the thing the header stands for, as the window's visual store has it, drawn before the name. */
  readonly visual?: VisualRef | undefined;
  /** The data hue the thing is drawn in elsewhere on the page (a map, a chart, a key): a swatch before the name ties the two. The name still says it. */
  readonly hue?: DataColor | undefined;
  /** Consecutive rows with this group id share a single row-group heading, in a separate column. Consecutive columns share a heading above their own. */
  readonly group?: { readonly id: string; readonly label: string } | undefined;
  /** Columns only, in a windowed matrix. Reserve room for a representative series of mark faces without resolving any cells. These are sizing hints, never data, accessible content or action targets. */
  readonly markSample?:
    | ReadonlyArray<{ readonly icon?: boolean; readonly text?: string }>
    | undefined;
};

/** A virtualized, independently scrolling table with sticky column headings. `maxRows` hugs short data up to a cap;
 * `height: 'fill'` uses the full block size of its parent or grid track. Give that track a definite height and allow it to shrink.
 * Neither mode stretches the table rows themselves. */
export type MatrixViewport = (
  | { readonly maxRows: number; readonly height?: never }
  | { readonly height: 'fill'; readonly maxRows?: never }
) & {
  /** Identity of the accepted dataset (by `Object.is`). Change it to return to the top and rearm range/tail notifications without moving focus off the controls. Keep it stable when appending rows. */
  readonly resetKey?: unknown;
  /** Report mounted input indices including overscan after a range or disclosure change. The exclusive end of a collapsed group points just after its representative. */
  readonly onRangeChange?: ((startIndex: number, endExclusive: number) => void) | undefined;
  readonly endKey?: string | undefined;
  /** At the loaded tail, notify once per continuation (`endKey`) or new tail. */
  readonly onEndReached?: (() => void) | undefined;
};

export type MatrixProps = {
  /** What the matrix relates ("Sources used by each unit"): the name of the table and of its scrolling region. */
  readonly label: string;
  /** What the rows are ("Units"): printed in the corner. An empty string omits the visible heading; assistive technology still names the target column. */
  readonly corner: string;
  /** A control for this view, in the leading header. With a control the header remains available even when the current view has no rows or columns. */
  readonly cornerControl?: ReactNode;
  readonly rows: readonly MatrixHeader[];
  readonly columns: readonly MatrixHeader[];
  /** By default the matrix fits its content. `expanded` fills its container with horizontal column labels. Both layouts scroll when necessary. */
  readonly layout?: 'content' | 'expanded' | undefined;
  /** In an expanded layout, `stretch` (the default) gives spare width to the data columns. `content` fits each heading and its marks with a bounded minimum that grows with the pane; row and group names share the remaining width. */
  readonly columnSizing?: 'content' | 'stretch' | undefined;
  /** Where the names of the columns and the marks stand in their columns. With `start`, a text without a glyph keeps the place of one, so that the first glyphs of a column stand under each other, and the texts too. */
  readonly markAlign?: 'center' | 'start' | undefined;
  /** Turn named row groups into disclosures. The caller supplies a stable immutable set, replacing it when membership changes. A collapsed group needs only one representative row; no hidden relation is resolved. */
  readonly groupDisclosure?:
    | { readonly collapsed: ReadonlySet<string>; readonly onToggle: (groupId: string) => void }
    | undefined;
  /** Render a window of rows, with its own framed scroll region. Rows remain available even when the data axis is empty. */
  readonly viewport?: MatrixViewport | undefined;
  /** Show a static loading placeholder when there are no real rows. The caller can gate this with `usePendingVisible`; loaded rows are never replaced. */
  readonly pending?: boolean | undefined;
  /** A caller-delayed, non-interactive status at the top or bottom edge of an existing matrix. It neither replaces rows nor consumes space. */
  readonly activity?: { readonly label: string; readonly placement: 'header' | 'tail' } | undefined;
  /** A mark (or several) at a pair of ids, `null` for an unmarked pair (a dash), or `Matrix.notApplicable` when the relation is impossible (a shaded cell). Resolves mounted pairs; keep it cheap and without effects. */
  readonly cell: (
    row: string,
    column: string,
  ) => MatrixMark | readonly MatrixMark[] | 'not-applicable' | null;
} & DataAttributes;

/** How many marks a cell draws before it counts the rest. */
const MOST_MARKS = 3;

/** A column name of more than this many characters turns every column name upright. */
const LEVEL_NAME_LENGTH = 12;

function detailOf({ detailContent, details }: MatrixMark) {
  if (detailContent !== undefined) {
    return detailContent;
  }

  return details?.values.length ? details : undefined;
}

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
  const details = detailOf(mark);
  if (details) {
    return (
      <MarkDetails mark={mark} details={details}>
        {face}
      </MarkDetails>
    );
  }

  return (
    <span
      {...dataAttributes(tip(mark.label))}
      className={styles.mark}
      role="img"
      aria-label={mark.label}
      data-ov-part="mark"
      data-ov-tone={mark.tone}
    >
      {face}
    </span>
  );
}

type CellProps = {
  readonly row: MatrixHeader;
  readonly column: MatrixHeader;
  readonly value: MatrixMark | readonly MatrixMark[] | null;
};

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
    if (shown.length < MOST_MARKS || detailOf(mark)) {
      shown.push(<Mark key={shown.length} mark={mark} />);
    } else {
      omitted.push(mark.label);
    }
  }

  return (
    <div
      className={styles.marks}
      role="group"
      aria-label={`${row.label}, ${column.label}`}
      data-ov-part="marks"
    >
      {shown}
      {omitted.length === 0 ? null : (
        <span
          {...dataAttributes(tip(omitted.join('\n')))}
          className={styles.more}
          role="img"
          aria-label={`${String(omitted.length)} more: ${omitted.join(', ')}`}
          data-ov-part="more"
        >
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
      {header.hue === undefined ? null : (
        <span
          className={styles.swatch}
          aria-hidden="true"
          data-ov-part="swatch"
          data-ov-tone={header.hue}
        />
      )}
      {header.visual === undefined ? null : (
        <ResourceGlyph
          visual={header.visual.visual}
          type={header.visual.type}
          fallback={fallbackOf(header.visual)}
          marked={header.visual.marked}
          size={16}
        />
      )}
      {header.to === undefined ? name : <Link to={header.to}>{name}</Link>}
    </span>
  );
}

/** The glyph stays upright, even when the default layout turns a long name. */
function ColumnName({
  header,
  upright,
}: {
  readonly header: MatrixHeader;
  readonly upright: boolean;
}) {
  const name = upright ? (
    <MiddleEllipsis {...dataAttributes(tip(header.label))}>{header.label}</MiddleEllipsis>
  ) : (
    header.label
  );
  return (
    <span
      {...dataAttributes(upright ? tip(header.label) : {})}
      className={styles.heading}
      data-ov-part="heading"
    >
      {header.visual === undefined && header.hue === undefined ? null : (
        <span className={styles.glyph} data-ov-part="glyph">
          {header.hue === undefined ? null : (
            <span
              className={styles.swatch}
              aria-hidden="true"
              data-ov-part="swatch"
              data-ov-tone={header.hue}
            />
          )}
          {header.visual === undefined ? null : (
            <ResourceGlyph
              visual={header.visual.visual}
              type={header.visual.type}
              fallback={fallbackOf(header.visual)}
              marked={header.visual.marked}
              size={16}
            />
          )}
        </span>
      )}
      <span className={styles.headingText} data-ov-part="heading-text">
        {header.to === undefined ? name : <Link to={header.to}>{name}</Link>}
      </span>
    </span>
  );
}

function MarkSample({ sample }: { readonly sample: NonNullable<MatrixHeader['markSample']> }) {
  return (
    <span className={styles.sample} aria-hidden="true">
      {sample.map((face, i) => (
        <span key={i} className={styles.mark}>
          {face.icon ? <span className={styles.sampleIcon} /> : null}
          {face.text ? <span className={styles.text}>{face.text}</span> : null}
        </span>
      ))}
    </span>
  );
}

function ActivityCue({ status }: { readonly status: NonNullable<MatrixProps['activity']> }) {
  return (
    <div
      className={styles.activity}
      role="status"
      aria-label={status.label}
      data-ov-part="activity"
      data-ov-placement={status.placement}
    >
      <span className={styles.activityLine} aria-hidden="true" />
      <span className={styles.visuallyHidden}>{status.label}</span>
    </div>
  );
}

function GroupName({
  group,
  closed,
  onToggle,
}: {
  readonly group: MatrixHeader['group'];
  readonly closed: boolean;
  readonly onToggle: ((id: string) => void) | undefined;
}) {
  if (group === undefined) {
    return <span className={styles.visuallyHidden}>Ungrouped</span>;
  }

  const name = <MiddleEllipsis>{group.label}</MiddleEllipsis>;
  if (onToggle === undefined) {
    return (
      <span className={styles.groupName} {...dataAttributes(tip(group.label))}>
        {name}
      </span>
    );
  }

  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.groupName}
      data-ov-part="group-toggle"
      aria-expanded={!closed}
      aria-label={group.label}
      onClick={() => {
        onToggle(group.id);
      }}
    >
      <Icon name="chevron-right" />
      {name}
    </button>
  );
}

type ColumnRun = {
  readonly start: number;
  readonly span: number;
  readonly group: MatrixHeader['group'];
};

/** The runs of neighbouring columns with one group. None where no column has a group. */
function columnRuns(columns: readonly MatrixHeader[]): readonly ColumnRun[] {
  if (columns.every(({ group }) => group === undefined)) {
    return [];
  }

  const runs: Array<{ start: number; span: number; group: MatrixHeader['group'] }> = [];
  for (const [start, { group }] of columns.entries()) {
    const last = runs.at(-1);
    if (last !== undefined && last.group?.id === group?.id) {
      last.span++;
    } else {
      runs.push({ start, span: 1, group });
    }
  }

  return runs;
}

/** Whether a line stands before this column, because another group begins with it. */
const beginsGroup = (columns: readonly MatrixHeader[], index: number) =>
  index > 0 && columns.at(index)?.group?.id !== columns.at(index - 1)?.group?.id ? '' : undefined;

/** A windowed cell's content. Where it may not fit and holds nothing else to focus, it is a scroll box of its own that the keyboard can reach. */
function WindowFace({
  row,
  column,
  value,
}: CellProps & { readonly value: MatrixMark | readonly MatrixMark[] }) {
  const scrolls =
    column.markSample === undefined &&
    Boolean('label' in value ? value.text && !value.details : value.length > 1);
  return (
    <div
      className={styles.windowFace}
      data-ov-part="window-face"
      tabIndex={scrolls ? 0 : undefined}
      role={scrolls ? 'group' : undefined}
      aria-label={scrolls ? `${row.label}, ${column.label}` : undefined}
      data-ov-scroll-region={scrolls ? '' : undefined}
    >
      <Relation row={row} column={column} value={value} />
    </div>
  );
}

/** A window step changes the row span and positions, not the contents of retained rows. */
const MatrixRowCells = memo(function MatrixRowCells({
  row,
  columns,
  cell,
  windowed,
}: Pick<MatrixProps, 'columns' | 'cell'> & {
  readonly row: MatrixHeader;
  readonly windowed: boolean;
}) {
  return (
    <>
      <th className={styles.rowHeader} scope="row" data-ov-part="row-header">
        <RowName header={row} />
      </th>
      {columns.map((column, i) => {
        const value = cell(row.id, column.id);
        return value === Matrix.notApplicable ? (
          <td
            key={column.id}
            className={styles.cell}
            data-ov-part="cell"
            data-ov-group-start={beginsGroup(columns, i)}
            data-ov-state={value}
            aria-label={`${row.label}, ${column.label}: not applicable`}
            data-ov-tip="Not applicable"
          />
        ) : (
          <td
            key={column.id}
            className={styles.cell}
            data-ov-part="cell"
            data-ov-group-start={beginsGroup(columns, i)}
          >
            {windowed && value !== null ? (
              <WindowFace row={row} column={column} value={value} />
            ) : (
              <Relation row={row} column={column} value={value} />
            )}
          </td>
        );
      })}
    </>
  );
});

/** Render only the overlapping runs. A clipped row span keeps its own header as its group enters or leaves the window. */
function MatrixRows({
  rows,
  columns,
  cell,
  plan,
  start,
  end,
  headRows,
  onToggle,
  showRow,
  windowed,
}: Pick<MatrixProps, 'rows' | 'columns' | 'cell'> & {
  readonly plan: RowPlan;
  readonly start: number;
  readonly end: number;
  readonly headRows: number;
  readonly onToggle: ((id: string) => void) | undefined;
  readonly showRow?: ((index: number) => void) | undefined;
  readonly windowed: boolean;
}) {
  const bodies: ReactElement[] = [];
  for (let g = runAt(plan.runs, start); g < plan.runs.length; g++) {
    const run = plan.runs.at(g)!;
    if (run.start >= end) {
      break;
    }

    const first = rows.at(run.source)!;
    const from = Math.max(run.start, start);
    const until = Math.min(run.end, end);
    const lines: ReactElement[] = [];
    let leadingLine: ReactElement | null = null;
    for (let i = from; i < until; i++) {
      const row = rows.at(run.source + i - run.start)!;
      const leading = i === from && plan.grouped;
      const line = (
        <tr
          key={leading ? undefined : row.id}
          className={styles.row}
          aria-rowindex={windowed ? i + 1 + headRows : undefined}
          data-ov-part="row"
        >
          {leading ? (
            <th
              className={styles.groupHeader}
              scope="rowgroup"
              rowSpan={until - from}
              data-ov-part="group-header"
            >
              <GroupName
                group={first.group}
                closed={run.closed}
                onToggle={
                  onToggle === undefined || showRow === undefined
                    ? onToggle
                    : (id) => {
                        // Clicking the sticky name in the middle of a long group should leave its folded row, and the keyboard focus, in view.
                        showRow(run.start);
                        onToggle(id);
                      }
                }
              />
            </th>
          ) : null}
          {run.closed ? (
            <td colSpan={1 + columns.length} aria-hidden="true" />
          ) : (
            <MatrixRowCells
              key={row.id}
              row={row}
              columns={columns}
              cell={cell}
              windowed={windowed}
            />
          )}
        </tr>
      );
      if (leading) {
        leadingLine = line;
      } else {
        lines.push(line);
      }
    }

    bodies.push(
      <tbody
        key={run.key}
        data-ov-group={first.group?.id}
        data-ov-tail={windowed && until === plan.count ? '' : undefined}
      >
        {leadingLine}
        {lines}
      </tbody>,
    );
  }

  return bodies;
}

/** Static layout only: no interactive cells and no call to the consumer's relation resolver. */
function Skeleton({ span, identities }: { readonly span: number; readonly identities: number }) {
  return (
    <tbody aria-hidden="true" data-ov-part="skeleton">
      {Array.from({ length: 4 }, (_, row) => (
        <tr key={row} className={styles.row}>
          {Array.from({ length: identities + span }, (_, index) => (
            <td key={index} className={styles.skeletonCell}>
              <span className={bars.bar} />
            </td>
          ))}
        </tr>
      ))}
    </tbody>
  );
}

const outerWidth = (element: Element) => element.getBoundingClientRect().width;

/** The headings of the groups of columns. Each stops beside the pinned names, whose widest name, a control or the text size can change at any time; then the headings alone are drawn again. */
function ColumnGroupNames({
  corner,
  runs,
  columns,
}: {
  readonly corner: RefObject<HTMLElement | null>;
  readonly runs: readonly ColumnRun[];
  readonly columns: readonly MatrixHeader[];
}) {
  const pinned = useMeasure(corner, outerWidth, 0);
  return runs.map(({ start, span, group }) => (
    <th
      key={start}
      className={styles.columnGroup}
      scope="colgroup"
      colSpan={span}
      data-ov-part="column-group"
      data-ov-group-start={beginsGroup(columns, start)}
      style={{ '--_pinned': `${String(pinned)}px` }}
    >
      <GroupName group={group} closed={false} onToggle={undefined} />
    </th>
  ));
}

function MatrixView({
  label,
  corner,
  cornerControl,
  rows,
  columns,
  layout,
  columnSizing,
  markAlign,
  cell,
  groupDisclosure,
  viewport,
  pending,
  activity,
  ...rest
}: MatrixProps): ReactElement | null {
  const plan = useMemo(
    () => planRows(rows, groupDisclosure?.collapsed),
    [rows, groupDisclosure?.collapsed],
  );
  // The window subscribes in a child layout effect, before a parent's DOM ref would be attached on the first commit.
  const [region, setRegion] = useState<HTMLDivElement | null>(null);
  const probe = useRef<HTMLSpanElement>(null);
  const pinned = useRef<HTMLTableCellElement>(null);
  const table = useRef<HTMLTableElement>(null);
  const skeleton = pending === true && rows.length === 0;
  const showRows = rows.length > 0 && (viewport !== undefined || columns.length > 0);
  const hasControl = Boolean(cornerControl);
  useMatrixKeys(table, showRows);
  if (!showRows && !hasControl && !skeleton && viewport?.height !== 'fill') {
    return null;
  }

  const grouped = (showRows && plan.grouped) || (skeleton && groupDisclosure !== undefined);
  const runs = columnRuns(columns);
  const headRows = runs.length > 0 ? 2 : 1;
  const upright =
    layout !== 'expanded' &&
    columns.some((column) => Array.from(column.label.trim()).length > LEVEL_NAME_LENGTH);
  const cornerName = corner === '' ? <span className={styles.visuallyHidden}>Target</span> : corner;
  const groupName = <span className={styles.visuallyHidden}>Group</span>;
  const controlInGroup = grouped && hasControl;
  const body = (start: number, end: number, showRow?: (index: number) => void) => (
    <MatrixRows
      rows={rows}
      columns={columns}
      cell={cell}
      plan={plan}
      start={start}
      end={end}
      headRows={headRows}
      onToggle={groupDisclosure?.onToggle}
      windowed={viewport !== undefined}
      showRow={showRow}
    />
  );
  const span = columns.length || (skeleton ? 4 : 0);
  const names = columns.map((column, i) => (
    <th
      key={column.id}
      className={styles.column}
      scope="col"
      data-ov-part="column"
      data-ov-group-start={beginsGroup(columns, i)}
    >
      <ColumnName header={column} upright={upright} />
      {viewport !== undefined && column.markSample?.length ? (
        <MarkSample sample={column.markSample} />
      ) : null}
    </th>
  ));
  return (
    <div
      {...dataAttributes(rest)}
      ref={viewport === undefined ? undefined : setRegion}
      className={styles.root}
      role="region"
      aria-label={label}
      tabIndex={0}
      data-ov-scroll-region=""
      data-ov-part="matrix"
      data-ov-layout={layout}
      data-ov-column-sizing={layout === 'expanded' ? (columnSizing ?? 'stretch') : undefined}
      data-ov-controls={hasControl ? '' : undefined}
      data-ov-column-groups={runs.length > 0 ? '' : undefined}
      data-ov-mark-align={markAlign === 'start' ? markAlign : undefined}
      data-ov-windowed={viewport === undefined ? undefined : ''}
      data-ov-height={viewport?.height}
      style={{ '--_max-rows': viewport?.maxRows }}
    >
      {viewport === undefined ? null : (
        <span ref={probe} className={styles.probe} aria-hidden="true" />
      )}
      {skeleton ? (
        <span role="status" className={styles.visuallyHidden} aria-label={`Loading ${label}`}>
          Loading {label}
        </span>
      ) : null}
      {!skeleton && activity?.placement === 'header' ? <ActivityCue status={activity} /> : null}
      <table
        ref={table}
        className={styles.table}
        aria-label={label}
        aria-busy={skeleton || undefined}
        aria-rowcount={viewport === undefined || skeleton ? undefined : plan.count + headRows}
        data-ov-vertical={upright ? 'true' : undefined}
      >
        {runs.length > 0 ? (
          <>
            <colgroup span={grouped ? 2 : 1} />
            {runs.map(({ start, span }) => (
              <colgroup key={start} span={span} />
            ))}
          </>
        ) : null}
        <thead>
          <tr>
            {grouped && !hasControl ? (
              <th
                className={styles.groupCorner}
                scope="col"
                rowSpan={headRows}
                data-ov-part="group-corner"
              >
                {groupName}
              </th>
            ) : null}
            <th
              ref={controlInGroup ? undefined : pinned}
              className={controlInGroup ? styles.groupCorner : styles.corner}
              scope="col"
              rowSpan={headRows}
              data-ov-part={controlInGroup ? 'group-corner' : 'corner'}
              aria-label={hasControl ? (controlInGroup ? 'Group' : corner || 'Target') : undefined}
            >
              {hasControl ? (
                <div className={styles.cornerControl} data-ov-part="corner-control">
                  {controlInGroup ? groupName : cornerName}
                  {cornerControl}
                </div>
              ) : (
                cornerName
              )}
            </th>
            {controlInGroup ? (
              <th
                ref={pinned}
                className={styles.corner}
                scope="col"
                rowSpan={headRows}
                data-ov-part="corner"
              >
                {cornerName}
              </th>
            ) : null}
            {skeleton && !columns.length
              ? Array.from({ length: span }, (_, i) => (
                  <th key={i} className={styles.column} aria-hidden="true">
                    <span className={bars.bar} />
                  </th>
                ))
              : null}
            {runs.length > 0 ? (
              <ColumnGroupNames
                key={String(controlInGroup)}
                corner={pinned}
                runs={runs}
                columns={columns}
              />
            ) : (
              names
            )}
          </tr>
          {runs.length > 0 ? <tr>{names}</tr> : null}
        </thead>
        {skeleton ? (
          <Skeleton span={span} identities={grouped ? 2 : 1} />
        ) : viewport !== undefined ? (
          <MatrixWindow
            region={region}
            probe={probe}
            viewport={viewport}
            plan={plan}
            span={span + (grouped ? 2 : 1)}
            loaded={rows.length}
            tail={rows.at(-1)?.id}
          >
            {body}
          </MatrixWindow>
        ) : showRows ? (
          body(0, plan.count)
        ) : null}
      </table>
      {!skeleton && activity?.placement === 'tail' ? <ActivityCue status={activity} /> : null}
    </div>
  );
}

/**
 * A table of relations: each cell holds one or more named marks, or a dash for none. Row names stay in view in a keyboard-scrollable region. The default layout fits its
 * content; a column name longer than twelve characters turns the column names upright and cuts them in the middle at 160 px, with a tip for the full name. The expanded
 * layout fills the available width and keeps the full column names horizontal, with stretched or content-sized columns. Headers may have links and glyphs. Rows may share a group, and so may columns; a mark may open a preview of its own values.
 * What the rows hold to focus is one Tab stop: the arrows move between the marks, Home and End go to the ends of a row.
 * `viewport` bounds the mounted rows and `groupDisclosure` folds named groups by id. `pending` can show a quiet placeholder under the real controls. An empty view otherwise keeps only its scope control, if any. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Tables & lists
 * @icon grid-2x2
 */
export const Matrix: {
  (props: MatrixProps): ReactElement | null;
  /** The host supports details on individual marks; a consumer relying on those details can detect an older host. */
  readonly supportsCellDetails: true;
  readonly supportsStructuredCellDetails: true;
  /** The host supports windowed rows, group disclosures, and the loading placeholder. */
  readonly supportsViewport: true;
  /** The host supports edge activity indicators and subscribable sources for `usePendingVisible`. */
  readonly supportsActivity: true;
  /** The host can size a virtualized viewport to its parent instead of a row-count ceiling. */
  readonly supportsFillViewport: true;
  /** The host draws a heading above columns that share a group, and can start the marks at one line. */
  readonly supportsColumnGroups: true;
  /** A known-impossible relation, distinct from an absent mark. Returning it does not allocate a mark, a component or a focus target. */
  readonly notApplicable: 'not-applicable';
} = Object.assign(MatrixView, {
  supportsCellDetails: true as const,
  supportsStructuredCellDetails: true as const,
  supportsViewport: true as const,
  supportsActivity: true as const,
  supportsFillViewport: true as const,
  supportsColumnGroups: true as const,
  notApplicable: 'not-applicable' as const,
});
