import { Timeline, type TimelineRow } from '@omniviewdev/kit';
import styles from './Timeline.examples.module.css';
import { useState } from 'react';

const number = (value: number) => String(value);

const STARTUP: readonly TimelineRow[] = [
  {
    id: 'hook',
    label: 'Hook',
    meta: 'exec warmup.sh',
    spans: [{ from: 0, to: 4, label: 'Hook runs 4 s' }],
    marks: [{ at: 4, label: 'Hook done' }],
  },
  {
    id: 'probe',
    label: 'Probe',
    meta: 'GET :8080 /started',
    spans: [
      { from: 0, to: 10, label: 'Initial delay 10 s', shape: 'hatch' },
      { from: 10, to: 60, label: 'Window 50 s', shape: 'bracket', tone: 'warning' },
    ],
    cadence: { from: 10, every: 5, label: 'Every 5 s' },
    marks: [{ at: 60, label: 'Restart', icon: 'rotate-cw', tone: 'error' }],
    value: '50 s',
  },
];

/** Rows on one axis: a bar for work, stripes for a wait, a bracket for a window, ticks at a cadence and a glyph where something is done. A chip after each label and a value at its end; the unit is on the axis once. */
export const Default = () => (
  <div className={styles.frame}>
    <Timeline label="Start" domain={[0, 120]} format={number} unit="s" rows={STARTUP} />
  </div>
);

/** A line at the moment, over every row, while a row is still going on: its bar fades out toward the end. */
export const NowAndOpen = () => (
  <div className={styles.frame}>
    <Timeline
      label="Startup"
      domain={[0, 300]}
      format={number}
      unit="s"
      now={{ at: 120, label: 'Now', tone: 'info' }}
      rows={[
        {
          id: 'fetch',
          label: 'fetch',
          spans: [{ from: 0, to: 40, label: 'fetch 40 s', tone: 'success' }],
        },
        {
          id: 'build',
          label: 'build',
          spans: [{ from: 40, to: 70, label: 'build 30 s', tone: 'error' }],
          marks: [{ at: 70, label: 'Exit 1', icon: 'close', tone: 'error' }],
        },
        {
          id: 'serve',
          label: 'serve',
          spans: [{ from: 70, to: 120, label: 'serve, running', tone: 'cyan', open: true }],
        },
      ]}
    />
  </div>
);

const EXPORT: readonly TimelineRow[] = [
  {
    id: 'report',
    label: 'Monthly report',
    visual: { fallback: 'layers' },
    spans: [{ from: 0, to: 42, label: 'Export under way', open: true, tone: 'blue' }],
    value: '63 / 112',
    status: 'running',
    duration: '0:42',
  },
  {
    id: 'read',
    label: 'Read archive',
    depth: 1,
    visual: { fallback: 'database' },
    spans: [{ from: 0, to: 12, label: 'Archive read', tone: 'success' }],
    value: '112 items',
    status: 'healthy',
    duration: '0:12',
  },
  {
    id: 'render',
    label: 'Render pages',
    depth: 1,
    visual: { fallback: 'server' },
    spans: [{ from: 12, to: 42, label: 'Rendering', open: true, tone: 'cyan' }],
    value: '63 pages',
    status: 'progress',
    duration: '0:30',
  },
  {
    id: 'cover',
    label: 'Cover',
    depth: 2,
    visual: { fallback: 'box' },
    spans: [{ from: 12, to: 15, label: 'Cover ready', tone: 'success' }],
    value: '1 page',
    status: 'healthy',
    duration: '0:03',
  },
  {
    id: 'index',
    label: 'Index',
    depth: 2,
    visual: { fallback: 'list' },
    spans: [{ from: 15, to: 42, label: 'Indexing', open: true, tone: 'cyan' }],
    value: '62 pages',
    status: 'progress',
    duration: '0:27',
  },
  {
    id: 'publish',
    label: 'Publish',
    depth: 1,
    visual: { fallback: 'rocket' },
    value: 'Queued',
    status: 'progress',
    queued: true,
  },
];

