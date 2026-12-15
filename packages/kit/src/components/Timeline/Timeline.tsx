import { Fragment } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import { Chip, type ChipTone } from '../Chip';
import { Icon, type IconName } from '../Icon';
import { tip } from '../TooltipHost';
import styles from './Timeline.module.css';
import { niceTicks } from './ticks';

export type TimelineSpan = {
  /** The start and the end, in the unit of the domain. Either may be given first, and a span that leaves the domain is cut to it. */
  readonly from: number;
  readonly to: number;
  /** What the span is, in words ("Initial delay"): a part of the row's name and the span's tip. */
  readonly label: string;
  /** The state or the data hue of the span, blue by default. */
  readonly tone?: ChipTone | DataColor | undefined;
  /** `bar` (default): a stretch of work. `hatch`: a wait, stripes of the colour. `bracket`: a window, drawn as a line through the middle of the row with a wall at each end, on the line of the ticks it counts and of the marks of the row. A mark that stands at its end caps it. */
  readonly shape?: 'bar' | 'hatch' | 'bracket' | undefined;
  /** It is still going on past `to`: from `to` the bar fades out toward the end of the domain. */
  readonly open?: boolean | undefined;
};

export type TimelineMark = {
  /** Where the mark stands, in the unit of the domain. A mark outside it stands on the nearest end. */
  readonly at: number;
  /** What the mark is, in words: a part of the row's name and the mark's tip. */
  readonly label: string;
  /** A glyph of the registry. Without one the mark is a small diamond. A mark that stands at the end of a `bracket` of its row caps it: the line of the window ends in the mark, which stays centred on its place. */
  readonly icon?: IconName | undefined;
  readonly tone?: ChipTone | undefined;
};

export type TimelineCadence = {
  /** The first tick, in the unit of the domain. A start before the domain begins at the first tick that is inside it. */
  readonly from: number;
  /** The distance between two ticks. */
  readonly every: number;
  /** Where the ticks stop. Default: the end of the domain. Ticks closer than 4 px are thinned to every k-th one, on real checks. */
  readonly until?: number | undefined;
  /** What the ticks are, in words ("Every 10 s"): a part of the row's name. */
  readonly label: string;
};

export type TimelineRow = {
  /** Names the row to the caller. Unique in the timeline. */
  readonly id: string;
  /** The row in a few words, on one line, in the label column. */
  readonly label: string;
  /** One code chip after the label: what the row does (`GET :8080 /ready`). The column is drawn only when some row has one. */
  readonly meta?: string | undefined;
  readonly spans?: readonly TimelineSpan[] | undefined;
  /** Ticks at a fixed distance: one box that repeats a tick, never a node for each tick, so a caller never builds a long list of them. */
  readonly cadence?: TimelineCadence | undefined;
  readonly marks?: readonly TimelineMark[] | undefined;
  /** The value at the end of the row, in the caller's words and unit. The column is drawn only when some row has one. */
  readonly value?: string | undefined;
};

export type TimelineProps = {
  /** Names the timeline ("Start"). */
  readonly label: string;
  /** Words for the eye in the empty cell of the axis row, left of the ticks, on the line of the ticks: the name of a group of rows ("Start", "Run"). They are not read, because the timeline is named by `label`: say the same words. A caption longer than the label column is cut at its end, whole in its tip. */
  readonly caption?: string | undefined;
  /** The start and the end of the axis, in the unit of the rows' spans, marks and cadence. */
  readonly domain: readonly [number, number];
  /** The text of a tick: its number, with no unit ("30"). The unit is `unit`, drawn once, after the last tick. */
  readonly format: (value: number) => string;
  /** The unit of the axis ("s", "MiB"), drawn once after the last tick and never on every tick. */
  readonly unit?: string | undefined;
  readonly rows: readonly TimelineRow[];
  /** A line over every row at one moment, named by its label. */
  readonly now?: TimelineMark | undefined;
  /** The width of the label column, in px. Default 130. */
  readonly labelWidth?: 96 | 130 | 160 | undefined;
  /** The width of the chip column, in px, when some row has a chip. It does not follow the chips, so that timelines stacked with the same widths have lanes of the same length. Default 160. */
  readonly metaWidth?: 160 | 240 | undefined;
} & DataAttributes;

/** A label within this share of an end of the axis is aligned to the end, so that it stays inside the axis. */
const END_SHARE = 10;

const round = (value: number) => Math.round(value * 1000) / 1000;

type Scale = (value: number) => number;

