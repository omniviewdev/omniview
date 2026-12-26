import { memo, useLayoutEffect, useMemo, useRef, type KeyboardEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import type { DataColor } from '../../theme/dataColor';
import { Chip, type ChipTone } from '../Chip';
import { Icon, type IconName } from '../Icon';
import { ResourceGlyph } from '../ResourceGlyph';
import type { StatusRole } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import { tip } from '../TooltipHost';
import styles from './Timeline.module.css';
import { cadenceOf, endsOf, LaneDrawing, round, type Scale } from './LaneDrawing';
import { niceTicks } from './ticks';
import type { PlaybackStep } from './usePlaybackStep';
import { useTimelineTravel } from './useTimelineTravel';

export type TimelineSpan = {
  /** Names it to `onSelect`, unique in its row: with `onSelect` it is a button of its own. Without an id it is a part of the row. */
  readonly id?: string | undefined;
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
  /** Names it to `onSelect`, unique in its row: with `onSelect` it is a button of its own. Without an id it is a part of the row. */
  readonly id?: string | undefined;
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
  /** The object's glyph from the window's visual store, before the label. */
  readonly visual?: VisualRef | undefined;
  /** Indent the label and its glyph by this many levels, limited to two. The lane stays on the shared axis. */
  readonly depth?: number | undefined;
  /** One code chip after the label: what the row does (`GET :8080 /ready`). The column is drawn only when some row has one. */
  readonly meta?: string | undefined;
  readonly spans?: readonly TimelineSpan[] | undefined;
  /** Ticks at a fixed distance: one box that repeats a tick, never a node for each tick, so a caller never builds a long list of them. */
  readonly cadence?: TimelineCadence | undefined;
  readonly marks?: readonly TimelineMark[] | undefined;
  /** The value at the end of the row, in the caller's words and unit. The column is drawn only when some row has a value or a status. */
  readonly value?: string | undefined;
  /** A named, tinted state glyph at the end of the row, after the value if present. */
  readonly status?: StatusRole | undefined;
  /** Progress waiting to start: a clock instead of a loader. */
  readonly queued?: boolean | undefined;
  /** Elapsed time in the caller's format ("1:11"), in a separate, right-aligned column when any row has one. */
  readonly duration?: string | undefined;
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
  /** A live view: accent the playhead and let one open, non-queued progress glyph turn. Leave off for snapshots and paused views. */
  readonly live?: boolean | undefined;
  /** For a recording only: move from `now.at` to the next known timestamp, extending open bars that end at `now.at`.
   * Use `usePlaybackStep` above the views, pass the same clock while paused and set `live` while playing.
   * The interval must lie within the domain. Omit for gaps and streams with no known next observation. */
  readonly playback?: { readonly clock: PlaybackStep; readonly to: number } | undefined;
  /** The highlighted row, controlled by the caller. */
  readonly selectedId?: string | undefined;
  /** The span or mark of the highlighted row that is selected, by its id. */
  readonly selectedItem?: string | undefined;
  /** Makes every row one button. Called with the activated row's id, and with the id of the span or mark when one was activated. */
  readonly onSelect?: ((id: string, item?: string) => void) | undefined;
  /** The width of the label column, in px. Default 130. */
  readonly labelWidth?: 96 | 130 | 160 | 200 | undefined;
  /** The width of the chip column, in px, when some row has a chip. It does not follow the chips, so that timelines stacked with the same widths have lanes of the same length. Default 160. */
  readonly metaWidth?: 160 | 256 | undefined;
} & DataAttributes;

/** A label within this share of an end of the axis is aligned to the end, so that it stays inside the axis. */
const END_SHARE = 10;

type Axis = {
  readonly start: number;
  readonly end: number;
  readonly scale: Scale;
  readonly ticks: readonly number[];
};

/** A value as a position on the axis, 0 to 100. A domain that is not a range, and a value that is not a number, are at 0. */
function axisOf(start: number, end: number): Axis {
  const range = end - start;
  const scale: Scale = range > 0 && Number.isFinite(range)
    ? (value) => (Number.isNaN(value) ? 0 : Math.min(100, Math.max(0, ((value - start) / range) * 100)))
    : () => 0;
  return { start, end, scale, ticks: niceTicks(start, end) };
}

const STATUS_WORDS: Readonly<Record<StatusRole, string>> = {
  healthy: 'Healthy',
  running: 'Running',
  progress: 'In progress',
  attention: 'Needs attention',
  error: 'Error',
  stopped: 'Stopped',
  info: 'Information',
};

/** What a screen reader says for a row: its label and chip, then each thing it draws, then its value, state and duration. */
function nameOf(row: TimelineRow, status: string | undefined): string {
  const head = row.meta === undefined ? row.label : `${row.label}, ${row.meta}`;
  const words = row.spans?.map((span) => span.label) ?? [];
  if (row.cadence !== undefined) {
    words.push(row.cadence.label);
  }

  if (row.marks !== undefined) {
    for (const mark of row.marks) {
      words.push(mark.label);
    }
  }

  if (row.value !== undefined) {
    words.push(row.value);
  }

  if (status !== undefined && !words.includes(status)) {
    words.push(status);
  }

  if (row.duration !== undefined) {
    words.push(row.duration);
  }

  return words.length === 0 ? head : `${head}: ${words.join('; ')}`;
}

/** Whether something on the row can be chosen by itself. */
const hasItems = (row: TimelineRow) => row.spans?.some(({ id }) => id !== undefined) === true || row.marks?.some(({ id }) => id !== undefined) === true;

/** Left and Right go through a row: from the row itself to each thing on it, in the order of time. Home is the row, End the last thing. */
function onRowKey(event: KeyboardEvent<HTMLElement>) {
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey || !(event.target instanceof HTMLElement)) {
    return;
  }

  const at = (item: HTMLElement) => Number(item.style.getPropertyValue('--_from') || item.style.getPropertyValue('--_at'));
  const items = [...event.currentTarget.querySelectorAll<HTMLElement>('button[data-ov-item]')].sort((a, b) => at(a) - at(b));
  const stops = [event.currentTarget.querySelector<HTMLElement>('button[data-ov-part="pick"]'), ...items];
  const from = stops.indexOf(event.target), ahead = getComputedStyle(event.currentTarget).direction === 'rtl' ? 'ArrowLeft' : 'ArrowRight';
  const to = event.key === 'Home' ? 0 : event.key === 'End' ? stops.length - 1
    : event.key === ahead ? from + 1 : event.key === 'ArrowLeft' || event.key === 'ArrowRight' ? from - 1 : undefined;
  if (from < 0 || to === undefined) {
    return;
  }

  event.preventDefault();
  stops[to]?.focus();
}

