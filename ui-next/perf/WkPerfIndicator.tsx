import { Status, tip, type StatusRole } from '@omniviewdev/kit';

// The window's sign that it is a profiling build (docs/development-wkperf.md), for the status bar's slot of host items. Host only, and only in the profiling build: `wkperfStatusItem` (wkperf.tsx) is
// what puts it in the bar.

/** What the host's boot script tells the page of its recorder (`internal/wkperf/boot.js`): never the token that opens the profiling listener. */
export type WkPerfStatus = {
  /** The NDJSON file the host writes its trace to. */
  readonly trace: string;
  /** The loopback origin of the profiling listener, or empty when the host launched with no `OMNIVIEW_WKPERF_READY`. */
  readonly listener: string;
  /** Whether the native Inspector was asked for at launch: a privileged channel into the page, which a person looking at this window should know is on. */
  readonly inspector: boolean;
};

type Face = { readonly role: Extract<StatusRole, 'running' | 'stopped'>; readonly word: string; readonly tip: string };

/**
 * What the indicator says. A recorder in the host is `running`; a profiling build launched with no controls has none (the overhead control of docs/development-wkperf.md) and says so, so that the
 * two are not mistaken for each other. The tip carries the facts: where the trace goes, where the listener is, whether the Inspector was asked for.
 */
export function describeWkPerf(status: WkPerfStatus | undefined): Face {
  if (status === undefined) {
    return { role: 'stopped', word: 'Profiling off', tip: 'WKPerf profiling build\nNothing is recorded: the host was launched with no OMNIVIEW_WKPERF_TRACE.' };
  }

  const lines = ['WKPerf profiling is on', `Trace: ${status.trace}`, status.listener === '' ? 'Listener: none' : `Listener: ${status.listener}`];
  if (status.inspector) {
    lines.push('Native Inspector: requested');
  }

  return { role: 'running', word: 'Profiling', tip: lines.join('\n') };
}

/** The state of the host's profiling, as one status in the bar: its glyph and word, and the facts in its tip. */
export function WkPerfIndicator({ status }: { readonly status: WkPerfStatus | undefined }) {
  const face = describeWkPerf(status);
  return (
    <Status role={face.role} {...tip(face.tip)} data-wkperf-part="indicator">
      {face.word}
    </Status>
  );
}
