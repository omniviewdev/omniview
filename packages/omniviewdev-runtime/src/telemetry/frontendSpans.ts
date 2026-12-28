import { isCancelledError, parseAppError } from '../errors/parseAppError';
import {
  frontendSpanSchema,
  sanitizeFrontendAttributes,
  type FrontendSpanAttributes,
  type FrontendSpanName,
} from './frontendSpanSchema';
import { frontendRecorder, type ViewTrace } from './recorder';

type RecordSpan = (
  name: FrontendSpanName,
  attrs: FrontendSpanAttributes,
  startMs: number,
  endMs: number,
  failed: boolean,
) => void;
export type FrontendSpanRecorder = RecordSpan & {
  /** The host owns trace identities, sampling, consent and propagation to Wails. */
  beginSourceView?: (pluginId: string, resourceType: string) => ViewTrace | undefined;
};
export type ErrorClass =
  (typeof frontendSpanSchema)['frontend.resource.call']['error_class']['values'][number];

/** What a refused change to the sealed recorder was: it cleared the recorder, or put another in its place. */
export type FrontendRecorderAttempt = 'replace' | 'clear';
let sealed = false;
let onViolation: ((attempt: FrontendRecorderAttempt) => void) | undefined;

/** Reports an attempt to change the recorder to the host's hook, which counts it. A hook that throws never reaches the caller. */
function reportFrontendRecorderAttempt(attempt: FrontendRecorderAttempt): void {
  try {
    onViolation?.(attempt);
  } catch {
    /* Telemetry must not alter the caller. */
  }
}

/** The host installs its recorder once, before any plugin runs. After `sealFrontendSpanRecorder` a call changes nothing and is reported. */
export function setFrontendSpanRecorder(value: FrontendSpanRecorder | null): void {
  if (sealed) {
    reportFrontendRecorderAttempt(value === null ? 'clear' : 'replace');
    return;
  }

  frontendRecorder.current = value;
}

/** Host only. Freezes the recorder as it is now, and sets the hook told of each later attempt to change it. Only the first call counts: a later one changes nothing, not even the hook. */
export function sealFrontendSpanRecorder(
  onAttempt?: (attempt: FrontendRecorderAttempt) => void,
): void {
  if (sealed) {
    return;
  }

  sealed = true;
  onViolation = onAttempt;
}

export function recordFrontendSpan(
  name: FrontendSpanName,
  attrs: FrontendSpanAttributes,
  startMs: number,
  endMs: number,
  failed: boolean,
): void {
  try {
    frontendRecorder.current?.(
      name,
      sanitizeFrontendAttributes(name, attrs),
      startMs,
      endMs,
      failed,
    );
  } catch {
    /* Telemetry must not alter the operation. */
  }
}

export function classifyFrontendError(error: unknown): ErrorClass {
  if (isCancelledError(error)) return 'canceled';
  const code = parseAppError(error).code;
  const allowed: readonly string[] =
    frontendSpanSchema['frontend.resource.call'].error_class.values;
  return code && allowed.includes(code) ? (code as ErrorClass) : 'other';
}

export function observeFrontendOperation<P extends PromiseLike<unknown>>(
  name: FrontendSpanName,
  attrs: FrontendSpanAttributes,
  promise: P,
): P {
  const start = Date.now();
  promise.then(
    () => {
      recordFrontendSpan(name, { ...attrs, outcome: 'success' }, start, Date.now(), false);
    },
    (error: unknown) => {
      let errorClass: ErrorClass = 'other';
      try {
        errorClass = classifyFrontendError(error);
      } catch {
        /* Classification must not alter the operation. */
      }
      recordFrontendSpan(
        name,
        {
          ...attrs,
          outcome: errorClass === 'canceled' ? 'canceled' : 'failure',
          error_class: errorClass,
        },
        start,
        Date.now(),
        errorClass !== 'canceled',
      );
    },
  );
  return promise;
}