/** Select a task anywhere along its row. A single live loader and the playhead show work under way; a clock marks work still waiting. */
export function LiveTasks() {
  const [selectedId, setSelectedId] = useState('render');
  return (
    <div className={styles.frame}>
      <Timeline
        label="Export tasks"
        caption="Export tasks"
        labelWidth={200}
        domain={[0, 60]}
        format={number}
        unit="s"
        rows={EXPORT}
        now={{ at: 42, label: 'Now', tone: 'info' }}
        live
        selectedId={selectedId}
        onSelect={setSelectedId}
      />
    </div>
  );
}

/** A read-only snapshot of the same work. Its open bars and states remain visible, but the loader is still. */
export const Snapshot = () => (
  <div className={styles.frame}>
    <Timeline
      label="Export at 42 s"
      caption="Export at 42 s"
      labelWidth={200}
      domain={[0, 60]}
      format={number}
      unit="s"
      rows={EXPORT}
      now={{ at: 42, label: 'Paused at 42 s' }}
    />
  </div>
);

const SERIES: readonly TimelineRow[] = [
  { id: 'queue', label: 'Queue', spans: [{ from: 0, to: 5, label: 'Queued 5 s', tone: 'gray' }] },
  {
    id: 'prepare',
    label: 'Prepare',
    spans: [{ from: 5, to: 13, label: 'Prepared 8 s', tone: 'blue' }],
  },
  {
    id: 'fetch',
    label: 'Fetch',
    spans: [{ from: 13, to: 32, label: 'Fetched 19 s', tone: 'green' }],
  },
  {
    id: 'build',
    label: 'Build',
    spans: [{ from: 32, to: 68, label: 'Built 36 s', tone: 'amber' }],
  },
  { id: 'test', label: 'Test', spans: [{ from: 68, to: 94, label: 'Tested 26 s', tone: 'red' }] },
  {
    id: 'bundle',
    label: 'Bundle',
    spans: [{ from: 94, to: 109, label: 'Bundled 15 s', tone: 'purple' }],
  },
  {
    id: 'publish',
    label: 'Publish',
    spans: [{ from: 109, to: 118, label: 'Published 9 s', tone: 'cyan' }],
  },
];

/** Seven phases of one run, each drawn on the same time scale in its own data hue. */
export const Series = () => (
  <div className={styles.frame}>
    <Timeline label="Run phases" domain={[0, 120]} format={number} unit="s" rows={SERIES} />
  </div>
);

const SEVERAL: ReadonlyArray<{ readonly label: string; readonly rows: readonly TimelineRow[] }> = [
  {
    label: 'Start',
    rows: [
      {
        id: 'delay',
        label: 'Delay',
        meta: 'GET :8080 /ready',
        spans: [{ from: 0, to: 10, label: 'Delay 10 s', shape: 'hatch' }],
        cadence: { from: 10, every: 5, label: 'Every 5 s' },
        value: '10 s',
      },
    ],
  },
  {
    label: 'Stop',
    rows: [
      {
        id: 'hook',
        label: 'Hook',
        meta: 'sleep 5 s',
        spans: [{ from: 0, to: 5, label: 'Hook 5 s', tone: 'purple' }],
      },
      {
        id: 'grace',
        label: 'Grace',
        spans: [{ from: 0, to: 30, label: 'Grace 30 s', shape: 'bracket' }],
        marks: [{ at: 30, label: 'Killed', icon: 'close', tone: 'error' }],
        value: '30 s',
      },
    ],
  },
];

/** Timelines stacked with one label width, one chip width and each its own axis: the lanes start and end at the same places, so equal times stand at equal places. Each is named by a caption, in the empty cell of its axis row, on the line of its ticks. */
export const SeveralAxes = () => (
  <div className={styles.stack}>
    {SEVERAL.map((entry) => (
      <Timeline
        key={entry.label}
        label={entry.label}
        caption={entry.label}
        domain={[0, 30]}
        format={number}
        unit="s"
        labelWidth={96}
        rows={entry.rows}
      />
    ))}
  </div>
);

