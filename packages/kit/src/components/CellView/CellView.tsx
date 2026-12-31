import { useContext, useState, type ReactElement, type ReactNode } from 'react';
import type { TimeStyle } from '../../signals/formatTime';
import { timeText } from '../../signals/timeText';
import { formatUnit } from '../../signals/formatUnit';
import { SEVERITY_PRESENTATION } from '../../signals/severity';
import { ageTip, compactAge, elapsedSince, formatElapsed, useAge } from '../../table/age';
import { DATA_COLORS } from '../../theme/dataColor';
import { Chip } from '../Chip';
import { ChipRow, type ChipRowItem } from '../ChipRow';
import { Count } from '../Count';
import { Icon } from '../Icon';
import { InTable } from '../DataTable/columnWidth';
import { Link } from '../Link';
import { Meter } from '../Meter';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { MissingValue } from '../MissingValue';
import { NAMES } from '../MissingValue/MissingValue';
import { Sparkline } from '../Sparkline';
import { StackBar } from '../StackBar';
import { segmentsOf } from '../StackBar/StackBar';
import { Status } from '../Status';
import type {
  Cell,
  CellTag,
  FindingCell,
  MarkCell,
  NoneCell,
  RatioCell,
  RatioThreshold,
  RefCell,
  SparklineCell,
  StackBarCell,
  StatusCell,
  TagsCell,
} from './cell';
import styles from './CellView.module.css';

export type CellViewProps = {
  /** The value to draw. A kind this part does not know draws nothing: telling a plugin's data from the vocabulary is the runtime's `admitCell`, at the boundary. */
  readonly cell: Cell;
};

/** A text longer than this many UTF-16 units is cut in the middle, so that its end stays whole; a shorter one is cut at its end, if at all. */
const LONG_TEXT = 64;
/** The tags a cell draws. The row measures each of them before it paints, so the cost of a column is bounded here, not by what a plugin sends. */
const SHOWN_TAGS = 8;
const MARKS = {
  all: { icon: 'check', word: 'All' },
  some: { icon: 'circle-dashed-check', word: 'Some' },
} as const;

// The kinds that need no hook are plain functions that return their part, not components: a cell is one fiber of `CellView` and its part, and a list of 50,000 of them does not hold a fiber for each step in between.

/** The words of a text or a reference. A long one keeps its end; the others are one line cut at its end, whole in the tip. `clip` is what makes a link shrink to its text and stop at the cell's edge. */
function words(
  text: string,
  face: 'text' | 'code' | 'figure',
  tip: string | undefined,
  clip: boolean,
): ReactElement {
  if (face !== 'code' && text.length > LONG_TEXT) {
    return <MiddleEllipsis data-ov-tip={tip}>{text}</MiddleEllipsis>;
  }

  return (
    <span className={styles[face]} data-ov-clip={clip ? '' : undefined} data-ov-tip={tip ?? text}>
      {text}
    </span>
  );
}

/** A figure or an amount: its text, or the dash when the formatter has none. */
const figure = (shown: string): ReactElement =>
  shown === '' ? <MissingValue /> : words(shown, 'figure', undefined, false);

function statusOf(cell: StatusCell): ReactElement {
  // Work that waits to start is drawn with the clock, work under way with the loader (the status part's own rule).
  return cell.role === 'progress' ? (
    <Status role="progress" queued={cell.queued} data-ov-tip={cell.tip}>
      {cell.label}
    </Status>
  ) : (
    <Status role={cell.role} data-ov-tip={cell.tip}>
      {cell.label}
    </Status>
  );
}

/** The one unit of an instant, kept current by the page's one age clock: a cell wakes only when its own label changes. The tip is read when the cell mounts, as a reading aid; the label beside it is the live one. */
function AgeView({ at }: { readonly at: number }): ReactElement {
  const label = useAge(at, compactAge);
  const [mounted] = useState(() => Date.now());
  return label === '' ? (
    <MissingValue />
  ) : (
    <span data-ov-tip={ageTip(new Date(at), mounted)}>{label}</span>
  );
}

/** A span that has not ended is kept current by the same clock; a finished one needs none and subscribes to nothing. */
function ElapsedView({
  since,
  until,
}: {
  readonly since: number;
  readonly until: number | undefined;
}): ReactNode {
  const running = useAge(until === undefined ? since : undefined, elapsedSince);
  const shown = until === undefined ? running : formatElapsed((until - since) / 1000);
  return shown === '' ? <MissingValue /> : shown;
}

