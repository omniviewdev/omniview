import { DataTable, Stack, Text, type DataTableColumn } from '@omniviewdev/kit';
import {
  AxisHead,
  DayStrip,
  groupBy,
  LaneCell,
  max,
  OutcomeStrip,
  SpanCell,
  sum,
  useAxisCursor,
  worst,
  type Aggregated,
  type DayItem,
  type OutcomeItem,
} from '@omniviewdev/kit/cells';
import { useEffect, useMemo, useRef, useState } from 'react';

const START = Date.parse('2026-03-31T09:00:00Z');
const HOUR = 3_600_000;
const DOMAIN: readonly [number, number] = [START, START + HOUR];
const END = Date.parse('2026-03-31T12:00:00Z');
const DAY = 86_400_000;
const STATES = ['error', 'warning', 'success'] as const;
type State = (typeof STATES)[number];
const WORD: Readonly<Record<State, string>> = {
  error: 'failed',
  warning: 'waiting',
  success: 'passed',
};

type Part = {
  readonly group: string;
  readonly item: string;
  readonly name: string;
  readonly runs: ReadonlyArray<{ readonly state: State; readonly seconds: number | undefined }>;
  readonly days: ReadonlyArray<{ readonly count: number; readonly failed: number }>;
  readonly from: number;
  readonly to: number;
};

type Line = {
  readonly id: string;
  readonly name: string;
  readonly runs: readonly OutcomeItem[];
  readonly days: readonly DayItem[];
  readonly spans: ReadonlyArray<{
    readonly from: number;
    readonly to: number;
    readonly label: string;
    readonly text: string;
    readonly tone: State;
  }>;
  /** Seconds of the latest run: a sum of its parts, which says when one is not known. */
  readonly took: Aggregated<number>;
  /** `undefined`: no part of it has a state that is known. */
  readonly state: State | undefined;
  readonly children?: readonly Line[] | undefined;
};

/** A number from 0 to below `size` that is the same on every load. */
const mix = (seed: number, size: number) => (Math.imul(seed + 1, 2_654_435_761) >>> 8) % size;

function partsOf(groups: number, items: number, parts: number): Part[] {
  return Array.from({ length: groups * items * parts }, (_, index) => {
    const item = Math.floor(index / parts);
    const from = START + mix(index, 40) * 60_000;
    return {
      group: `Group ${String(Math.floor(item / items) + 1)}`,
      item: `Item ${String(item + 1)}`,
      name: `Part ${String(index + 1)}`,
      runs: Array.from({ length: 20 }, (_run, at) => ({
        state:
          mix(index * 31 + at, 29) === 0
            ? 'error'
            : mix(index * 17 + at, 23) === 0
              ? 'warning'
              : 'success',
        seconds: mix(index * 7 + at, 41) === 0 ? undefined : 5 + mix(index * 13 + at, 55),
      })),
      days: Array.from({ length: 30 }, (_day, at) => ({
        count: mix(index * 11 + at, 6),
        failed: mix(index * 5 + at, 9) === 0 ? 1 : 0,
      })),
      from,
      to: from + (2 + mix(index * 3, 18)) * 60_000,
    };
  });
}