/**
 * A window is a line through the middle of the row with a wall at each end, on the line of its ticks and its marks. A mark that stands at its end caps it: the line ends in the glyph, which stays at its place (the first row). A window that nothing
 * caps has both walls (the second), and a mark at its start sits on the line (the third: the signal at 5 s, then the kill at the end of the window).
 */
export const Windows = () => (
  <div className={styles.frame}>
    <Timeline
      label="Run"
      caption="Run"
      domain={[0, 60]}
      format={number}
      unit="s"
      rows={[
        {
          id: 'check',
          label: 'Check',
          meta: 'GET :8080 /live',
          spans: [
            { from: 0, to: 10, label: 'Initial delay 10 s', shape: 'hatch' },
            { from: 10, to: 40, label: 'Window 30 s', shape: 'bracket', tone: 'warning' },
          ],
          cadence: { from: 10, every: 10, label: 'Every 10 s' },
          marks: [{ at: 40, label: 'Restart', icon: 'rotate-cw', tone: 'error' }],
          value: '30 s',
        },
        {
          id: 'ready',
          label: 'Ready',
          meta: 'TCP :8080',
          spans: [{ from: 5, to: 25, label: 'Window 20 s', shape: 'bracket' }],
          cadence: { from: 5, every: 5, label: 'Every 5 s' },
          value: '20 s',
        },
        {
          id: 'stop',
          label: 'Stop',
          meta: 'SIGTERM',
          spans: [{ from: 0, to: 50, label: 'Grace 50 s', shape: 'bracket', tone: 'info' }],
          marks: [
            { at: 5, label: 'Signal', tone: 'warning' },
            { at: 50, label: 'Killed', icon: 'close', tone: 'error' },
          ],
          value: '50 s',
        },
      ]}
    />
  </div>
);

const clock = (value: number) => `14:${String(value).padStart(2, '0')}`;
const LIFE: readonly TimelineRow[] = [
  {
    id: 'revisions',
    label: 'Revisions',
    marks: [
      { id: 'r6', at: 4, label: 'r6 installed 14:04' },
      { id: 'r7', at: 31, label: 'r7 upgraded 14:31', tone: 'error' },
    ],
  },
  {
    id: 'checkout',
    label: 'checkout',
    visual: { fallback: 'box' },
    spans: [
      { id: 'up', from: 0, to: 33, label: '3 of 3 ready', tone: 'success' },
      { id: 'gap', from: 14, to: 14.2, label: '2 of 3 ready', tone: 'warning' },
      { id: 'down', from: 33, to: 50, label: '1 of 3 ready', tone: 'error' },
    ],
    value: '1/3',
  },
  {
    id: 'outside',
    label: 'Changed outside',
    marks: [
      { id: 'config', at: 26, label: 'edited by hand 14:26', icon: 'pencil', tone: 'warning' },
    ],
  },
];

/** A span or a mark with an `id` is chosen by itself: a pointer has 24 px for it, however short it is. Tab goes from row to row, Left and Right through what is on the row in the order of time. */
export const Items = () => {
  const [[row, item], select] = useState<readonly [string, (string | undefined)?]>([
    'outside',
    'config',
  ]);
  return (
    <div className={styles.frame}>
      <Timeline
        label="Life"
        domain={[0, 50]}
        format={clock}
        rows={LIFE}
        selectedId={row}
        selectedItem={item}
        onSelect={(...chosen) => {
          select(chosen);
        }}
      />
    </div>
  );
};

