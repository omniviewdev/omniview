import { useMemo, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import type { DataTableSort } from '../DataTable';
import { Legend, type LegendItem } from '../Legend';
import { Notice } from '../Notice';
import { MONTHS } from '../TimeAxis/format';
import { civilOf, resolveZone, type TimeZoneMode } from '../TimeAxis/zone';
import { tip } from '../TooltipHost';
import { alignBuckets, barsOf, bucketWords, stacksOf } from './bars';
import {
  annotationLayers,
  Cursor,
  readingAt,
  tallestReading,
  type ChartAnnotations,
  type ChartInspection,
  type ChartStop,
} from './inspection';
import { BY_TIME, ReadingsTable, type ReadingRow } from './ReadingsTable';
import { dateTicks, timeTicks } from './timeTicks';
import { timeWords } from './timeWords';
import styles from './LineChart.module.css';

export type LineChartPoint = {
  /** The instant, in epoch milliseconds. */
  readonly timeMs: number;
  /** The value. `null`, or a value that is not a number, is a gap: no sample there, never a zero. */
  readonly value: number | null;
};

export type LineChartSeries = {
  /** Keys the series. Unique among the series. */
  readonly id: string;
  /** What the series measures ("Bytes out"): its item of the key, and its words in the chart's name and in the tips. */
  readonly label: string;
  /** The colour of its line, its area and its mark in the key. */
  readonly tone: ChipTone | DataColor;
  /** In time order. The runtime's prepared metric points are this shape: pass a range result's `points` as they are. */
  readonly points: readonly LineChartPoint[];
  /** A dashed line: a second reading of the same quantity (in service against desired). */
  readonly dashed?: boolean | undefined;
  /** A fill under the line, for the series the chart is about. */
  readonly area?: boolean | undefined;
};

export type LineChartThreshold = {
  /** Where the line is drawn, in the unit of the value axis. */
  readonly value: number;
  /** Its words with its figure ("Alarm 80%"): printed at the end of the line, an item of the key and a part of the chart's name. */
  readonly label: string;
  /** Default: `warning`. */
  readonly tone?: ChipTone | undefined;
};

/** The lines drawn (`chart`) or the same readings as a table (`table`), which is the text alternative. */
export type LineChartView = 'chart' | 'table';

/** The heights of the plot in the closed scale, in px. */
export type LineChartHeight = 120 | 160 | 200;

export type LineChartProps = {
  /** What the chart shows over which span ("Egress, last 24 hours"): the start of its accessible name. */
  readonly label: string;
  /** The plot is prepared again when this, `range`, `format` or `thresholds` is another value: keep them between renders, and pass new data as a new array. */
  readonly series: readonly LineChartSeries[];
  /** The span of the time axis in epoch milliseconds, which a window asks for even where it has no sample. Default: the first instant to the last. */
  readonly range?: { readonly startMs: number; readonly endMs: number } | undefined;
  /** A value in words with its unit ("3.4 MB/s"), for the ticks, the tips and the name. A unit that every tick repeats is printed on the top tick only. Default: the number, grouped, up to two decimals. */
  readonly format?: ((value: number) => string) | undefined;
  /** The bottom of the value axis. Default: zero, or the lowest value or threshold when one is below it, down to a round number. */
  readonly min?: number | undefined;
  /** The top of the value axis (100 for a percent). Default: the highest value or threshold, up to a round number. */
  readonly max?: number | undefined;
  /** Dashed lines across the plot: an alarm, a budget, an objective. */
  readonly thresholds?: readonly LineChartThreshold[] | undefined;
  /** Of the plot. Default: 160. */
  readonly height?: LineChartHeight | undefined;
  /** The key under the plot. Default: shown for two series or more, or a threshold. */
  readonly legend?: boolean | undefined;
  /** The zone of the time labels. Default: `local`. */
  readonly zone?: TimeZoneMode | undefined;
  /**
   * `chart` (default) draws the lines. `table` lists every instant of the window with the value of each series, in the words of `format`, sortable by each column. The caller keeps the choice and offers the switch
   * (a `SegmentedControl` in the card's actions). The table scrolls in the height of the plot, keeps thresholds and events as words, and draws no time cursor; `inspection` is the caller's, so it is there again with the chart.
   */
  readonly view?: LineChartView | undefined;
  /** Time points or intervals on this plot, with independently selectable labels. */
  readonly annotations?: ChartAnnotations | undefined;
  /** A controlled time cursor in place of the sampled hover tips. Give several charts the same `timeMs` and `onChange` to link them. */
  readonly inspection?: ChartInspection | undefined;
} & DataAttributes;

const NUMBER = new Intl.NumberFormat('en-US', { maximumFractionDigits: 2 });
const plain = (value: number) => NUMBER.format(value);
const NO_THRESHOLDS: readonly LineChartThreshold[] = [];

const MINUTE = 60_000;
const DAY = 1440 * MINUTE;
/** The value axis has three or four ticks, so a small chart is never crowded and never bare. */
const MAX_VALUE_TICKS = 4;
/** A tip column per instant, up to this many over the width; beyond it, the instants nearest each column's middle. */
const MAX_COLUMNS = 240;
/** The drawing's own units: it is stretched to the plot, its strokes are not. */
const SCALE = 1000;

const finite = (value: number | null): value is number => value !== null && Number.isFinite(value);
const two = (value: number) => String(value).padStart(2, '0');
const round = (value: number) => Math.round(value * 10) / 10;
const share = (value: number) => Math.round(value * 100_000) / 100_000;

/**
 * The value axis: the round step (1, 2 or 5 times a power of ten) that puts four ticks or fewer from `low` to `high`, the ends widened to it unless given. Each tick is computed from a
 * whole number of steps and one division, so 0.3 is 0.3.
 */
function valueAxis(
  low: number,
  high: number,
  fixedLow: boolean,
  fixedHigh: boolean,
): { readonly bottom: number; readonly top: number; readonly ticks: readonly number[] } {
  for (let exponent = Math.floor(Math.log10(high - low)) - 1; ; exponent += 1) {
    for (const multiple of [1, 2, 5]) {
      const scale = 10 ** Math.abs(exponent);
      const valueOf = (count: number) =>
        exponent < 0 ? (count * multiple) / scale : count * multiple * scale;
      const step = valueOf(1);
      const first = fixedLow ? Math.ceil(low / step - 1e-9) : Math.floor(low / step + 1e-9);
      const last = fixedHigh ? Math.floor(high / step + 1e-9) : Math.ceil(high / step - 1e-9);
      if (last - first + 1 <= MAX_VALUE_TICKS) {
        return {
          bottom: fixedLow ? low : valueOf(first),
          top: fixedHigh ? high : valueOf(last),
          ticks: Array.from({ length: Math.max(0, last - first + 1) }, (_, index) =>
            valueOf(first + index),
          ),
        };
      }
    }
  }
}

/** The tick texts, bottom first: a unit every text repeats after its number is kept on the top one only. */
function tickTexts(ticks: readonly number[], format: (value: number) => string): string[] {
  const texts = ticks.map(format);
  const parts = texts.map((text) => /^(-?[\d.,]+)(\s*\D.*)$/.exec(text));
  const unit = parts[0]?.[2];
  if (texts.length < 2 || unit === undefined || parts.some((part) => part?.[2] !== unit)) {
    return texts;
  }

  return texts.map((text, index) =>
    index === texts.length - 1 ? text : (parts[index]?.[1] ?? text),
  );
}

/** A label at an end of the axis is set inside the plot's width rather than centred on its tick. */
const edgeOf = (at: number) => {
  if (at < 0.04) {
    return 'start';
  }

  return at > 0.96 ? 'end' : undefined;
};

const momentText = (millis: number, timeZone: string) => {
  const civil = civilOf(millis, timeZone);
  return `${MONTHS[civil.month - 1] ?? ''} ${String(civil.day)}, ${two(civil.hour)}:${two(civil.minute)}`;
};

/** The line of a series as runs between its gaps (a run of one sample is a dot), and the area under each run of two or more down to `base`. */
function traceOf(
  series: LineChartSeries,
  xOf: (time: number) => number,
  yOf: (value: number) => number,
  base: number,
): { readonly line: string; readonly area: string } {
  let line = '';
  let area = '';
  let run = '';
  let first = '';
  let last = '';
  let single = false;

  // Reuse the run's coordinates for both paths. A lone point has no fill.
  const flush = () => {
    if (run === '') {
      return;
    }

    line += `M${run}${single ? 'h0' : ''}`;
    if (series.area === true && !single) {
      area += `M${first} ${String(base)}L${run}L${last} ${String(base)}Z`;
    }

    run = '';
  };

  for (const point of series.points) {
    if (!finite(point.value) || !Number.isFinite(point.timeMs)) {
      flush();
      continue;
    }

    last = String(round(xOf(point.timeMs)));
    single = run === '';
    if (single) {
      first = last;
    } else {
      run += 'L';
    }

    run += `${last} ${String(round(yOf(point.value)))}`;
  }

  flush();
  return { line, area };
}

/** The instants of the window any series has, in order, and each series' value by instant. */
function readingsOf(
  series: readonly LineChartSeries[],
  start: number,
  end: number,
  bucketMs?: number,
) {
  const instants = new Set<number>();
  const values = series.map((one) => {
    const readings = new Map<number, number | null>();
    for (const { timeMs, value } of one.points) {
      // A bucket is in the window with any part of it.
      if (
        bucketMs === undefined
          ? timeMs >= start && timeMs <= end
          : timeMs + bucketMs > start && timeMs < end
      ) {
        instants.add(timeMs);
        readings.set(timeMs, value);
      }
    }

    return readings;
  });
  const all = [...instants].sort((a, b) => a - b);
  return { all: bucketMs === undefined ? all : alignBuckets(all, values, bucketMs), values };
}

const wordsOf = (instants: readonly number[], timeZone: string, bucketMs: number | undefined) =>
  bucketMs === undefined
    ? timeWords(instants, timeZone)
    : bucketWords(instants, bucketMs, timeZone);

/** The reading at every instant of the window, on one line: its time in the words of the table, and each series that has a sample there. */
function stopsOf(
  series: readonly LineChartSeries[],
  start: number,
  end: number,
  format: (value: number) => string,
  zone: TimeZoneMode,
  bucketMs: number | undefined,
): ChartStop[] {
  const { all, values } = readingsOf(series, start, end, bucketMs);
  const words = wordsOf(all, resolveZone(zone, undefined), bucketMs);
  const textAt = (timeMs: number) => {
    let text = words.text(timeMs);
    for (const [which, one] of series.entries()) {
      const value = values[which]?.get(timeMs);
      if (value !== undefined) {
        text += ` · ${one.label} ${finite(value) ? format(value) : 'no data'}`;
      }
    }

    return text;
  };

  // Worded when it is read: a chart shows one of its thousands of readings at a time.
  return all.map((timeMs) => ({
    timeMs,
    get text() {
      return textAt(timeMs);
    },
  }));
}

/** Up to `count` of a list, its ends included and evenly apart. */
function sampleOf<T>(list: readonly T[], count: number): readonly T[] {
  return list.length <= count
    ? list
    : Array.from(
        { length: count },
        (_, index) => list[Math.round((index * (list.length - 1)) / (count - 1))]!,
      );
}

type Column = {
  readonly left: number;
  readonly width: number;
  readonly guide: number;
  readonly text: string;
};

/** A tip column for each instant any series has (or for the instants nearest the middles of `MAX_COLUMNS` columns): its time and each series' value at it. */
function columnsOf(
  series: readonly LineChartSeries[],
  start: number,
  end: number,
  format: (value: number) => string,
  timeZone: string,
  bucketMs: number | undefined,
): Column[] {
  const { all, values } = readingsOf(series, start, end, bucketMs);
  const times = sampleOf(all, MAX_COLUMNS);
  // The tip of a bucket stands on its middle, so the tips of two buckets meet where the buckets do.
  const middle = (bucketMs ?? 0) / 2;
  const at = (time: number) => (time + middle - start) / (end - start);
  const inside = (place: number) => Math.min(1, Math.max(0, place));
  const nameOf =
    bucketMs === undefined
      ? (time: number) => momentText(time, timeZone)
      : bucketWords(all, bucketMs, timeZone).text;
  return times.map((time, index) => {
    const previous = times[index - 1];
    const next = times[index + 1];
    const left = previous === undefined ? 0 : inside((at(previous) + at(time)) / 2);
    const right = next === undefined ? 1 : inside((at(time) + at(next)) / 2);
    let text = nameOf(time);
    for (const [which, one] of series.entries()) {
      const value = values[which]?.get(time);
      if (value !== undefined) {
        text += `\n${one.label}: ${finite(value) ? format(value) : 'no data'}`;
      }
    }

    return {
      left: share(left),
      width: share(right - left),
      guide: right > left ? share(inside((at(time) - left) / (right - left))) : 0,
      text,
    };
  });
}

/** A series in words: its latest value, its lowest and its highest, or that it has no data. */
function summaryOf(one: LineChartSeries, format: (value: number) => string): string {
  let latest: number | undefined;
  let lowest = Infinity;
  let highest = -Infinity;
  for (const point of one.points) {
    if (finite(point.value)) {
      latest = point.value;
      lowest = Math.min(lowest, point.value);
      highest = Math.max(highest, point.value);
    }
  }

  return latest === undefined
    ? `${one.label} no data`
    : `${one.label} latest ${format(latest)}, lowest ${format(lowest)}, highest ${format(highest)}`;
}

/**
 * Values over time (the mock's `H.line`): a line for each series on a time axis, runs broken at the gaps, an optional area, dashed threshold lines with their words, a value axis of
 * three or four round ticks (from zero unless given), time ticks on round instants of the zone, and a key. It is one image named by `label` and each series' latest, lowest and highest
 * value by default. Controlled inspection replaces the hover tips with a time cursor and a reading above the plot. A `null` is a gap, never a zero. With no
 * value at all the plot says so. `view="table"` lists the same readings as a table. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon activity
 */
export function LineChart(props: LineChartProps) {
  return <TimeChart chart={props} />;
}

type TimeChartProps = {
  readonly chart: LineChartProps;
  /** The samples are amounts of buckets this long, drawn as stacked bars (`BarChart`). */
  readonly bucketMs?: number | undefined;
};

/** The one time-series drawing of the kit: lines, or bars. Not public: `LineChart` and `BarChart` are. */
export function TimeChart({ chart, bucketMs }: TimeChartProps) {
  // Kept here, so that a look at the chart does not lose it.
  const [sort, setSort] = useState(BY_TIME);
  return chart.view === 'table' ? (
    <Readings chart={chart} bucketMs={bucketMs} sort={sort} onSortChange={setSort} />
  ) : (
    <Drawing chart={chart} bucketMs={bucketMs} />
  );
}

/** A line of the chart beside its plot, its gap included: the time axis, and the reading. The table has the height of all of them. */
const LINE_HEIGHT = 20;
/** The words of a threshold: under the line when the plot has no room for them over it. */
const LABEL_HEIGHT = 16;
/** One line of the key under the plot, its gap included. */
const KEY_HEIGHT = 24;
/** One line of the events' labels under the plot, its gap included. */
const EVENTS_HEIGHT = 32;

/** The key is drawn by default for more than one series, and for the words of a threshold. */
const drawsKey = ({
  legend,
  series,
  thresholds = NO_THRESHOLDS,
}: Pick<LineChartProps, 'legend' | 'series' | 'thresholds'>) =>
  legend ?? (series.length > 1 || thresholds.length > 0);

function Readings({
  chart,
  bucketMs,
  sort,
  onSortChange,
}: TimeChartProps & {
  readonly sort: DataTableSort;
  readonly onSortChange: (sort: DataTableSort) => void;
}) {
  const {
    label,
    series,
    range,
    format = plain,
    thresholds = NO_THRESHOLDS,
    height = 160,
    zone = 'local',
    annotations,
    inspection,
  } = chart;
  const { start, end } = useMemo(
    () => windowOf(range, ...spanOf(series, bucketMs)),
    [range, series, bucketMs],
  );
  const rows = useMemo(() => {
    const { all, values } = readingsOf(series, start, end, bucketMs);
    return all.map((timeMs): ReadingRow => ({
      timeMs,
      values: values.map((known) => known.get(timeMs)),
    }));
  }, [series, start, end, bucketMs]);
  const timeZone = resolveZone(zone, undefined);
  const words = useMemo(
    () =>
      wordsOf(
        rows.map((row) => row.timeMs),
        timeZone,
        bucketMs,
      ),
    [rows, timeZone, bucketMs],
  );
  // A new answer brings a new `series`: the columns stay while its names do.
  const heads = JSON.stringify(series.map(({ id, label: name }) => ({ id, label: name })));
  const names = useMemo(
    () => JSON.parse(heads) as ReadonlyArray<{ readonly id: string; readonly label: string }>,
    [heads],
  );
  const marks =
    annotations &&
    annotationLayers(
      label,
      annotations,
      { start, end, scale: SCALE, xOf: projectTime(start, end) },
      timeZone,
      { id: undefined, hold: () => undefined },
    );
  const context: LegendItem[] = [
    ...thresholds.map((threshold): LegendItem => ({
      label: threshold.label,
      tone: threshold.tone ?? 'warning',
      mark: 'dashed',
    })),
    ...(marks?.visible ?? []).map((event): LegendItem => ({
      label: event.label,
      tone: event.tone,
      mark: event.endMs === undefined ? 'dashed' : 'ring',
    })),
  ];
  // The columns name the series, so a key of series alone is not drawn here, and events are words in the one key: the table takes the lines that are left, and what is below stays where it is.
  const keyHeight =
    (drawsKey(chart) ? KEY_HEIGHT : 0) +
    (marks?.visible ? EVENTS_HEIGHT : 0) -
    (context.length > 0 ? KEY_HEIGHT : 0);

  return (
    <div {...dataAttributes(chart)} className={styles.root} data-ov-part="line-chart">
      {rows.length > 0 ? (
        <ReadingsTable
          label={label}
          rows={rows}
          names={names}
          format={format}
          timeHeader={words.daily ? 'Date' : 'Time'}
          timeText={words.text}
          maxHeight={height + (inspection ? 2 : 1) * LINE_HEIGHT + keyHeight}
          sort={sort}
          onSortChange={onSortChange}
        />
      ) : (
        <div className={styles.chart} role="img" aria-label={`${label}: no data`}>
          <div className={styles.plot} data-ov-height={height}>
            <span className={styles.empty} data-ov-part="empty">
              No data
            </span>
          </div>
        </div>
      )}
      {marks && !marks.visible ? marks.key : null}
      {context.length > 0 ? <Legend label={`${label}: limits and events`} items={context} /> : null}
      {marks?.cut}
    </div>
  );
}

function Drawing({ chart, bucketMs }: TimeChartProps) {
  const {
    label,
    series,
    range,
    format,
    min,
    max,
    thresholds,
    height = 160,
    legend,
    zone,
    annotations,
    inspection,
  } = chart;
  const inspected = inspection !== undefined;
  const summary = inspection?.summary;
  const plot = useMemo(
    () =>
      preparePlot(
        { label, series, range, format, min, max, thresholds, height, legend, zone },
        bucketMs,
        inspected,
        summary,
      ),
    [
      label,
      series,
      range,
      format,
      min,
      max,
      thresholds,
      height,
      legend,
      zone,
      bucketMs,
      inspected,
      summary,
    ],
  );
  const { start, end } = plot;
  const timeZone = resolveZone(zone ?? 'local', undefined);
  const [held, hold] = useState<string>();
  const marks = useMemo(
    () =>
      annotations &&
      annotationLayers(
        label,
        annotations,
        { start, end, scale: SCALE, xOf: projectTime(start, end) },
        timeZone,
        { id: held, hold },
      ),
    [label, annotations, start, end, timeZone, held],
  );
  const given = inspection?.stops;
  const stops = useMemo(
    () =>
      inspected
        ? (given ?? stopsOf(series, start, end, format ?? plain, zone ?? 'local', bucketMs))
        : undefined,
    [inspected, given, series, start, end, format, zone, bucketMs],
  );
  // Given readings are each checked. Of the chart's own a sample is enough to know the room they need.
  const tallest = useMemo(
    () =>
      stops === undefined
        ? ''
        : tallestReading(given ?? sampleOf(stops, MAX_COLUMNS), start - (bucketMs ?? 0), end),
    [stops, given, start, end, bucketMs],
  );
  const read = inspection && stops && tallest ? { ...inspection, stops } : undefined;
  const reading = read && readingAt(read, bucketMs);

  return (
    <div {...dataAttributes(chart)} className={styles.root} data-ov-part="line-chart">
      <div
        className={styles.chart}
        role={inspection ? undefined : 'img'}
        aria-label={inspection ? undefined : plot.name}
        data-ov-part="chart"
        data-ov-inspection={inspection ? true : undefined}
      >
        {/* Above the plot, so that no reading hides a peak, a gap or a threshold. The tallest one keeps the room, so the plot stands still. The slider says the same words. */}
        {inspected && tallest !== null && (
          <div className={styles.reading} aria-hidden="true" data-ov-part="reading">
            <span className={styles.room} data-ov-room="">
              {tallest || '\u00a0'}
            </span>
            {reading?.exact ? <span>{reading.text}</span> : null}
          </div>
        )}
        {plot.values}
        <div className={styles.plot} data-ov-part="plot" data-ov-height={height}>
          {plot.drawing}
          {read && reading && (
            <Cursor
              label={label}
              plot={plot}
              bucketMs={bucketMs}
              inspection={read}
              reading={reading}
            />
          )}
          {/* Over the guide: an event keeps its colour at the inspected time. */}
          {marks?.overlay}
        </div>
        {plot.times}
      </div>
      {tallest !== null ? null : (
        <Notice
          tone="warning"
          title="Readings are not shown: one is empty, out of order or outside the time range."
        />
      )}
      {marks?.key}
      {plot.legend}
    </div>
  );
}

/** The first and the last instant of the samples, or the end of the last bucket; `Infinity` and `-Infinity` without one. */
function spanOf(series: readonly LineChartSeries[], bucketMs = 0): [first: number, last: number] {
  let first = Infinity;
  let last = -Infinity;
  for (const one of series) {
    for (const { timeMs } of one.points) {
      if (Number.isFinite(timeMs)) {
        first = Math.min(first, timeMs);
        last = Math.max(last, timeMs);
      }
    }
  }

  return [first, last + bucketMs];
}

/** The window on the time axis. An explicit one is kept as it is, however short; one that is not a forward window of finite instants, and the span of the samples, are at least a minute. */
function windowOf(
  range: LineChartProps['range'],
  first: number,
  last: number,
): {
  readonly start: number;
  readonly end: number;
  /** Whether a reading or the range says when it is. */ readonly known: boolean;
} {
  const rangeStart =
    range !== undefined && Number.isFinite(range.startMs) ? range.startMs : undefined;
  const rangeEnd = range !== undefined && Number.isFinite(range.endMs) ? range.endMs : undefined;
  const start = rangeStart ?? (first <= last ? first : 0);
  return {
    start,
    known: rangeStart !== undefined || first <= last,
    end:
      rangeEnd !== undefined && rangeEnd > start
        ? rangeEnd
        : Math.max(rangeEnd ?? (first <= last ? last : 0), start + MINUTE),
  };
}

const projectTime = (start: number, end: number) => (time: number) =>
  ((time - start) / (end - start)) * SCALE;

// Keep the series scan, ticks, traces and legend independent of both controlled selections.
function preparePlot(
  {
    label,
    series,
    range,
    format = plain,
    min,
    max,
    thresholds = NO_THRESHOLDS,
    height = 160,
    legend,
    zone = 'local',
  }: LineChartProps,
  bucketMs: number | undefined,
  inspected: boolean,
  summary: string | undefined,
) {
  const timeZone = resolveZone(zone, undefined);
  let first = Infinity;
  let last = -Infinity;
  let lowest = Infinity;
  let highest = -Infinity;
  for (const one of series) {
    for (const point of one.points) {
      if (Number.isFinite(point.timeMs)) {
        first = Math.min(first, point.timeMs);
        last = Math.max(last, point.timeMs);
      }

      if (finite(point.value)) {
        lowest = Math.min(lowest, point.value);
        highest = Math.max(highest, point.value);
      }
    }
  }

  const hasData = lowest <= highest;
  const { start, end, known } = windowOf(range, first, last + (bucketMs ?? 0));
  const readings = bucketMs === undefined ? undefined : readingsOf(series, start, end, bucketMs);
  const ticks = !known
    ? []
    : bucketMs !== undefined && bucketMs >= DAY && readings?.all.length
      ? dateTicks(readings.all, bucketMs, start, end, timeZone)
      : timeTicks(start, end, timeZone);
  if (readings) {
    const { tallest, whole } = stacksOf(readings);
    // Two at least for whole numbers: half of a restart is no tick.
    highest = whole ? Math.max(2, tallest) : tallest;
  }

  const marks = thresholds
    .map((threshold) => threshold.value)
    .filter((value) => Number.isFinite(value));
  // A bound that is not a finite number is no bound: the axis is found from the values, and never from NaN or an infinity, which no round step reaches.
  const bottom = min !== undefined && Number.isFinite(min) ? min : undefined;
  const top = max !== undefined && Number.isFinite(max) ? max : undefined;
  const low = bottom ?? Math.min(0, hasData ? lowest : 0, ...marks);
  const highEnd = top ?? Math.max(hasData ? highest : low, ...marks);
  const high = highEnd > low ? highEnd : low + (low === 0 ? 1 : Math.abs(low));
  const axis = Number.isFinite(high - low)
    ? valueAxis(low, high, bottom !== undefined, top !== undefined)
    : valueAxis(0, 1, false, false);
  const xOf = projectTime(start, end);
  const yOf = (value: number) => ((axis.top - value) / (axis.top - axis.bottom)) * SCALE;
  const at = (value: number) => share((value - axis.bottom) / (axis.top - axis.bottom));
  const bars =
    readings && bucketMs !== undefined
      ? barsOf(series, readings, bucketMs, { start, end, xOf, yOf })
      : undefined;
  const base = round(yOf(Math.min(Math.max(0, axis.bottom), axis.top)));
  const valueTexts = tickTexts(axis.ticks, format);
  const widest = valueTexts.reduce(
    (longest, text) => (text.length > longest.length ? text : longest),
    '',
  );
  const descriptions =
    summary === undefined
      ? hasData
        ? series.map((one) => summaryOf(one, format))
        : ['no data']
      : [summary];
  const name = `${label}: ${[...descriptions, ...thresholds.map((threshold) => threshold.label)].join('; ')}`;
  const showLegend = drawsKey({ legend, series, thresholds });
  const keyItems: LegendItem[] = [
    ...series.map((one): LegendItem => ({
      label: one.label,
      tone: one.tone,
      mark: bars ? 'square' : one.dashed === true ? 'dashed' : 'line',
    })),
    ...thresholds.map((threshold): LegendItem => ({
      label: threshold.label,
      tone: threshold.tone ?? 'warning',
      mark: 'dashed',
    })),
  ];

  return {
    name,
    start,
    end,
    xOf,
    scale: SCALE,
    values: (
      <div className={styles.values} data-ov-part="value-axis" aria-hidden="true">
        <span className={styles.sizer}>{widest}</span>
        {axis.ticks.map((tick, index) => (
          <span
            key={tick}
            className={styles.valueTick}
            style={{ '--_at': at(tick) }}
            data-ov-part="value-tick"
          >
            {valueTexts[index]}
          </span>
        ))}
      </div>
    ),
    drawing: (
      <>
        <svg
          className={styles.drawing}
          viewBox={`0 0 ${String(SCALE)} ${String(SCALE)}`}
          preserveAspectRatio="none"
          aria-hidden={inspected ? undefined : true}
          role={inspected ? 'img' : undefined}
          aria-label={inspected ? name : undefined}
        >
          {axis.ticks.map((tick, index) => (
            <line
              key={tick}
              className={index === 0 ? styles.baseline : styles.grid}
              x1={0}
              x2={SCALE}
              y1={round(yOf(tick))}
              y2={round(yOf(tick))}
              vectorEffect="non-scaling-stroke"
              data-ov-part={index === 0 ? 'baseline' : 'grid-line'}
            />
          ))}
          {bars && bars.gap !== '' ? (
            <path
              className={styles.gap}
              d={bars.gap}
              vectorEffect="non-scaling-stroke"
              data-ov-part="gap"
            />
          ) : null}
          {series.map((one, index) => {
            if (bars) {
              const d = bars.paths[index];
              return d ? (
                <path
                  key={index}
                  className={`${styles.series} ${styles.bar}`}
                  d={d}
                  data-ov-part="bar"
                  data-ov-tone={one.tone}
                />
              ) : null;
            }

            const trace = traceOf(one, xOf, yOf, base);
            return (
              <g
                key={index}
                className={styles.series}
                data-ov-part="series"
                data-ov-tone={one.tone}
              >
                {trace.area !== '' ? (
                  <path className={styles.area} d={trace.area} data-ov-part="area" />
                ) : null}
                <path
                  className={styles.line}
                  d={trace.line}
                  vectorEffect="non-scaling-stroke"
                  data-ov-part="line"
                  data-ov-dashed={one.dashed === true ? true : undefined}
                />
              </g>
            );
          })}
          {bars && bars.zero !== '' ? (
            <path
              className={styles.zero}
              d={bars.zero}
              vectorEffect="non-scaling-stroke"
              data-ov-part="zero"
            />
          ) : null}
          {thresholds.map((threshold, index) => (
            <g key={index} className={styles.series} data-ov-tone={threshold.tone ?? 'warning'}>
              <line
                className={styles.threshold}
                x1={0}
                x2={SCALE}
                y1={round(yOf(threshold.value))}
                y2={round(yOf(threshold.value))}
                vectorEffect="non-scaling-stroke"
                data-ov-part="threshold"
              />
            </g>
          ))}
        </svg>
        {thresholds.map((threshold, index) => (
          <span
            key={index}
            className={styles.thresholdLabel}
            style={{ '--_at': at(threshold.value) }}
            data-ov-part="threshold-label"
            data-ov-under={(1 - at(threshold.value)) * height < LABEL_HEIGHT ? true : undefined}
          >
            {threshold.label}
          </span>
        ))}
        {hasData ? (
          inspected ? null : (
            columnsOf(series, start, end, format, timeZone, bucketMs).map((column, index) => (
              <span
                key={index}
                {...dataAttributes(tip(column.text))}
                className={styles.column}
                style={{
                  '--_left': column.left,
                  '--_width': column.width,
                  '--_guide': column.guide,
                }}
                data-ov-part="column"
              />
            ))
          )
        ) : (
          <span className={styles.empty} data-ov-part="empty">
            No data
          </span>
        )}
      </>
    ),
    times: (
      <div className={styles.times} data-ov-part="time-axis" aria-hidden="true">
        {ticks.map((tick) => (
          <span
            key={tick.at}
            className={styles.timeTick}
            style={{ '--_at': share(tick.at) }}
            data-ov-edge={edgeOf(tick.at)}
            data-ov-part="time-tick"
          >
            {tick.text}
          </span>
        ))}
      </div>
    ),
    legend: showLegend ? <Legend items={keyItems} /> : null,
  };
}
