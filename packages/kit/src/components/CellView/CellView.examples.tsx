import {
  CellView,
  LinkProvider,
  Stack,
  type Cell,
  type LinkHandler,
  type PageLinkTarget,
} from '@omniviewdev/kit';
import styles from './CellView.examples.module.css';

const hrefOf = (target: PageLinkTarget) => {
  const params = Object.entries<string>(target.params ?? {}).map(
    ([key, value]) => `${key}=${value}`,
  );
  return `#/${target.page}${params.length === 0 ? '' : `?${params.join('&')}`}`;
};

// A handler that goes nowhere: the examples are about how a cell looks.
const QUIET: LinkHandler = { hrefOf, onOpen: () => undefined };

const NOW = Date.now();
const MINUTE = 60_000;
const DAY = 86_400_000;

/** The cells of one example, one under the other in the width of a column, under the page's link handler. */
function Column({
  cells,
  narrow = false,
}: {
  readonly cells: readonly Cell[];
  readonly narrow?: boolean;
}) {
  return (
    <LinkProvider handler={QUIET}>
      <div className={narrow ? styles.narrow : styles.column}>
        <Stack gap={8} align="stretch">
          {cells.map((cell, index) => (
            <CellView key={index} cell={cell} />
          ))}
        </Stack>
      </div>
    </LinkProvider>
  );
}

/** Words: plain, in the code face, with a tip for what the cell abbreviates, and a long one that keeps its end when the column cuts it. */
export const Words = () => (
  <Column
    cells={[
      { kind: 'text', text: 'checkout' },
      { kind: 'text', text: '10.0.0.14' },
      { kind: 'text', text: 'sha256:8b8dd1f2c4a9', code: true },
      { kind: 'text', text: 'north, south +2', tip: 'north, south, east, west' },
      {
        kind: 'text',
        text: 'registry.example.com/team/service-with-a-long-name:2026.11.14-build.20481-linux-arm64',
      },
    ]}
  />
);

/** The seven roles of a state, and the clock of work that waits to start. */
export const States = () => (
  <Column
    cells={[
      { kind: 'status', label: 'Passed', role: 'healthy' },
      { kind: 'status', label: 'Running', role: 'running' },
      { kind: 'status', label: 'Terminating', role: 'progress' },
      { kind: 'status', label: 'Pending', role: 'progress', queued: true },
      { kind: 'status', label: '1/3', role: 'attention', tip: '1 of 3 ready' },
      { kind: 'status', label: 'Failed', role: 'error' },
      { kind: 'status', label: 'Suspended', role: 'stopped' },
      { kind: 'status', label: 'Update available', role: 'info' },
    ]}
  />
);

/** The time since an instant, one unit, kept current by the page's one clock; hover for the instant. */
export const Age = () => (
  <Column
    cells={[
      { kind: 'age', at: NOW - 45_000 },
      { kind: 'age', at: NOW - 12 * MINUTE },
      { kind: 'age', at: NOW - 17 * DAY },
    ]}
  />
);

/** The span of a run: one that is still going keeps counting, a finished one is fixed. */
export const Elapsed = () => (
  <Column
    cells={[
      { kind: 'elapsed', since: NOW - 372_000 },
      { kind: 'elapsed', since: NOW - 3 * DAY, until: NOW - 3 * DAY + 62 * MINUTE },
      { kind: 'elapsed', since: NOW - 3 * DAY, until: NOW - 3 * DAY + 7_000 },
    ]}
  />
);

/** An instant as the wall clock of the viewer: the time, the day, or both. */
export const Time = () => (
  <Column
    cells={[
      { kind: 'time', at: new Date(2026, 10, 16, 14, 3, 7).getTime() },
      { kind: 'time', at: new Date(2026, 10, 16, 14, 3, 7).getTime(), show: 'date' },
      { kind: 'time', at: new Date(2026, 10, 16, 14, 3, 7).getTime(), show: 'time' },
    ]}
  />
);

/** A reference: a link when the plugin has a page for it, plain text when it has none. A long name keeps its end. */
export const References = () => (
  <Column
    cells={[
      { kind: 'ref', text: 'orders-api', to: { page: 'services', params: { name: 'orders-api' } } },
      {
        kind: 'ref',
        text: 'orders-api-7d8c6f49b-x7k2m-orders-api-7d8c6f49b-x7k2m-orders-api-7d8c6f49b-x7k2m',
        to: { page: 'services', params: { name: 'orders' } },
      },
      { kind: 'ref', text: 'archived-orders' },
    ]}
  />
);

/** A value the thing does not state: the dash, never a zero or a phrase. The reason is in its accessible name. */
export const Missing = () => (
  <Column cells={[{ kind: 'none' }, { kind: 'none', reason: 'No selector' }]} />
);

/** A value that is not told is not a missing one: nobody knows it, it is not shared with the plugin, or the person has no access. */
export const NotTold = () => (
  <Column
    cells={[
      { kind: 'none', state: 'unknown' },
      { kind: 'none', state: 'refused' },
      { kind: 'none', state: 'forbidden', reason: 'Needs ListQueues' },
    ]}
  />
);

