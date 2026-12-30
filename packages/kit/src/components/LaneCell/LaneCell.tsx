import { Fragment, useContext, type MouseEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { countsByState, rankOf, worstLast } from '../../shared/severity';
import { clearSlot, refreshSlot, showSlot, slotAt } from '../../shared/slotTip';
import slotStyles from '../../shared/slotTip.module.css';
import { lanes, type LaneReader } from '../AxisHead/lanes';
import { CellColumn, ColumnWidths } from '../DataTable/columnWidth';
import type { TimelineMark, TimelineSpan } from '../Timeline';
import { Icon } from '../Icon';
import { endsOf } from '../Timeline/Timeline';
// A `Timeline`'s own rules: a span, a wait, a window and a mark look the same in a cell as in a timeline row.
import lane from '../Timeline/Timeline.module.css';
import { tip } from '../TooltipHost';
import { laneRuns } from './aggregate';
import styles from './LaneCell.module.css';

export type LaneSpan = TimelineSpan & {
  /**
   * Words inside the span, in the longest stretch of it that has no mark; left out when they do not fit there whole. A lane with words has all
   * its bars as high as a line. `label` is still the span's name and tip.
   */
  readonly text?: string | undefined;
};

export type LaneCellProps = {
  /** What the lane is of ("parse"): the start of its accessible name. */
  readonly label: string;
  /** The start and the end of the lane, in the unit of the spans and marks: the axis of the column (`useAxisCursor`). */
  readonly domain: readonly [number, number];
  /** Work and waits (`shape: 'hatch'`), as a `Timeline` draws them. With more of them than `width` has pixels, they are drawn by pixel. */
  readonly spans?: readonly LaneSpan[] | undefined;
  readonly marks?: readonly TimelineMark[] | undefined;
  /**
   * The width of the lane in px. In a column with a `head` the column's drawn width is the one width, and this is not read. Elsewhere, without it,
   * the lane fills its place.
   */
  readonly width?: number | undefined;
  /** Takes a span, by a click or by Enter on the column's axis at its time. */
  readonly onSelect?: ((span: LaneSpan) => void) | undefined;
  /**
   * Takes a mark that has an `id`, by a click or by Enter on the axis, over the span under it. Only a drawn mark is taken: of several the
   * nearest is meant, then the worst, and where that one has no `id`, the span. A span narrower than a mark is taken where the click is nearer
   * its middle than the mark's. Without this a press on a mark is a press on what is under it.
   */
  readonly onSelectMark?: ((mark: TimelineMark) => void) | undefined;
} & DataAttributes;

/** A lane with this many spans or marks, or fewer, names each; with more it says how many. */
const NAMED = 6;
/** Half a mark, in px: a click or the axis this near it is on it. */
const MARK_REACH = 6;
/** A span narrower than this, a mark's width, is aimed at by its middle, as a mark is. */
const NARROW = 12;
/** Marks nearer than this are drawn as one. */
const MARK_ROOM = 8;
/** What a cell's padding takes of its column, in px. */
const CELL_INSETS = 20;
/** The pixels a lane is drawn by when nothing says how wide it is. */
const UNMEASURED = 200;

/** A wait is under all work; a mark without a tone is a plain one. */
const spanRank = (span: LaneSpan) =>
  span.shape === 'hatch' ? rankOf('neutral') + 1 : rankOf(span.tone);
const markRank = (mark: TimelineMark) => rankOf(mark.tone ?? 'neutral');

const plural = (count: number, word: string) => `${String(count)} ${word}${count === 1 ? '' : 's'}`;

function words(spans: readonly LaneSpan[], marks: readonly TimelineMark[]): string {
  const named = spans.length + marks.length;
  if (named === 0) {
    return 'nothing';
  }

  if (named <= NAMED) {
    return [...spans, ...marks].map((item) => item.label).join('; ');
  }

  const states = countsByState([
    ...spans.map((span) => (span.shape === 'hatch' ? undefined : span.tone)),
    ...marks.map((mark) => mark.tone),
  ]);
  return `${plural(spans.length, 'span')}, ${plural(marks.length, 'mark')}${states === '' ? '' : `: ${states}`}`;
}

/** A mark as a lane draws it: `of` is the caller's, which the label of a drawn one may say more than. */
type DrawnMark = TimelineMark & { readonly of: TimelineMark };

/** One mark for each room of `MARK_ROOM` px, the worst of those in it, so that a lane holds no more marks than it has room for. */
function thinned(
  marks: readonly TimelineMark[],
  [start, end]: readonly [number, number],
  width: number,
): readonly DrawnMark[] {
  if (marks.length <= width / MARK_ROOM) {
    return marks.map((mark) => ({ ...mark, of: mark }));
  }

  const rooms = new Map<number, { mark: TimelineMark; more: number }>();
  for (const mark of marks) {
    const room = Math.floor((((mark.at - start) / (end - start)) * width) / MARK_ROOM);
    const held = rooms.get(room);
    if (held === undefined) {
      rooms.set(room, { mark, more: 0 });
    } else {
      held.more += 1;
      if (markRank(mark) < markRank(held.mark)) {
        held.mark = mark;
      }
    }
  }

  return Array.from(rooms.values(), ({ mark, more }) => ({
    ...mark,
    of: mark,
    label: more === 0 ? mark.label : `${mark.label} and ${String(more)} more`,
  }));
}

const scaleOf = ([start, end]: readonly [number, number]) =>
  end > start
    ? (value: number) =>
        Number.isNaN(value)
          ? 0
          : Math.min(100, Math.max(0, ((value - start) / (end - start)) * 100))
    : () => 0;

/** How far from a time a span, a mark and a narrow span's middle are still meant, in the unit of the domain. */
type Reach = { readonly near: number; readonly mark: number; readonly narrow: number };

const widthOf = (span: LaneSpan) => (span.open === true ? Infinity : Math.abs(span.to - span.from));
/** How far a time is outside a span: 0 on it. */
const outside = (span: LaneSpan, time: number) =>
  Math.max(
    0,
    Math.min(span.from, span.to) - time,
    span.open === true ? 0 : time - Math.max(span.from, span.to),
  );

type Takers = Pick<LaneCellProps, 'onSelect' | 'onSelectMark'>;

/**
 * What is meant at a time of a lane, of what is drawn: the mark or the span a click or Enter takes, and the words of all that stands there with
 * it first. The click and the keys ask this one function, so that what is said is what is taken. A mark is meant only where `marksTaken`; then
 * it is over the span under it: of several marks the nearest, then the worst, and where that one has no `id` the span is meant.
 */
function aim(
  spans: readonly LaneSpan[],
  marks: readonly DrawnMark[],
  time: number,
  reach: Reach,
  marksTaken: boolean,
): {
  readonly mark?: TimelineMark | undefined;
  readonly span?: LaneSpan | undefined;
  readonly said: readonly string[];
} {
  const here = spans
    .filter((span) => outside(span, time) <= reach.near)
    .sort(
      (a, b) =>
        outside(a, time) - outside(b, time) || spanRank(a) - spanRank(b) || widthOf(a) - widthOf(b),
    );
  const pins = marks
    .filter((mark) => Math.abs(mark.at - time) <= reach.mark)
    .sort((a, b) => Math.abs(a.at - time) - Math.abs(b.at - time) || markRank(a) - markRank(b));
  const [span] = here;
  const [pin] = pins;
  const thin =
    span !== undefined &&
    widthOf(span) < reach.narrow &&
    (pin === undefined || Math.abs((span.from + span.to) / 2 - time) < Math.abs(pin.at - time));
  if (marksTaken && pin?.of.id !== undefined && !thin) {
    return { mark: pin.of, said: [pin, ...here, ...pins.slice(1)].map((item) => item.label) };
  }

  return { span, said: [...here, ...pins].map((item) => item.label) };
}

/** What a click reaches at `px` of the domain to the pixel: 2 px of a span's edge, half a mark, and a narrow span by its middle. */
const reachOf = (px: number): Reach => ({
  near: 2 * px,
  mark: MARK_REACH * px,
  narrow: NARROW * px,
});

/** Takes what is meant, where there is a taker for it. Says whether one took it. */
function take({ mark, span }: ReturnType<typeof aim>, { onSelect, onSelectMark }: Takers): boolean {
  if (mark !== undefined) {
    onSelectMark?.(mark);
    return true;
  }

  if (span !== undefined && onSelect !== undefined) {
    onSelect(span);
    return true;
  }

  return false;
}

/** What the axis of a column asks of the lanes under it: what a click reaches, and where that finds nothing, half a step of its keys. */
function readerOf(
  label: string,
  row: string | undefined,
  element: Element,
  spans: readonly LaneSpan[],
  marks: readonly DrawnMark[],
  [start, end]: readonly [number, number],
  takers: Takers,
): LaneReader {
  const meant = (time: number) => {
    const px = (end - start) / (element.getBoundingClientRect().width || UNMEASURED);
    const click = reachOf(px);
    const at = aim(spans, marks, time, click, takers.onSelectMark !== undefined);
    if (at.said.length > 0) {
      return at;
    }

    const step = 0.005 * (end - start);
    return aim(
      spans,
      marks,
      time,
      { near: Math.max(step, click.near), mark: Math.max(step, click.mark), narrow: click.narrow },
      takers.onSelectMark !== undefined,
    );
  };

  return {
    label,
    row,
    at(time) {
      const { said } = meant(time);
      return said.length === 0
        ? 'nothing here'
        : said.length > 3
          ? `${said.slice(0, 3).join('; ')} and ${String(said.length - 3)} more`
          : said.join('; ');
    },
    select(time) {
      take(meant(time), takers);
    },
  };
}

/** Words only in a span that no other span crosses: two spans over one another would print their words over one another. */
function readable(spans: readonly LaneSpan[]): readonly LaneSpan[] {
  const sorted = spans
    .map((span) => ({
      span,
      from: Math.min(span.from, span.to),
      to: span.open ? Infinity : Math.max(span.from, span.to),
    }))
    .sort((a, b) => a.from - b.from);
  const crossed = new Set<LaneSpan>();
  let reach = -Infinity;
  let furthest: LaneSpan | undefined;
  for (const { span, from, to } of sorted) {
    if (from < reach) {
      crossed.add(span).add(furthest!);
    }

    if (to > reach) {
      reach = to;
      furthest = span;
    }
  }

  return crossed.size === 0
    ? spans
    : spans.map((span) => (crossed.has(span) ? { ...span, text: undefined } : span));
}

/** A span or a mark that the domain does not reach is not drawn: a cell has no tick that would say where it is. */
const inside = (domain: readonly [number, number], from: number, to: number, open?: boolean) =>
  from <= domain[1] && (open === true || to >= domain[0]);

const round = (value: number) => Math.round(value * 1000) / 1000;

/** The longest stretch of a span that has no mark: how far into the span it starts and how long it is, in percent of the span. Nothing for a span without a mark. */
function freeStretch(
  start: number,
  end: number,
  marksAt: readonly number[],
): { readonly skip: number; readonly room: number } | undefined {
  const inSpan = marksAt.filter((at) => at >= start && at <= end).sort((a, b) => a - b);
  if (inSpan.length === 0 || !(end > start)) {
    return undefined;
  }

  const edges = [start, ...inSpan, end];
  let skip = 0;
  let room = 0;
  edges.slice(1).forEach((edge, index) => {
    if (edge - edges[index]! > room) {
      skip = edges[index]! - start;
      room = edge - edges[index]!;
    }
  });
  return { skip: round((skip / (end - start)) * 100), room: round((room / (end - start)) * 100) };
}

/** The spans, their tails and the marks of one lane, placed by their share of it: what a `Timeline` row draws, less what only a timeline has. */
function Drawing({
  spans,
  marks,
  scale,
  high,
}: {
  readonly spans: readonly LaneSpan[];
  readonly marks: readonly TimelineMark[];
  readonly scale: (value: number) => number;
  readonly high: boolean;
}) {
  const ends = endsOf({ spans, marks }, scale);
  const marksAt = marks.map((mark) => scale(mark.at));
  return (
    <>
      {spans.map((span, index) => {
        const start = scale(Math.min(span.from, span.to));
        const end = scale(Math.max(span.from, span.to));
        const bar = (span.shape ?? 'bar') !== 'bracket';
        const tall = high && bar ? 'true' : undefined;
        // The words are a `Timeline`'s (a number that is cut is another number: they are whole or left out), here in the longest stretch between marks.
        const worded = bar && span.text !== undefined;
        const free = worded ? freeStretch(start, end, marksAt) : undefined;
        return (
          <Fragment key={index}>
            <span
              {...dataAttributes(tip(span.label))}
              className={lane.span}
              data-ov-part="span"
              data-ov-shape={span.shape ?? 'bar'}
              data-ov-tone={span.tone}
              data-ov-open={span.open === true ? 'true' : undefined}
              data-ov-capped={ends?.caps[index]}
              data-ov-text={tall}
              style={{ '--_from': round(start), '--_size': round(end - start) }}
            >
              {!worded ? null : (
                <span
                  className={lane.words}
                  style={{ '--_skip': free?.skip, '--_room': free?.room }}
                  data-ov-part="span-text"
                  data-ov-after={free !== undefined && free.skip > 0 ? '' : undefined}
                >
                  <span className={lane.plate}>{span.text}</span>
                </span>
              )}
            </span>
            {span.open === true && end < 100 ? (
              <span
                className={lane.tail}
                data-ov-part="tail"
                data-ov-tone={span.tone}
                data-ov-text={tall}
                style={{ '--_from': round(end), '--_size': round(100 - end) }}
              />
            ) : null}
          </Fragment>
        );
      })}
      {marks.map((mark, index) => (
        <span
          key={index}
          {...dataAttributes(tip(mark.label))}
          className={lane.mark}
          data-ov-part="mark"
          data-ov-tone={mark.tone}
          data-ov-plate={high && mark.icon !== undefined ? 'true' : undefined}
          data-ov-edge={ends?.edges[index] ? 'end' : undefined}
          style={{ '--_at': round(scale(mark.at)) }}
        >
          {mark.icon === undefined ? null : <Icon name={mark.icon} size={12} />}
        </span>
      ))}
    </>
  );
}

/**
 * One lane of work, waits and marks on a shared axis, in a table cell: what one row of a `Timeline` draws, at the width of its column. A
 * span that no other span crosses shows its `text` in the longest stretch of it without a mark, when the whole of it fits there. Where spans or marks cover one another, the worst is on top. A lane with more spans than pixels is drawn by pixel, the worst tone of
 * each, with one element for each tone; its tip counts the spans under the pointer. It is one image named by `label` and what it holds.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon calendar-clock
 */
export function LaneCell({
  label,
  domain,
  spans = [],
  marks = [],
  width,
  onSelect,
  onSelectMark,
  ...rest
}: LaneCellProps) {
  const [column, row] = useContext(CellColumn) ?? [];
  const widths = useContext(ColumnWidths);
  const drawn = column === undefined ? undefined : widths?.get(column);
  const pixels = Math.max(
    1,
    Math.floor(drawn === undefined ? (width ?? UNMEASURED) : drawn - CELL_INSETS),
  );
  const fills = drawn !== undefined || width === undefined;
  // What the domain reaches: all that is drawn, and all that can be said or taken at a time.
  const within = spans.filter((span) =>
    inside(domain, Math.min(span.from, span.to), Math.max(span.from, span.to), span.open),
  );
  const shownMarks = worstLast(
    thinned(
      marks.filter((mark) => inside(domain, mark.at, mark.at)),
      domain,
      pixels,
    ),
    markRank,
  );
  const scale = scaleOf(domain);
  const dense = spans.length > pixels;
  const runs = dense ? laneRuns(spans, domain, pixels) : undefined;
  const counted = (at: number) =>
    runs === undefined || runs.counts[at] === 0
      ? undefined
      : `${plural(runs.counts[at]!, 'span')} here`;
  const hit = slotStyles.hit ?? '';
  const shown = runs === undefined ? worstLast(readable(within), spanRank) : undefined;
  const ref = (element: HTMLSpanElement | null) => {
    if (element !== null) {
      lanes.set(
        element,
        readerOf(label, row, element, within, shownMarks, domain, { onSelect, onSelectMark }),
      );
      refreshSlot(element, pixels, counted, undefined, hit);
    }
  };

  const onClick =
    onSelect === undefined && onSelectMark === undefined
      ? undefined
      : (event: MouseEvent<HTMLSpanElement>) => {
          const box = event.currentTarget.getBoundingClientRect();
          const time =
            domain[0] + ((event.clientX - box.left) / box.width) * (domain[1] - domain[0]);
          const px = (domain[1] - domain[0]) / box.width;
          if (
            take(aim(within, shownMarks, time, reachOf(px), onSelectMark !== undefined), {
              onSelect,
              onSelectMark,
            })
          ) {
            // Not also the row's click.
            event.preventDefault();
          }
        };

  return (
    <span
      {...dataAttributes(rest)}
      ref={ref}
      className={styles.root}
      role="img"
      aria-label={`${label}: ${words(spans, marks)}`}
      data-ov-part="lane-cell"
      data-ov-dense={dense ? '' : undefined}
      style={{ '--_width': fills ? '100%' : `${String(pixels)}px` }}
      onClick={onClick}
      onPointerMove={
        dense
          ? (event) => {
              const element = event.currentTarget;
              showSlot(
                element,
                slotAt(element, event.clientX, pixels, undefined),
                pixels,
                counted,
                undefined,
                hit,
              );
            }
          : undefined
      }
      onPointerLeave={
        dense
          ? (event) => {
              clearSlot(event.currentTarget);
            }
          : undefined
      }
    >
      {runs === undefined ? null : (
        <svg
          className={styles.runs}
          width="100%"
          height={8}
          viewBox={`0 0 ${String(pixels)} 8`}
          preserveAspectRatio="none"
          aria-hidden="true"
        >
          {runs.work.map(([tone, d]) => (
            <path key={tone} className={styles.run} data-ov-tone={tone} d={d} />
          ))}
          {runs.waits === '' ? null : (
            <path className={styles.waits} data-ov-part="waits" d={runs.waits} />
          )}
        </svg>
      )}
      <Drawing
        spans={shown ?? []}
        marks={shownMarks}
        scale={scale}
        high={shown?.some((span) => span.text !== undefined && span.shape !== 'bracket') ?? false}
      />
    </span>
  );
}

export type SpanCellProps = {
  /** What the row is ("parse"): the start of the accessible name. */
  readonly label: string;
  /** The whole the span is a part of, in the span's unit: a run, a day. */
  readonly domain: readonly [number, number];
  /** The part; nothing when the row has none. */
  readonly span?: LaneSpan | undefined;
  /** The figure in words ("3 min"), printed after the lane. */
  readonly value?: string | undefined;
  /** The width of the lane in px, the figure not counted. Without it the lane fills what the figure leaves. */
  readonly width?: number | undefined;
  /** Takes the span, by a click or by Enter on a column's axis at its time. */
  readonly onSelect?: ((span: LaneSpan) => void) | undefined;
} & DataAttributes;

/**
 * Where one span stands in a whole, on a track, with its figure after it: the share a step has of its run. The same drawing as a
 * `LaneCell`, for a row that has one span and no shared axis. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon chart-column
 */
export function SpanCell({ label, domain, span, value, width, onSelect, ...rest }: SpanCellProps) {
  const [, row] = useContext(CellColumn) ?? [];
  const scale = scaleOf(domain);
  // A span the domain does not reach, or with a time that is none, has no place.
  const shown =
    span !== undefined &&
    inside(domain, Math.min(span.from, span.to), Math.max(span.from, span.to), span.open)
      ? span
      : undefined;
  const said = [span?.label, value].filter((part) => part !== undefined);
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.pair}
      role="img"
      aria-label={`${label}: ${said.length === 0 ? 'nothing' : said.join(', ')}`}
      data-ov-part="span-cell"
      data-ov-fill={width === undefined ? '' : undefined}
    >
      <span
        ref={(element) => {
          if (element !== null) {
            lanes.set(
              element.parentElement!,
              readerOf(label, row, element, shown === undefined ? [] : [shown], [], domain, {
                onSelect,
              }),
            );
          }
        }}
        className={styles.root}
        data-ov-track=""
        style={{
          '--_width': width === undefined ? '100%' : `${String(Math.max(1, Math.floor(width)))}px`,
        }}
        onClick={
          onSelect === undefined || shown === undefined
            ? undefined
            : (event) => {
                event.preventDefault();
                onSelect(shown);
              }
        }
      >
        <Drawing
          spans={shown === undefined ? [] : [shown]}
          marks={[]}
          scale={scale}
          high={shown?.text !== undefined}
        />
      </span>
      {value === undefined ? null : <span className={styles.value}>{value}</span>}
    </span>
  );
}