type LaneProps = {
  readonly row: TimelineRow;
  readonly axis: Axis;
  readonly hasMeta: boolean;
  readonly hasValue: boolean;
  readonly interactive: boolean;
  readonly selected: boolean;
  readonly selectedItem: string | undefined;
  readonly moving: boolean;
  readonly cursor: number | undefined;
  readonly distance: number;
};

// A new list can reuse all but one row. Selection and motion reach only the rows that gain or lose them.
const Lane = memo(function Lane({ row, axis, hasMeta, hasValue, interactive, selected, selectedItem, moving, cursor, distance }: LaneProps) {
  const { scale } = axis;
  const cadence = row.cadence === undefined ? undefined : cadenceOf(row.cadence, axis);
  const ends = endsOf(row, scale);
  const status = row.status === undefined ? undefined : row.status === 'progress' && row.queued ? 'Queued' : STATUS_WORDS[row.status];
  const text = <span className={styles.label} data-ov-part="label" data-ov-clip="">{row.label}</span>;
  const items = interactive && hasItems(row);
  const Row = interactive && !items ? 'button' : 'div';
  const name = nameOf(row, status);
  const identity = row.visual === undefined ? text : (
    <span className={styles.identity}>
      <ResourceGlyph data-ov-part="visual" visual={row.visual.visual} type={row.visual.type} fallback={fallbackOf(row.visual)} marked={row.visual.marked} size={16} label={row.label} />
      {text}
    </span>
  );
  // An item that goes while it has the focus gives it to its row, so that nobody is thrown out of the timeline.
  const line = useRef<HTMLElement | null>(null);
  const focused = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    if (focused.current === null || focused.current.isConnected) {
      return;
    }

    focused.current = null;
    const active = document.activeElement;
    if (active === null || active === document.body) {
      (line.current?.querySelector<HTMLElement>('button[data-ov-part="pick"]') ?? line.current)?.focus();
    }
  });
  return (
    <Row
      ref={(element: HTMLElement | null) => {
        line.current = element;
      }}
      onFocus={interactive ? (event) => {
        focused.current = event.target;
      } : undefined}
      onBlur={interactive ? () => {
        focused.current = null;
      } : undefined}
      className={styles.row}
      role={items ? 'group' : interactive ? undefined : 'img'}
      type={interactive && !items ? 'button' : undefined}
      tabIndex={interactive && !items ? 0 : undefined}
      aria-label={items ? row.label : name}
      aria-current={!interactive && selected ? 'true' : undefined}
      aria-pressed={interactive && !items ? selected : undefined}
      onKeyDown={items ? onRowKey : undefined}
      data-ov-items={items ? 'true' : undefined}
      data-ov-part="row"
      data-ov-row={row.id}
      data-ov-selected={selected ? 'true' : undefined}
      data-ov-depth={row.depth !== undefined && row.depth >= 1 ? (row.depth >= 2 ? 2 : 1) : undefined}
    >
      {items ? <button type="button" tabIndex={0} className={styles.pick} aria-label={name} aria-pressed={selected && selectedItem === undefined} data-ov-part="pick">{identity}</button> : identity}
      {hasMeta ? (
        <span className={styles.meta} aria-hidden={items || undefined}>
          {row.meta === undefined ? null : (
            <Chip size="small" mono tip={row.meta} data-ov-part="meta">
              {row.meta}
            </Chip>
          )}
        </span>
      ) : null}
      <span className={styles.plot} data-ov-part="plot">
        <span className={styles.lane}>
          <LaneDrawing spans={row.spans} marks={row.marks} cadence={cadence} cadenceLabel={row.cadence?.label} ends={ends} scale={scale} distance={distance} cursor={cursor} items={items} selectedItem={selectedItem} />
        </span>
      </span>
      {hasValue ? (
        <span className={styles.valueCell} aria-hidden={items || undefined}>
          {row.value === undefined ? null : (
            <span className={styles.value} data-ov-part="value" data-ov-clip="">
              {row.value}
            </span>
          )}
          {row.status === undefined ? null : (
            <span {...dataAttributes(tip(status))} className={statusPaintClass(styles.status, row.status, true)} data-ov-part="status" data-ov-role={row.status}>
              <StatusGlyph role={row.status} queued={row.queued} motion={moving ? 'auto' : 'still'} />
            </span>
          )}
        </span>
      ) : null}
      {row.duration === undefined ? null : (
        <span className={styles.duration} aria-hidden={items || undefined} data-ov-part="duration" data-ov-clip="">
          {row.duration}
        </span>
      )}
    </Row>
  );
});