/** One line of the table over the parts under it: each place of a strip is the worst state and the longest time of those parts. */
function lineOf(
  id: string,
  name: string,
  parts: readonly Part[],
  children?: readonly Line[],
): Line {
  const [figures] = groupBy(parts, () => id, {
    took: sum((part: Part) => part.runs.at(-1)?.seconds),
    state: worst((part: Part) => part.runs.at(-1)?.state, STATES),
  });
  const state = figures?.values.state.value;
  const runs = Array.from({ length: 20 }, (_, at): OutcomeItem => {
    const [run] = groupBy(parts, () => id, {
      seconds: max((part: Part) => part.runs[at]?.seconds),
      state: worst((part: Part) => part.runs[at]?.state, STATES),
    });
    // A state that is not known looks unknown, never passed.
    const known = run?.values.state.value;
    const seconds = run?.values.seconds.value;
    return {
      tone: known ?? 'neutral',
      value: seconds,
      label: `Run ${String(at + 1)}: ${known === undefined ? 'state not known' : WORD[known]}${seconds === undefined ? ', time not recorded' : `, ${String(seconds)} s`}`,
    };
  });
  const days = Array.from({ length: 30 }, (_, at): DayItem => {
    let count = 0;
    let failed = 0;
    for (const part of parts) {
      count += part.days[at]!.count;
      failed += part.days[at]!.failed;
    }

    return {
      at: END - (29 - at) * DAY,
      count,
      failed: failed === 0 ? undefined : failed,
      mark: at === 20 ? 'Release' : undefined,
    };
  });
  const spans = parts.map((part) => {
    const tone = part.runs.at(-1)!.state;
    return {
      from: part.from,
      to: part.to,
      tone,
      label: `${part.name} ${WORD[tone]}`,
      text: part.name,
    };
  });
  return { id, name, runs, days, spans, took: figures!.values.took, state, children };
}

/** Lines are made when their row is first asked for, so that a table of thousands is made as it is read. */
function outlineOf(parts: readonly Part[]): readonly Line[] {
  return groupBy(parts, (part) => part.group, {}).map((group) => {
    const items = groupBy(group.rows, (part) => part.item, {}).map((item) =>
      lineOf(
        item.key,
        item.key,
        item.rows,
        item.rows.map((part) => lineOf(part.name, part.name, [part])),
      ),
    );
    return lineOf(group.key, group.key, group.rows, items);
  });
}

const ids = (lines: readonly Line[]): string[] =>
  lines.flatMap((line) => (line.children === undefined ? [] : [line.id, ...ids(line.children)]));

/** A sum with a part that is not known is "at least" that. */
const took = ({ value, unknown }: Aggregated<number>) =>
  value === undefined ? 'unknown' : `${unknown > 0 ? '≥ ' : ''}${String(value)} s`;

const name: DataTableColumn<Line> = {
  id: 'name',
  header: 'Name',
  fit: 'id',
  text: (line) => line.name,
  cell: (line) => line.name,
};

const OUTLINE: ReadonlyArray<DataTableColumn<Line>> = [
  name,
  {
    id: 'runs',
    header: 'Recent runs',
    fit: 'fixed',
    width: 119,
    cell: (line) => (
      <OutcomeStrip label={`Recent runs of ${line.name}`} slots={20} items={line.runs} max={60} />
    ),
  },
  {
    id: 'days',
    header: 'Last 30 days',
    fit: 'fixed',
    width: 289,
    cell: (line) => (
      <DayStrip
        label={`Changes to ${line.name}`}
        end={END}
        days={30}
        timeZone="UTC"
        items={line.days}
      />
    ),
  },
  {
    id: 'place',
    header: 'In the hour',
    fit: 'fixed',
    width: 190,
    cell: (line) => {
      const span = line.spans.length === 1 ? line.spans[0] : undefined;
      return (
        <SpanCell
          label={line.name}
          domain={DOMAIN}
          width={96}
          span={span === undefined ? undefined : { ...span, text: undefined }}
          value={took(line.took)}
        />
      );
    },
  },
];

/** The same rows in words: what a row costs with no drawing in it. */
const WORDS: ReadonlyArray<DataTableColumn<Line>> = [
  name,
  {
    id: 'runs',
    header: 'Recent runs',
    fit: 'fixed',
    width: 119,
    cell: (line) => (line.state === undefined ? 'unknown' : WORD[line.state]),
  },
  {
    id: 'days',
    header: 'Last 30 days',
    fit: 'fixed',
    width: 289,
    cell: (line) => line.days.at(-1)?.count,
  },
  { id: 'place', header: 'In the hour', fit: 'fixed', width: 190, cell: (line) => took(line.took) },
];