/** A cadence is one box that runs to the end of its axis, whatever its step: where the ticks would be closer than 4 px every k-th check is drawn, and a cadence that starts before the axis begins at its first tick. */
export const DenseCadence = () => (
  <div className={styles.frame}>
    <Timeline
      label="Checks"
      domain={[0, 600]}
      format={number}
      unit="s"
      labelWidth={160}
      rows={[
        {
          id: 'fast',
          label: 'Every second',
          cadence: { from: 0, every: 1, label: 'Every second' },
        },
        { id: 'slow', label: 'Every 30 s', cadence: { from: -10, every: 30, label: 'Every 30 s' } },
      ]}
    />
  </div>
);

/** No row to draw: the axis stands alone. */
export const Empty = () => (
  <div className={styles.frame}>
    <Timeline label="Nothing yet" domain={[0, 90]} format={number} unit="s" rows={[]} />
  </div>
);

const DAYS = ['Mon 28', 'Tue 29', 'Wed 30', 'Thu 31'];
const WEEK: readonly TimelineRow[] = DAYS.map((label, index) => ({
  id: label,
  label,
  spans:
    index === 3
      ? [
          {
            from: 0,
            to: 24,
            label: 'All day: no backup may run',
            text: '0',
            tone: 'gray',
            shape: 'hatch',
          },
        ]
      : [
          {
            from: 0,
            to: 6,
            label: '00:00 to 06:00: 4 backups at once',
            text: '4 at once',
            tone: 'green',
          },
          {
            from: 6,
            to: 20,
            label: '06:00 to 20:00: no backup may run',
            text: '0',
            tone: 'gray',
            shape: 'hatch',
          },
          {
            from: 20,
            to: 24,
            label: '20:00 to 24:00: 2 backups at once',
            text: '2 at once',
            tone: 'blue',
          },
        ],
  marks:
    index === 1
      ? [{ at: 4, label: 'Two copies expire, 04:00', icon: 'clock', tone: 'warning' }]
      : [],
}));

/** A week by days: a tick every 6 hours, the number of each span written in it, and a mark that stands on a bar. */
export const Week = () => (
  <div className={styles.frame}>
    <Timeline
      label="When backups may run"
      domain={[0, 24]}
      tickEvery={6}
      format={(hour) => String(hour).padStart(2, '0')}
      unit="h"
      labelWidth={96}
      rows={WEEK}
    />
  </div>
);

const RELEASE = 'omniview-metrics-';
const WORKLOADS = ['prometheus-node-exporter', 'grafana', 'state-metrics', 'operator'];

function Life({ pending }: { readonly pending?: boolean }) {
  return (
    <Timeline
      label="Life"
      domain={[0, 100]}
      format={(value) => String(value)}
      labelWidth={200}
      rows={[
        {
          id: 'revisions',
          label: 'Revisions',
          lead: {},
          value: 'r3',
          marks: [{ at: 4, label: 'r1' }],
        },
        ...WORKLOADS.map((name) => ({
          id: name,
          label: `${RELEASE}${name}`,
          stem: RELEASE,
          value: '1/1',
          status: 'healthy' as const,
          pending,
          spans: [
            { from: 1, to: 99, label: 'Not recorded', shape: 'gap' as const },
            { from: 99, to: 100, label: 'Ready', tone: 'success' as const },
          ],
        })),
        {
          id: 'outside',
          label: 'Changed outside',
          lead: { icon: 'pencil', tone: 'warning' },
          pending,
          marks: [{ at: 70, label: 'Restarted', icon: 'pencil', tone: 'warning' }],
        },
        {
          id: 'cluster',
          label: 'Cluster',
          lead: { icon: 'circle', tone: 'neutral' },
          pending,
          marks: [{ at: 96, label: 'Revision', icon: 'circle' }],
        },
      ]}
    />
  );
}

/** Lanes of a release: a stem the names share gives way first, and what was not recorded is a thin dashed line. */
export const SharedStemAndGaps = () => <Life />;

/** The same lanes while their history is read: every row keeps its box. */
export const PendingRows = () => <Life pending />;
