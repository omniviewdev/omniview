// What a log session says of its sources as a whole: the visual keys of a source, and why nothing streams (`openSignalLogs`, src/signals/logs.ts).

import type { CancellablePromise } from '@wailsio/runtime';
import type {
  LogSessionSource,
  LogSessionRetrying,
  LogSessionSourceState,
  LogSessionStalled,
  LogSessionSummary,
  LogSourceVisual,
  LogSourceVisualInput,
} from './logTypes';

/** A source that holds a slot or is about to: it is opening, streaming, or reconnecting. */
export const isOpening = (state: LogSessionSourceState): boolean =>
  state === 'connecting' || state === 'streaming' || state === 'reconnecting';

/** Whether two sets of labels hold the same values. */
export function sameLabels(
  a: Readonly<Record<string, string>>,
  b: Readonly<Record<string, string>>,
): boolean {
  if (a === b) {
    return true;
  }
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length && keys.every((key) => a[key] === b[key]);
}

/** What a call of the catalog is told of its session once it is closed. */
const closedError = (): Error => new Error('The log session is closed.');

/**
 * Makes a call of a session's catalog once the session is open, and reads its answer: it fails with the failure of the call that opened the session, and with "The log session is closed." once the session is closed, and a call that takes a signal is cancelled when
 * the signal aborts and rejects with the signal's reason. One listener on the signal serves the wait and the call, and is removed when either ends. An answer that comes once the session is closed is not read. `calls` holds the calls that run, for the session to
 * cancel.
 */
export function createGuard(
  ready: Promise<void>,
  isClosed: () => boolean,
  calls: Set<CancellablePromise<unknown>>,
) {
  return <Answer, Read>(
    signal: AbortSignal | undefined,
    call: () => CancellablePromise<Answer>,
    read: (answer: Answer) => Read,
  ): Promise<Read> =>
    new Promise<Read>((resolve, reject) => {
      if (signal?.aborted === true) {
        reject(signal.reason);
        return;
      }
      let running: CancellablePromise<Answer> | undefined;
      const abort = (): void => {
        reject(signal?.reason);
        if (running !== undefined) {
          void Promise.resolve(running.cancel()).catch(() => undefined);
        }
      };
      signal?.addEventListener('abort', abort, { once: true });
      void (async () => {
        try {
          await ready;
          if (signal?.aborted === true) {
            return;
          }
          if (isClosed()) {
            throw closedError();
          }
          running = call();
          calls.add(running);
          const answer = await running;
          if (isClosed()) {
            throw closedError();
          }
          resolve(read(answer));
        } catch (error) {
          reject(isClosed() ? closedError() : error);
        } finally {
          signal?.removeEventListener('abort', abort);
          if (running !== undefined) {
            calls.delete(running);
          }
        }
      })();
    });
}

/** The visual keys of sources, asked of the caller once per source the session lists and again only when its labels change: a source keeps its object, and a row of the catalog for it gets the same one. */
export function createVisuals(
  sourceVisual: ((source: LogSourceVisualInput) => LogSourceVisual | undefined) | undefined,
): {
  /** The keys of a listed source. */
  readonly of: (source: LogSourceVisualInput) => LogSourceVisual | undefined;
  /** The keys of a source that is not listed, asked anew: nothing of it is kept. */
  readonly describe: (source: LogSourceVisualInput) => LogSourceVisual | undefined;
  readonly forget: (id: string) => void;
} {
  const visuals = new Map<
    string,
    {
      readonly labels: Readonly<Record<string, string>>;
      readonly visual: LogSourceVisual | undefined;
    }
  >();
  const describe = (source: LogSourceVisualInput): LogSourceVisual | undefined => {
    try {
      return sourceVisual?.({ id: source.id, label: source.label, labels: source.labels });
    } catch (error) {
      console.error('A log source visual failed:', error);
      return undefined;
    }
  };
  return {
    of: (source) => {
      if (sourceVisual === undefined) {
        return undefined;
      }

      const held = visuals.get(source.id);
      if (
        held !== undefined &&
        (held.labels === source.labels || sameLabels(held.labels, source.labels))
      ) {
        return held.visual;
      }

      const visual = describe(source);
      visuals.set(source.id, { labels: source.labels, visual });
      return visual;
    },
    describe,
    forget: (id) => {
      visuals.delete(id);
    },
  };
}