function Nested({
  label,
  rows,
  columns,
}: {
  readonly label: string;
  readonly rows: readonly Line[];
  readonly columns: ReadonlyArray<DataTableColumn<Line>>;
}) {
  const [open, setOpen] = useState<ReadonlySet<string>>(() => new Set(ids(rows)));
  // A table is read across: the parts page gives an example that says so its whole width.
  return (
    <Stack direction="column" gap={4} data-example-wide="">
      <DataTable
        label={label}
        rows={rows}
        getRowKey={(line) => line.id}
        columns={columns}
        maxHeight={320}
        nest={{ children: (line) => line.children, open, onOpenChange: setOpen }}
      />
    </Stack>
  );
}

/** Group, item and part in one outline: the strips of every level stand in one column, and a sum with an unknown part says so. */
export const Outline = () => {
  const rows = useMemo(() => outlineOf(partsOf(2, 3, 4)), []);
  return <Nested label="Outline" rows={rows} columns={OUTLINE} />;
};

/**
 * The same levels on one time axis, with the cursor's time written beside the table by a subscriber that renders nothing. A span is taken by a
 * click, or on the axis by Up or Down to a row, Left or Right to a time and Enter.
 */
export const Timeline = () => {
  const rows = useMemo(() => outlineOf(partsOf(2, 3, 4)), []);
  const cursor = useAxisCursor(DOMAIN, 'UTC');
  const readout = useRef<HTMLSpanElement>(null);
  const [taken, setTaken] = useState('Nothing taken');
  useEffect(
    () =>
      cursor.subscribe((time) => {
        readout.current!.textContent =
          time === undefined
            ? 'No time'
            : `${String(Math.floor((time - START) / 60_000))} minutes in`;
      }),
    [cursor],
  );
  const columns = useMemo<ReadonlyArray<DataTableColumn<Line>>>(
    () => [
      name,
      {
        id: 'time',
        header: 'Time',
        fit: 'flex',
        width: 440,
        head: <AxisHead cursor={cursor} label="Time in the hour" />,
        cell: (line) => (
          <LaneCell
            label={line.name}
            domain={cursor.domain}
            spans={line.spans}
            marks={[{ at: START + 45 * 60_000, label: 'Release' }]}
            onSelect={(span) => {
              setTaken(span.label);
            }}
          />
        ),
      },
      {
        id: 'took',
        header: 'Took',
        fit: 'fixed',
        width: 90,
        align: 'end',
        cell: (line) => took(line.took),
      },
    ],
    [cursor],
  );
  return (
    <Stack direction="column" gap={4} data-example-wide="">
      <Nested label="Timeline" rows={rows} columns={columns} />
      <Text variant="caption" tone="muted">
        <span ref={readout}>No time</span>
      </Text>
      <Text variant="caption" tone="muted">
        {taken}
      </Text>
    </Stack>
  );
};

/** Five thousand parts, every group and item open: only the rows in view are drawn, and one line crosses them. */
export const FiveThousandRows = () => {
  const rows = useMemo(() => outlineOf(partsOf(50, 10, 10)), []);
  const cursor = useAxisCursor(DOMAIN, 'UTC');
  const columns = useMemo<ReadonlyArray<DataTableColumn<Line>>>(
    () => [
      name,
      ...OUTLINE.slice(1, 3),
      {
        id: 'time',
        header: 'Time',
        fit: 'flex',
        width: 262,
        head: <AxisHead cursor={cursor} label="Time across all parts" />,
        cell: (line) => <LaneCell label={line.name} domain={cursor.domain} spans={line.spans} />,
      },
    ],
    [cursor],
  );
  return <Nested label="Five thousand parts" rows={rows} columns={columns} />;
};

/** The same five thousand parts with words in every cell. */
export const FiveThousandRowsInWords = () => {
  const rows = useMemo(() => outlineOf(partsOf(50, 10, 10)), []);
  return <Nested label="Five thousand parts in words" rows={rows} columns={WORDS} />;
};