/** A value as a position on the axis, 0 to 100. A domain that is not a range, and a value that is not a number, are at 0. */
function scaleOf([from, to]: readonly [number, number]): Scale {
  const range = to - from;
  if (!(range > 0) || !Number.isFinite(range)) {
    return () => 0;
  }

  return (value) => (Number.isNaN(value) ? 0 : Math.min(100, Math.max(0, ((value - from) / range) * 100)));
}

type Cadence = { readonly from: number; readonly size: number; readonly gaps: number };

/** The box that repeats a tick: where it starts, how long it is, and how many gaps between its ticks. Nothing when no tick fits. */
function cadenceOf(cadence: TimelineCadence, domain: readonly [number, number], scale: Scale): Cadence | undefined {
  const [start, end] = domain;
  const { every } = cadence;
  if (!(end > start) || !(every > 0) || !Number.isFinite(every) || !Number.isFinite(cadence.from)) {
    return undefined;
  }

  const until = cadence.until === undefined || Number.isNaN(cadence.until) ? end : Math.min(cadence.until, end);
  const first = cadence.from < start ? cadence.from + Math.ceil((start - cadence.from) / every) * every : cadence.from;
  if (first > until) {
    return undefined;
  }

  const count = Math.floor((until - first) / every + 1e-9) + 1;
  const gaps = count - 1;
  return { from: scale(first), size: (gaps * every * 100) / (end - start), gaps };
}

/** How near two places on the axis are one place, in percent of its length: a hundredth, which is far under a pixel of any lane, and takes arithmetic's 0.30000000000000004 for 0.3. */
const SAME_PLACE = 0.01;

/** What caps a window: a glyph (12 px) or a diamond (7 px, turned). */
type Cap = 'glyph' | 'diamond';

type Ends = { readonly caps: ReadonlyArray<Cap | undefined>; readonly edges: readonly boolean[] };

/**
 * What stands at the end of each window (`bracket`) of a row: the window's cap, the larger of the marks at its end, and for each mark whether it is at the end of a window. A place is compared on the axis, after the cut
 * to the domain, so that a window and a mark that the domain cuts to its end are at one place; a window's end is its later side whichever is given first.
 */
function endsOf(row: TimelineRow, scale: Scale): Ends {
  const marks = row.marks ?? [];
  const at = marks.map((mark) => scale(mark.at));
  const edges = marks.map(() => false);
  const caps = (row.spans ?? []).map((span) => {
    if (span.shape !== 'bracket') {
      return undefined;
    }

    const end = scale(Math.max(span.from, span.to));
    let cap: Cap | undefined;
    marks.forEach((mark, index) => {
      if (Math.abs((at[index] ?? 0) - end) < SAME_PLACE) {
        edges[index] = true;
        cap = mark.icon === undefined ? (cap ?? 'diamond') : 'glyph';
      }
    });
    return cap;
  });
  return { caps, edges };
}

/** What a screen reader says for a row: its label and chip, then each thing it draws, then its value. */
function nameOf(row: TimelineRow): string {
  const head = row.meta === undefined ? row.label : `${row.label}, ${row.meta}`;
  const words = [...(row.spans ?? []).map((span) => span.label), ...(row.cadence === undefined ? [] : [row.cadence.label]), ...(row.marks ?? []).map((mark) => mark.label), ...(row.value === undefined ? [] : [row.value])];
  return words.length === 0 ? head : `${head}: ${words.join('; ')}`;
}

/**
 * Rows of spans, ticks at a cadence and marks on one axis: a duration drawn as a bar, a wait as stripes, a window as a line with a wall at each end, a repeating check as a line of ticks. The axis is the domain's, with three to five ticks on 1, 2 and 5 times a power of ten,
 * the caller's number for each and the unit once, after the last; every row shares it, and the columns of the labels, the chips and the values. A row is an image named by its label and everything it draws, so the numbers are read once, by words. Nothing outside the domain is
 * drawn outside the lane. A `now` line crosses every row. A window is on the line of the ticks and the marks of its row, and a mark that stands at its end caps it: the line ends in the glyph. A `caption` is the name of the group, in the empty cell of the axis row. Props are
 * closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon calendar-clock
 */