/** A wall clock. A day with its clock is said in numbers in a table, where the words would reach over the next column, and the tip says them. */
function TimeView({ at, show }: { readonly at: number; readonly show: TimeStyle }): ReactNode {
  const shown = timeText(at, show);
  const inTable = useContext(InTable);
  if (shown === '') {
    return <MissingValue />;
  }

  return inTable && show === 'datetime' ? (
    <span data-ov-tip={shown}>{timeText(at, 'listed')}</span>
  ) : (
    shown
  );
}

function refOf({ text, to, tip }: RefCell): ReactElement {
  const name = words(text, 'text', tip, true);
  return to === undefined ? name : <Link to={to}>{name}</Link>;
}

/** The tone of the highest threshold at or below the value; none below the first. */
function toneOf(
  value: number,
  thresholds: readonly RatioThreshold[] | undefined,
): RatioThreshold['tone'] | undefined {
  let reached: RatioThreshold | undefined;
  if (thresholds !== undefined) {
    for (const threshold of thresholds) {
      if (threshold.at <= value && (reached === undefined || threshold.at > reached.at)) {
        reached = threshold;
      }
    }
  }

  return reached?.tone;
}

function ratioOf(cell: RatioCell): ReactElement {
  const share = formatUnit(cell.value, 'ratio');
  if (share === '') {
    return <MissingValue />;
  }

  const shown = cell.text ?? share;
  const tone = toneOf(cell.value, cell.thresholds);
  return (
    <Meter
      label={cell.label}
      max={1}
      parts={[
        {
          value: cell.value,
          label: `${cell.label} ${shown}`,
          ...(tone === undefined ? {} : { tone }),
        },
      ]}
      valueText={shown}
      valueWidth={cell.text === undefined ? 4 : 18}
    />
  );
}

/** What a tag says: its words, and its value after them. The chip, its item's label and the names behind the `+N` say it alike. */
const tagLabel = (tag: CellTag): string =>
  tag.value === undefined ? tag.text : `${tag.text}: ${tag.value}`;

function tagItem(tag: CellTag, index: number): ChipRowItem {
  const label = tagLabel(tag);
  const chip = (
    <Chip size="small" tone={tag.tone} icon={tag.icon}>
      {label}
    </Chip>
  );
  return {
    key: String(index),
    label,
    node: tag.to === undefined ? chip : <Link to={tag.to}>{chip}</Link>,
  };
}

function tagsOf({ items }: TagsCell): ReactElement {
  if (items.length === 0) {
    return <MissingValue />;
  }

  const drawn = items.slice(0, SHOWN_TAGS).map(tagItem);
  if (items.length > SHOWN_TAGS) {
    // Every tag after the eighth is one chip that names them, so the row measures at most nine.
    const rest = items.slice(SHOWN_TAGS).map(tagLabel);
    drawn.push({
      key: 'rest',
      label: rest.join(', '),
      node: (
        <Chip size="small" tone="neutral" tip={rest.join(', ')}>
          {`+${rest.length}`}
        </Chip>
      ),
    });
  }

  return <ChipRow items={drawn} />;
}

function findingOf(cell: FindingCell): ReactElement {
  // What a finding says of its worst severity: the role of the state it reports and the word that names it, as the severity scale gives them.
  const { role, word } = SEVERITY_PRESENTATION[cell.worst];
  return (
    <span className={styles.finding}>
      <Status role={role}>{word}</Status>
      <Count value={cell.count} />
    </span>
  );
}

// The glyph has no word beside it: its tip says it. The dash has none.
const noneOf = (cell: NoneCell): ReactElement => (
  <MissingValue state={cell.state} reason={cell.reason} data-ov-tip={cellTip(cell)} />
);

/** A mark is an image named by its tip, or by its word. `none` is a column the row does not have: blank. */
function markOf(cell: MarkCell): ReactElement | null {
  if (cell.state === 'none') {
    return null;
  }

  const name = cellTip(cell);
  return (
    <span role="img" aria-label={name} data-ov-tip={name}>
      <Icon name={MARKS[cell.state].icon} size={16} />
    </span>
  );
}

function sparklineOf(cell: SparklineCell): ReactElement {
  const newest = cell.values.findLast((value) => value !== null);
  if (newest === undefined) {
    return <MissingValue />;
  }

  // A gap is a value that is not a number, as the sparkline part reads it.
  return (
    <Sparkline
      label={`${cell.label} ${formatUnit(newest, cell.unit ?? 'none')}`}
      values={cell.values.map((value) => value ?? Number.NaN)}
    />
  );
}