/** Figures in the code face: a count, a percent, a number cut to a precision. */
export const Figures = () => (
  <Column
    cells={[
      { kind: 'number', value: 1204 },
      { kind: 'number', value: 42.567, unit: 'percent', precision: 1 },
      { kind: 'number', value: 3.14159, precision: 3 },
      { kind: 'number', value: 1200, unit: 'count_per_second' },
    ]}
  />
);

/** Amounts with their unit, from the base unit of the signal vocabulary: bytes, seconds, cores, a rate. */
export const Amounts = () => (
  <Column
    cells={[
      { kind: 'quantity', value: 1_634_000_000, unit: 'bytes' },
      { kind: 'quantity', value: 34_359_738_368, unit: 'bytes' },
      { kind: 'quantity', value: 372, unit: 'seconds' },
      { kind: 'quantity', value: 0.25, unit: 'cores' },
      { kind: 'quantity', value: 1_572_864, unit: 'bytes_per_second' },
    ]}
  />
);

/** A share of a whole on a meter. The tone is the highest threshold the value has reached; the words beside the bar are the plugin's, or the percent. */
export const Ratios = () => (
  <Column
    cells={[
      {
        kind: 'ratio',
        value: 0.4,
        label: 'Requests',
        thresholds: [
          { at: 0.8, tone: 'warning' },
          { at: 0.95, tone: 'error' },
        ],
      },
      {
        kind: 'ratio',
        value: 0.86,
        label: 'Requests',
        thresholds: [
          { at: 0.8, tone: 'warning' },
          { at: 0.95, tone: 'error' },
        ],
      },
      {
        kind: 'ratio',
        value: 0.97,
        label: 'Requests',
        text: '1940m of 2',
        thresholds: [
          { at: 0.8, tone: 'warning' },
          { at: 0.95, tone: 'error' },
        ],
      },
    ]}
  />
);

/** Tags: a row of chips in one line; the ones that do not fit, and every one after the eighth, are one +N. A tag can carry a value, a tone, a glyph and a destination. */
export const Tags = () => (
  <Column
    cells={[
      {
        kind: 'tags',
        items: [
          { text: 'app', value: 'orders' },
          { text: 'tier', value: 'backend' },
          { text: 'canary' },
        ],
      },
      {
        kind: 'tags',
        items: [
          { text: 'Production', tone: 'success', icon: 'check' },
          { text: 'north-yard', to: { page: 'groups', params: { name: 'north-yard' } } },
          { text: 'Expires soon', tone: 'warning', icon: 'clock' },
        ],
      },
      {
        kind: 'tags',
        items: Array.from({ length: 12 }, (_, index) => ({ text: `region-${String(index + 1)}` })),
      },
    ]}
  />
);

/** A yes or a no: plain words by default, a state with a mark when the plugin names it. */
export const Booleans = () => (
  <Column
    cells={[
      { kind: 'bool', value: true },
      { kind: 'bool', value: false },
      { kind: 'bool', value: true, trueLabel: 'Enabled', falseLabel: 'Disabled' },
      { kind: 'bool', value: false, trueLabel: 'Enabled', falseLabel: 'Disabled' },
    ]}
  />
);

/** What a check found: the worst severity, and how many findings there are. */
export const Findings = () => (
  <Column
    cells={[
      { kind: 'finding', worst: 'error', count: 3 },
      { kind: 'finding', worst: 'warning', count: 12 },
      { kind: 'finding', worst: 'info', count: 1 },
    ]}
  />
);

/** The mark of a matrix: every one, some (the tip names them), and none, which is blank. */
export const Marks = () => (
  <Column
    cells={[
      { kind: 'mark', state: 'all' },
      { kind: 'mark', state: 'some', tip: 'orders, payments' },
      { kind: 'mark', state: 'none' },
    ]}
  />
);

/** The recent samples of a value, oldest first; a gap is a break in the line, and the newest sample is the dot. */
export const Trends = () => (
  <Column
    cells={[
      {
        kind: 'sparkline',
        label: 'Requests',
        values: [3, 5, 4, 8, 6, 9, 7, 12, 10, 14],
        unit: 'count_per_second',
      },
      {
        kind: 'sparkline',
        label: 'Memory',
        values: [0.2, 0.3, null, null, 0.5, 0.45, 0.6],
        unit: 'ratio',
      },
    ]}
  />
);

/** The parts of a whole in one thin bar. A part with no tone takes the next hue of the data palette. */
export const Splits = () => (
  <Column
    cells={[
      {
        kind: 'stackbar',
        label: 'Capacity',
        parts: [
          { label: 'On-demand', value: 14, tone: 'info' },
          { label: 'Spot', value: 11, tone: 'warning' },
          { label: 'Reserved', value: 6, tone: 'success' },
        ],
      },
      {
        kind: 'stackbar',
        label: 'Subnets',
        parts: [
          { label: 'Public', value: 3 },
          { label: 'Private', value: 6 },
          { label: 'Isolated', value: 2 },
        ],
      },
    ]}
  />
);
