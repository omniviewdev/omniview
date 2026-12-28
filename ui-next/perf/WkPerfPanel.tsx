import {
  Icon,
  IconButton,
  KeyValue,
  ListRows,
  MiddleEllipsis,
  ProgressBar,
  Readout,
  SectionCard,
  Sparkline,
  Stack,
  Status,
  type KeyValueRow,
  type ListRow,
} from '@omniviewdev/kit';
import { useEffect, useState, useSyncExternalStore } from 'react';
import type { WkPerfStore } from './store';
import {
  CAPTURE_GLYPHS,
  CAPTURE_NAMES,
  CLIENT_GLYPHS,
  clientName,
  cpuCeiling,
  formatBytes,
  formatClock,
  formatCount,
  formatFigure,
  latest,
  processName,
  type WkPerfCapture,
  type WkPerfClient,
  type WkPerfLive,
  type WkPerfProcess,
} from './status';

// The detail of the profiling indicator: what the host's recorder holds, who is attached, what is being captured and what the host's processes cost. Facts and numbers under short names, composed from the kit's parts and nothing else.

/** The samples of a full series: one a second, the last minute (`historyLen` of `internal/wkperf/live.go`). A line with this capacity grows from its right edge and keeps one time scale. */
const SAMPLES = 60;

const MIB = 1024 * 1024;

/** The loopback address of the listener, without its scheme: what a profiler is pointed at. */
const addressOf = (listener: string) => listener.replace(/^https?:\/\//, '');

/** How long ago a status says something started: both are times on the recorder's own clock. */
const since = (live: WkPerfLive, startMs: number) => formatClock(live.uptimeMs - startMs);

function traceRows(
  trace: string,
  listener: string,
  live: WkPerfLive | undefined,
): readonly KeyValueRow[] {
  const rows: KeyValueRow[] = [
    { label: 'File', value: <MiddleEllipsis tail={24}>{trace}</MiddleEllipsis>, mono: true },
  ];
  if (listener !== '') {
    rows.push({ label: 'Listener', value: addressOf(listener), mono: true });
  }

  if (live === undefined) {
    return rows;
  }

  const rate = latest(live.trace.rate);
  rows.push(
    { label: 'Size', value: formatBytes(live.trace.bytes) },
    { label: 'Events', value: formatCount(live.trace.events) },
    {
      label: 'Rate',
      value: (
        <Stack direction="row" gap={8} align="center">
          <Readout>{rate === undefined ? '' : `${formatFigure(rate)} /s`}</Readout>
          <Sparkline
            label="Events per second, last minute"
            values={live.trace.rate}
            capacity={SAMPLES}
          />
        </Stack>
      ),
    },
    { label: 'Marks', value: formatCount(live.trace.marks) },
  );
  if (live.trace.dropped > 0) {
    rows.push({
      label: 'Dropped',
      value: <Status role="attention">{formatCount(live.trace.dropped)}</Status>,
    });
  }

  if (live.trace.rejected > 0) {
    rows.push({
      label: 'Rejected',
      value: <Status role="attention">{formatCount(live.trace.rejected)}</Status>,
    });
  }

  if (live.trace.failed) {
    rows.push({ label: 'Write', value: <Status role="error">Failed</Status> });
  }

  return rows;
}

function TraceSection({
  store,
  live,
}: {
  readonly store: WkPerfStore;
  readonly live: WkPerfLive | undefined;
}) {
  const [copied, setCopied] = useState(false);
  // The check stands for a moment after the copy, and goes: the label of the button never changes.
  useEffect(() => {
    if (!copied) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setCopied(false);
    }, 1500);
    return () => {
      clearTimeout(timer);
    };
  }, [copied]);

  const { boot } = store;
  if (boot === undefined) {
    return null;
  }

  return (
    <SectionCard
      title="Trace"
      level={3}
      meta={live === undefined ? undefined : formatClock(live.uptimeMs)}
      pad
      actions={
        <>
          <IconButton
            icon={copied ? 'check' : 'copy'}
            label="Copy trace path"
            variant="ghost"
            size="row"
            onClick={() => {
              void store.copyTrace().then(setCopied);
            }}
          />
          <IconButton
            icon="folder"
            label="Reveal trace"
            variant="ghost"
            size="row"
            onClick={() => {
              void store.revealTrace();
            }}
          />
        </>
      }
    >
      <KeyValue rows={traceRows(boot.trace, boot.listener, live)} labelWidth={96} />
    </SectionCard>
  );
}