/** A part with no tone of its own takes the next hue of the data palette, so the parts of a bar are told apart. */
const barParts = ({ parts }: StackBarCell) =>
  parts.map((part, index) => ({
    label: part.label,
    value: part.value,
    tone: part.tone ?? DATA_COLORS[index % DATA_COLORS.length] ?? 'gray',
  }));

function stackBarOf(cell: StackBarCell): ReactElement {
  if (cell.parts.length === 0) {
    return <MissingValue />;
  }

  return <StackBar label={cell.label} parts={barParts(cell)} size="micro" />;
}

/** A text of more than this may be cut at the end of a row. */
const CUT_FROM = 20;
const ownOrLong = (text: string, tip: string | undefined): string | undefined =>
  tip ?? (text.length > CUT_FROM ? text : undefined);

/**
 * All that a cell says in a tip and does not draw, as plain text: for a part that lies over the cell, so that the pointer never reaches it (the link of a row), and says it in a tip of its own. Nothing where the cell draws all it says.
 */
export function cellTip(cell: Cell, now: number = Date.now()): string | undefined {
  switch (cell.kind) {
    case 'text':
    case 'ref':
      return ownOrLong(cell.text, cell.tip);
    case 'status':
      return cell.tip;
    case 'age':
      return ageTip(new Date(cell.at), now);
    case 'none': {
      const why = cell.reason?.trim();
      return cell.state === undefined
        ? undefined
        : why === undefined || why === ''
          ? NAMES[cell.state]
          : `${NAMES[cell.state]}: ${why}`;
    }

    case 'mark':
      return cell.state === 'none' ? undefined : (cell.tip ?? MARKS[cell.state].word);
    case 'ratio': {
      const share = formatUnit(cell.value, 'ratio');
      return share === '' ? undefined : `${cell.label} ${cell.text ?? share}`;
    }

    case 'tags':
      return cell.items.length > 1
        ? cell.items.map(tagLabel).join(', ')
        : cell.items[0] === undefined
          ? undefined
          : ownOrLong(tagLabel(cell.items[0]), undefined);
    case 'stackbar':
      return (
        segmentsOf(barParts(cell))
          .segments.map(({ label }) => label)
          .join('\n') || undefined
      );
    case 'elapsed':
    case 'time':
    case 'number':
    case 'quantity':
    case 'bool':
    case 'finding':
    case 'sparkline':
      return undefined;
  }
}

/**
 * One cell of the closed vocabulary `omniview.cell/v1`, drawn with the kit's own parts: the same cell is the same pixels in a list, a section and a document. One case for each kind, and each case is one part: the
 * component adds no element of its own, so a row of cells costs the elements of its parts and no more (a text is one span, a status is the status part, an elapsed span is a text node). A value that is missing, or that a
 * formatter cannot read, is the dash. A cell that keeps time (an age, a span that is still running) subscribes to the page's one age clock; the others subscribe to nothing. A link needs the `LinkProvider` of the page. Props are
 * closed: the cell, and nothing that styles it.
 * @category Tables & lists
 * @icon table
 */
export function CellView({ cell }: CellViewProps): ReactNode {
  switch (cell.kind) {
    case 'text':
      return words(cell.text, cell.code === true ? 'code' : 'text', cell.tip, false);
    case 'status':
      return statusOf(cell);
    case 'age':
      return <AgeView at={cell.at} />;
    case 'elapsed':
      return <ElapsedView since={cell.since} until={cell.until} />;
    case 'time':
      return <TimeView at={cell.at} show={cell.show ?? 'datetime'} />;

    case 'ref':
      return refOf(cell);
    case 'none':
      return noneOf(cell);
    case 'number':
      return figure(
        formatUnit(
          cell.value,
          cell.unit ?? 'none',
          cell.precision === undefined ? undefined : { precision: cell.precision },
        ),
      );
    case 'quantity':
      return figure(formatUnit(cell.value, cell.unit));
    case 'ratio':
      return ratioOf(cell);
    case 'tags':
      return tagsOf(cell);
    case 'bool':
      return cell.value ? (
        <Status role="healthy">{cell.trueLabel ?? 'Yes'}</Status>
      ) : (
        <Status role="stopped">{cell.falseLabel ?? 'No'}</Status>
      );
    case 'finding':
      return findingOf(cell);
    case 'mark':
      return markOf(cell);
    case 'sparkline':
      return sparklineOf(cell);
    case 'stackbar':
      return stackBarOf(cell);
  }
}
