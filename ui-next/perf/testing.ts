import type { WkPerfStatus } from './status';

// What the profiling indicator's tests share: what the host's boot script tells a page, and a status as the host sends it.

export const bootStatus: WkPerfStatus = {
  trace: '/private/wkperf/trace.ndjson',
  listener: 'http://127.0.0.1:50321',
  inspector: false,
};

/** A status payload as the host sends it (`internal/wkperf/live.go`), with whatever the test changes. */
export function statusPayload(
  changes: Readonly<Record<string, unknown>> = {},
): Record<string, unknown> {
  return {
    seq: 1,
    uptimeMs: 61_000,
    trace: {
      bytes: 2048,
      events: 40,
      marks: 9,
      dropped: 0,
      rejected: 0,
      failed: false,
      rate: [1, 2, 3],
    },
    clients: [],
    captures: [],
    processes: [],
    ...changes,
  };
}