/**
 * Why nothing streams while the session stays open: no source holds a slot, at least one selected source failed, and none waits or is not openable yet. The listing says it at once and the counts the plugin gave say what the listing does not (a catalog that is
 * larger than what it lists): either says that a source holds a slot, or waits, or is not openable, and the larger count of the sources that failed is the count. It names the class the plugin gave (the failure that holds promotions back) or else the class the first
 * failed source gave, and the words of that source. The same object stands for the same reason (`previous`).
 */
export function stalledOf(
  sources: Iterable<Pick<LogSessionSource, 'selected' | 'state' | 'code' | 'message'>>,
  summary: LogSessionSummary | undefined,
  previous: LogSessionStalled | undefined,
): LogSessionStalled | undefined {
  let holding = 0;
  let waiting = 0;
  let pending = 0;
  let listedFailed = 0;
  let first: Pick<LogSessionSource, 'code' | 'message'> | undefined;
  for (const source of sources) {
    if (!source.selected) {
      continue;
    }
    if (isOpening(source.state)) {
      holding++;
    } else if (source.state === 'waiting') {
      waiting++;
    } else if (source.state === 'pending') {
      pending++;
    } else if (source.state === 'failed') {
      listedFailed++;
      first ??= source;
    }
  }
  const failed = Math.max(listedFailed, summary?.failed ?? 0);
  if (
    failed === 0 ||
    holding > 0 ||
    waiting > 0 ||
    pending > 0 ||
    (summary?.streaming ?? 0) > 0 ||
    (summary?.waiting ?? 0) > 0 ||
    (summary?.pending ?? 0) > 0
  ) {
    return undefined;
  }
  const failureClass =
    summary?.failureClass !== undefined && summary.failureClass !== ''
      ? summary.failureClass
      : first?.code;
  const message =
    first?.message ?? (failed === 1 ? 'The log source failed.' : 'The log sources failed.');
  return previous !== undefined &&
    previous.failureClass === failureClass &&
    previous.failed === failed &&
    previous.message === message
    ? previous
    : { failureClass, failed, message };
}

/** A failure that may pass, in words: the class is the plugin's, and its own words for it are the plugin's author's and not a reader's. */
function passingFailure(failureClass: string): string {
  switch (failureClass.toLowerCase()) {
    case 'unavailable':
      return 'The source could not be reached';
    case 'deadline':
    case 'timeout':
      return 'The source did not answer in time';
    case 'connection_error':
      return 'The machine that holds the log does not answer';
    case 'certificate_error':
      return 'The certificate of the machine that holds the log was refused';
    case 'not_found':
      return 'What the log is read from was not found';
    case 'too_large':
      return 'The answer was too large';
    default:
      return 'The log could not be read';
  }
}

/**
 * See `LogSessionRetrying`. The counts name the class only while every source that holds a slot waits to be opened again, and name none while one of them is being opened: what was said holds through that attempt, and until a source streams or
 * none is left to try. The same object stands for the same class (`previous`).
 */
export function retryingOf(
  sources: Iterable<Pick<LogSessionSource, 'selected' | 'state'>>,
  summary: LogSessionSummary | undefined,
  previous: LogSessionRetrying | undefined,
): LogSessionRetrying | undefined {
  let connecting = false;
  let reconnecting = false;
  for (const source of sources) {
    if (!source.selected) {
      continue;
    }
    if (source.state === 'streaming') {
      return undefined;
    }
    connecting ||= source.state === 'connecting';
    reconnecting ||= source.state === 'reconnecting';
  }
  const failureClass = reconnecting && !connecting ? summary?.failureClass : undefined;
  if (failureClass === undefined || failureClass === '') {
    return connecting || reconnecting ? previous : undefined;
  }
  return previous?.failureClass === failureClass
    ? previous
    : { failureClass, message: passingFailure(failureClass) };
}
