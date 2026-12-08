import { Icon, IconButton, KeyValue, ListRows, MiddleEllipsis, ProgressBar, SectionCard, Sparkline, Stack, Status, Text, type IconName, type KeyValueRow, type ListRow } from '@omniviewdev/kit';
import { useEffect, useState, useSyncExternalStore } from 'react';
import type { WkPerfStore } from './store';
import { CAPTURE_NAMES, clientName, formatBytes, formatClock, formatCount, latest, processName, type WkPerfCapture, type WkPerfCaptureKind, type WkPerfClient, type WkPerfLive, type WkPerfProcess, type WkPerfProcessRole } from './status';

// The detail of the profiling indicator: what the host's recorder holds, who is attached, what is being captured and what the host's processes cost. Facts and numbers under short names, composed from the kit's parts and nothing else.

const CAPTURE_GLYPHS: Readonly<Record<WkPerfCaptureKind, IconName>> = { cpu: 'cpu', trace: 'waypoints', webkit: 'globe' };
const PROCESS_GLYPHS: Readonly<Record<WkPerfProcessRole, IconName>> = { host: 'server', plugin: 'puzzle', webcontent: 'globe', gpu: 'gauge' };

/** The loopback address of the listener, without its scheme: what a profiler is pointed at. */
const addressOf = (listener: string) => listener.replace(/^https?:\/\//, '');

const MIB = 1024 * 1024;

/** How long ago a status says something started: both are times on the recorder's own clock. */
const since = (live: WkPerfLive, startMs: number) => formatClock(live.uptimeMs - startMs);

function traceRows(trace: string, listener: string, live: WkPerfLive | undefined): readonly KeyValueRow[] {
  const rows: KeyValueRow[] = [{ label: 'File', value: <MiddleEllipsis tail={24}>{trace}</MiddleEllipsis>, mono: true }];
  if (listener !== '') {
    rows.push({ label: 'Listener', value: addressOf(listener), mono: true });
  }

  if (live === undefined) {
    return rows;
  }

  const rate = latest(live.trace.rate);
  rows.push(
    { label: 'Size', value: formatBytes(live.trace.bytes) },
    {
      label: 'Events',
      value: (
        <Stack direction="row" gap={8} align="center">
          <Sparkline label={`Events per second, ${rate === undefined ? 'none yet' : formatCount(rate)}`} values={live.trace.rate} />
          <Text>{formatCount(live.trace.events)}</Text>
          {rate === undefined ? null : <Text tone="muted">{`${formatCount(rate)}/s`}</Text>}
        </Stack>
      ),
    },
    { label: 'Marks', value: formatCount(live.trace.marks) },
  );
  if (live.trace.dropped > 0) {
    rows.push({ label: 'Dropped', value: <Status role="attention">{formatCount(live.trace.dropped)}</Status> });
  }

  if (live.trace.rejected > 0) {
    rows.push({ label: 'Rejected', value: <Status role="attention">{formatCount(live.trace.rejected)}</Status> });
  }

  if (live.trace.failed) {
    rows.push({ label: 'Write', value: <Status role="error">Failed</Status> });
  }

  return rows;
}

function TraceSection({ store, live }: { readonly store: WkPerfStore; readonly live: WkPerfLive | undefined }) {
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
  return { id: `${client.kind}:${client.agent}`, title: clientName(client), meta: since(live, client.sinceMs) };
}

function captureRow(live: WkPerfLive, capture: WkPerfCapture): ListRow {
  const name = CAPTURE_NAMES[capture.kind];
  const elapsed = Math.max(0, live.uptimeMs - capture.startMs);
  return {
    id: `${capture.kind}:${String(capture.startMs)}`,
    icon: <Icon name={CAPTURE_GLYPHS[capture.kind]} />,
    title: name,
    meta: capture.durationMs > 0 ? `${formatClock(elapsed)} / ${formatClock(capture.durationMs)}` : formatClock(elapsed),
    // The length that was asked for is a bar; a capture that runs until its client stops it has none.
    detail: capture.durationMs > 0 ? <ProgressBar label={`${name} capture`} value={(elapsed / capture.durationMs) * 100} valueText={`${formatClock(elapsed)} of ${formatClock(capture.durationMs)}`} /> : undefined,
  };
}

function processRow(process: WkPerfProcess): ListRow {
  const name = processName(process);
  const cpu = latest(process.cpu);
  const rss = latest(process.rss);
  return {
    id: process.key,
    icon: <Icon name={PROCESS_GLYPHS[process.role]} />,
    title: name,
    meta: (
      <Stack direction="row" gap={8} align="center">
        <Sparkline label={`${name} CPU, ${cpu === undefined ? 'none yet' : `${formatCount(cpu)}%`}`} values={process.cpu} max={100} />
        <Text tone="muted">{cpu === undefined ? '' : `${formatCount(cpu)}%`}</Text>
        <Sparkline label={`${name} memory, ${rss === undefined ? 'none yet' : formatBytes(rss * MIB)}`} values={process.rss} scale="fit" tone="info" />
        <Text tone="muted">{rss === undefined ? '' : formatBytes(rss * MIB)}</Text>
      </Stack>
    ),
  };
}

/** A section of the detail: its title and the count of what it lists, and the list when there is anything in it. A section with nothing in it is its heading and a zero. */
function Section({ title, rows }: { readonly title: string; readonly rows: readonly ListRow[] }) {
  return (
    <SectionCard title={title} level={3} meta={String(rows.length)}>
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
          <Section title="Captures" rows={live.captures.map((capture) => captureRow(live, capture))} />
          {live.processes.length === 0 ? null : <Section title="Processes" rows={live.processes.map(processRow)} />}
        </>
      )}
    </Stack>
  );
}