/**
 * Rows of spans, ticks at a cadence and marks on one axis: a duration drawn as a bar, a wait as stripes, a window as a line with a wall at each end, a repeating check as a line of ticks. The axis is the domain's, with three to five ticks on 1, 2 and 5 times a power of ten,
 * the caller's number for each and the unit once, after the last; every row shares it, and the columns of the labels, the chips and the values. A row is an image, or one button with `onSelect`, named by its label and everything it draws. A span or mark with an `id` is a button of its own then: the row stays one Tab stop, and Left and Right go through what is on it in the order of time. Nothing outside the domain is
 * drawn outside the lane. A `now` line crosses every row. A window is on the line of the ticks and the marks of its row, and a mark that stands at its end caps it: the line ends in the glyph. A `caption` is the name of the group, in the empty cell of the axis row. Props are
 * closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon calendar-clock
 */
export function Timeline({ label, caption, domain, format, unit, rows, now, live = false, playback, selectedId, selectedItem, onSelect, labelWidth = 130, metaWidth = 160, ...rest }: TimelineProps) {
  const [start, end] = domain;
  const axis = useMemo(() => axisOf(start, end), [start, end]);
  const { scale, ticks } = axis;
  const hasMeta = rows.some((row) => row.meta !== undefined);
  const hasStatus = rows.some((row) => row.status !== undefined);
  const hasValue = hasStatus || rows.some((row) => row.value !== undefined);
  const hasDuration = rows.some((row) => row.duration !== undefined);
  // One moving cue for the whole timeline. Changing selection must not move it to another row.
  const movingId = live && hasStatus ? rows.find((row) => row.status === 'progress' && !row.queued && row.spans?.some((span) => span.open))?.id : undefined;
  const interactive = onSelect !== undefined;
  const distance = playback && now && now.at >= start && playback.to > now.at && playback.to <= end
    && playback.clock.durationMs > 0 && Number.isFinite(playback.clock.durationMs)
    ? scale(playback.to) - scale(now.at) : 0;
  const travel = useTimelineTravel(playback?.clock, distance, rows, live);

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role="group"
      aria-label={label}
      ref={travel}
      data-ov-part="timeline"
      data-ov-label-width={labelWidth}
      data-ov-meta-width={hasMeta ? metaWidth : undefined}
      data-ov-meta={hasMeta ? 'true' : undefined}
      data-ov-value={hasValue ? 'true' : undefined}
      data-ov-status={hasStatus ? 'true' : undefined}
      data-ov-duration={hasDuration ? 'true' : undefined}
      data-ov-interactive={interactive ? 'true' : undefined}
      data-ov-live={live ? 'true' : undefined}
      onClick={onSelect === undefined ? undefined : (event) => {
        const target = event.target instanceof Element ? event.target : null, row = target?.closest('[data-ov-row]');
        if (row?.parentElement !== event.currentTarget) {
          return;
        }

        const id = row.getAttribute('data-ov-row')!, item = target?.closest('button[data-ov-item]')?.getAttribute('data-ov-item');
        if (item == null) {
          onSelect(id);
        } else {
          onSelect(id, item);
        }
      }}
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
      {rows.map((row) => (
        <Lane
          key={row.id}
          row={row}
          axis={axis}
          hasMeta={hasMeta}
          hasValue={hasValue}
          interactive={interactive}
          selected={row.id === selectedId}
          selectedItem={row.id === selectedId ? selectedItem : undefined}
          moving={row.id === movingId}
          cursor={distance ? now?.at : undefined}
          distance={distance}
        />
      ))}
      {now === undefined ? null : (
        <div className={styles.over} data-ov-part="over">
          <span className={styles.lane} data-ov-travel={distance ? 'head' : undefined}>
            <span {...dataAttributes(tip(now.label))} className={styles.now} role="img" aria-label={now.label} data-ov-part="now" data-ov-tone={now.tone} style={{ '--_at': round(scale(now.at)) }}>
              {now.icon === undefined ? null : <Icon name={now.icon} size={12} />}
            </span>
          </span>
        </div>
      )}
    </div>
  );
}