function clientRow(live: WkPerfLive, client: WkPerfClient): ListRow {
  return {
    id: `${client.kind}:${client.agent}`,
    icon: <Icon name={CLIENT_GLYPHS[client.kind]} />,
    title: clientName(client),
    meta: since(live, client.sinceMs),
  };
}

function captureRow(live: WkPerfLive, capture: WkPerfCapture): ListRow {
  const name = CAPTURE_NAMES[capture.kind];
  const elapsed = Math.max(0, live.uptimeMs - capture.startMs);
  return {
    id: `${capture.kind}:${String(capture.startMs)}`,
    icon: <Icon name={CAPTURE_GLYPHS[capture.kind]} />,
    title: name,
    meta:
      capture.durationMs > 0
        ? `${formatClock(elapsed)} / ${formatClock(capture.durationMs)}`
        : formatClock(elapsed),
    // The length that was asked for is a bar; a capture that runs until its client stops it has none.
    detail:
      capture.durationMs > 0 ? (
        <ProgressBar
          label={`${name} capture`}
          value={(elapsed / capture.durationMs) * 100}
          valueText={`${formatClock(elapsed)} of ${formatClock(capture.durationMs)}`}
        />
      ) : undefined,
  };
}

/** A process: what it costs now, as numbers that line up from row to row, each before the line of its last minute. The lines are named for the trend only, so that a screen reader does not say a number twice. */
function processRow(process: WkPerfProcess): KeyValueRow {
  const name = processName(process);
  const cpu = latest(process.cpu);
  const rss = latest(process.rss);
  return {
    id: process.key,
    label: name,
    value: (
      <Stack direction="row" gap={8} align="center">
        <Readout>{cpu === undefined ? '' : `${formatFigure(cpu)}%`}</Readout>
        <Sparkline
          label={`${name} CPU, last minute`}
          values={process.cpu}
          max={cpuCeiling(process.cpu)}
          capacity={SAMPLES}
        />
        <Readout width="medium">{rss === undefined ? '' : formatBytes(rss * MIB)}</Readout>
        <Sparkline
          label={`${name} memory, last minute`}
          values={process.rss}
          scale="fit"
          capacity={SAMPLES}
        />
      </Stack>
    ),
  };
}

/** A section of the detail: its title and the count of what it lists, and the list when there is anything in it. A section with nothing in it is its heading and a zero. */
function Section({ title, rows }: { readonly title: string; readonly rows: readonly ListRow[] }) {
  return (
    <SectionCard title={title} level={3} count={rows.length}>
      {rows.length === 0 ? undefined : <ListRows label={title} rows={rows} />}
    </SectionCard>
  );
}

/** The detail the indicator opens: the trace and its two actions, the clients, the captures and the processes. It asks the host to keep its status coming for as long as it is on screen. */
export function WkPerfPanel({ store }: { readonly store: WkPerfStore }) {
  const live = useSyncExternalStore(store.detail.subscribe, store.detail.getSnapshot);
  useEffect(() => store.watch(), [store]);

  return (
    <Stack gap={4} data-wkperf-part="panel">
      <TraceSection store={store} live={live} />
      {live === undefined ? null : (
        <>
          <Section title="Clients" rows={live.clients.map((client) => clientRow(live, client))} />
          <Section
            title="Captures"
            rows={live.captures.map((capture) => captureRow(live, capture))}
          />
          {live.processes.length === 0 ? null : (
            <SectionCard title="Processes" level={3} count={live.processes.length} pad>
              <KeyValue rows={live.processes.map(processRow)} labelWidth={96} />
            </SectionCard>
          )}
        </>
      )}
    </Stack>
  );
}