export function Timeline({ label, caption, domain, format, unit, rows, now, labelWidth = 130, metaWidth = 160, ...rest }: TimelineProps) {
  const scale = scaleOf(domain);
  const ticks = niceTicks(domain[0], domain[1]);
  const hasMeta = rows.some((row) => row.meta !== undefined);
  const hasValue = rows.some((row) => row.value !== undefined);

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role="group"
      aria-label={label}
      data-ov-part="timeline"
      data-ov-label-width={labelWidth}
      data-ov-meta-width={hasMeta ? metaWidth : undefined}
      data-ov-meta={hasMeta ? 'true' : undefined}
      data-ov-value={hasValue ? 'true' : undefined}
    >
      <div className={styles.grid} data-ov-part="grid" aria-hidden="true">
        <span className={styles.lane}>
          {ticks.map((tick) => (
            <span key={tick} className={styles.line} data-ov-part="grid-line" style={{ '--_at': round(scale(tick)) }} />
          ))}
        </span>
      </div>
      {caption === undefined ? null : (
        <span className={styles.caption} data-ov-part="caption" data-ov-clip="" aria-hidden="true">
          {caption}
        </span>
      )}
      <div className={styles.axis} data-ov-part="axis" aria-hidden="true">
        <span className={styles.lane}>
          {ticks.map((tick, index) => {
            const at = scale(tick);
            return (
              <span key={tick} className={styles.tick} data-ov-part="tick" data-ov-align={at < END_SHARE ? 'start' : at > 100 - END_SHARE ? 'end' : 'center'} style={{ '--_at': round(at) }}>
                {unit !== undefined && index === ticks.length - 1 ? `${format(tick)} ${unit}` : format(tick)}
              </span>
            );
          })}
        </span>
      </div>
      {rows.map((row) => {
        const cadence = row.cadence === undefined ? undefined : cadenceOf(row.cadence, domain, scale);
        const { caps, edges } = endsOf(row, scale);
        return (
          <div key={row.id} className={styles.row} role="img" aria-label={nameOf(row)} data-ov-part="row" data-ov-row={row.id}>
            <span className={styles.label} data-ov-part="label" data-ov-clip="">
              {row.label}
            </span>
            {hasMeta ? (
              <span className={styles.meta}>
                {row.meta === undefined ? null : (
                  <Chip size="small" mono tip={row.meta} data-ov-part="meta">
                    {row.meta}
                  </Chip>
                )}
              </span>
            ) : null}
            <span className={styles.plot} data-ov-part="plot">
              <span className={styles.lane}>
                {cadence === undefined ? null : (
                  <span
                    {...dataAttributes(tip(row.cadence?.label))}
                    className={styles.cadence}
                    data-ov-part="cadence"
                    data-ov-single={cadence.gaps === 0 ? 'true' : undefined}
                    style={{ '--_from': round(cadence.from), '--_size': round(cadence.size), '--_gaps': cadence.gaps }}
                  />
                )}
                {row.spans?.map((span, index) => {
                  const start = scale(Math.min(span.from, span.to));
                  const end = scale(Math.max(span.from, span.to));
                  return (
                    <Fragment key={index}>
                      <span
                        {...dataAttributes(tip(span.label))}
                        className={styles.span}
                        data-ov-part="span"
                        data-ov-shape={span.shape ?? 'bar'}
                        data-ov-tone={span.tone}
                        data-ov-open={span.open === true ? 'true' : undefined}
                        data-ov-capped={caps[index]}
                        style={{ '--_from': round(start), '--_size': round(end - start) }}
                      />
                      {span.open === true && end < 100 ? (
                        <span className={styles.tail} data-ov-part="tail" data-ov-tone={span.tone} style={{ '--_from': round(end), '--_size': round(100 - end) }} />
                      ) : null}
                    </Fragment>
                  );
                })}
                {row.marks?.map((mark, index) => (
                  <span key={index} {...dataAttributes(tip(mark.label))} className={styles.mark} data-ov-part="mark" data-ov-tone={mark.tone} data-ov-edge={edges[index] ? 'end' : undefined} style={{ '--_at': round(scale(mark.at)) }}>
                    {mark.icon === undefined ? null : <Icon name={mark.icon} size={12} />}
                  </span>
                ))}
              </span>
            </span>
            {hasValue ? (
              <span className={styles.valueCell}>
                {row.value === undefined ? null : (
                  <span className={styles.value} data-ov-part="value">
                    {row.value}
                  </span>
                )}
              </span>
            ) : null}
          </div>
        );
      })}
      {now === undefined ? null : (
        <div className={styles.over} data-ov-part="over">
          <span className={styles.lane}>
            <span {...dataAttributes(tip(now.label))} className={styles.now} role="img" aria-label={now.label} data-ov-part="now" data-ov-tone={now.tone} style={{ '--_at': round(scale(now.at)) }}>
              {now.icon === undefined ? null : <Icon name={now.icon} size={12} />}
            </span>
          </span>
        </div>
      )}
    </div>
  );
}
