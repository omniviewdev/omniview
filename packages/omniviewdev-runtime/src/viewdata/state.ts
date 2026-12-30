import { classOf, type FailureClass } from '../errors/failureClass';
import type { AppError } from '../errors/types';
import { NOT_OFFERED } from './failure';

/**
 * The one state that every binding reports, and the two words of the page contract that it maps onto.
 *
 * The host tells a binding's state with each event that carries a status, in the words below (`viewdata.DataState`). A page reads this value and never an owner's words. The words are written here as
 * text, so that a plugin compares them without importing the generated enums.
 */

/** Where a binding is in answering its reader. `idle` means no upstream runs for it: it is not opened yet, or it was closed. A ready binding with no rows is an empty result, and never looks like a failed one. */
export type DataPhase =
  | 'idle'
  | 'loading'
  | 'ready'
  | 'failed'
  | 'denied'
  | 'unavailable'
  | 'not-found'
  | 'replaced';
/** How the data stands to its owner: kept current, the last that the owner confirmed, or not kept while the panel is hidden. */
export type DataFreshness = 'live' | 'stale' | 'paused';
/** Whether the data is all of what the binding names. `unknown` is never a healthy answer: the data may be incomplete, and nothing says so. */
export type DataCoverage = 'complete' | 'partial' | 'unknown';
/** Which bound cut the data short. */
export type DataTruncation = 'limit' | 'budget' | 'reach' | 'time';

/** What one binding reports to the reader that holds it. */
export interface DataState {
  readonly phase: DataPhase;
  readonly freshness: DataFreshness;
  readonly coverage: DataCoverage;
  /** Left out when no bound cut the data short. */
  readonly truncated?: DataTruncation;
  /** When the owner last confirmed the data (RFC 3339). Left out when the owner never has. */
  readonly asOf?: string;
  /**
   * How much of the answer that `asOf` dates there was when the owner confirmed it, told where `coverage` no longer says it: by a state that holds the answer over while it is read again, cannot be
   * reached or is hidden. `complete` or `partial` (also of an answer that a bound cut short, which `truncated` no longer says); left out where that was not known. It says nothing of what the answer would hold if it were read now.
   */
  readonly heldCoverage?: DataCoverage;
  /** The owner that answers the binding and the key of its upstream, for a provenance line: the key names the audience and a digest, and nothing of the binding. */
  readonly source: { readonly owner: string; readonly key: string };
  /** The code and the host's own sentence of a failure. Text that a plugin wrote never reaches a page through it. */
  readonly error?: {
    readonly code: string;
    /** What the failure asks of the reader. */
    readonly class: FailureClass;
    readonly message: string;
    /** Host-defined diagnostic category, never upstream error text. */
    readonly reason?: string;
    /** Trace for this failed attempt, when tracing was available. */
    readonly traceId?: string;
  };
}

const NONE = Object.freeze({ owner: 'sessions', key: '' });

/**
 * A state that the runtime says in its own words, where the host's last word is not the current one: nothing is kept current and nothing is known of the coverage. `held` is the last state the host told: its owner and
 * key stay, and so does the time it last confirmed the data with how much of it there then was, except for a denial, which tells nothing of what it withheld. What the host said before (a bound that cut the data
 * short, a failure) is not said again.
 */
export function ownState(
  phase: DataPhase,
  held?: DataState,
  error?: DataState['error'],
): DataState {
  const dated = phase === 'denied' || held?.asOf === undefined ? undefined : held;
  // A bound that cut an answer short is not said again, so what was held of such an answer was a part, whatever its owner had read.
  const heldCoverage =
    dated?.coverage === 'unknown'
      ? dated.heldCoverage
      : dated?.truncated
        ? 'partial'
        : dated?.coverage;
  return {
    phase,
    freshness: 'stale',
    coverage: 'unknown',
    ...(dated ? { asOf: dated.asOf! } : {}),
    ...(heldCoverage && heldCoverage !== 'unknown' ? { heldCoverage } : {}),
    source: held?.source ?? NONE,
    ...(error ? { error } : {}),
  };
}

/** Whether the host says that it withholds an answer (it was refused, the object is gone or another has its address, or the read failed): what an event of that state carries is no delivery of data. */
export const withdraws = (state: DataState | undefined): boolean =>
  state !== undefined &&
  (state.phase === 'denied' ||
    state.phase === 'not-found' ||
    state.phase === 'replaced' ||
    state.phase === 'failed' ||
    state.phase === 'unavailable');

/** The state of a binding before the host has said anything of it: the first answer is on its way. */
export const loadingState: DataState = Object.freeze(ownState('loading'));
/** The state of a binding that no upstream runs for: it names nothing yet, its connection is not ready, or its view was closed. */
export const idleState: DataState = Object.freeze(ownState('idle'));

const UNREAD = 'This data could not be read.';

/** The phase of a failure, by its class, as the host tells it (`viewdata.failureOfCode`). */
const phaseOf = (kind: FailureClass): DataPhase =>
  kind === 'denied' ? 'denied' : kind === 'offline' ? 'unavailable' : 'failed';

/**
 * The state of a binding that failed where the runtime saw it, before or beside anything the host said: an open that was refused, or a view whose events could not be kept in order. It says what the host says for the same
 * codes: a denial, an owner that cannot be reached, or a failure, with the runtime's own sentence and never the text that came with the error (that may be a plugin's). The host's refusal of a binding is the exception:
 * it names the field that it refuses and never repeats a value, so `refusal` is told as the host wrote it.
 */
export function failedState(
  code = 'INTERNAL',
  held?: DataState,
  refusal?: string,
  kind = classOf(code),
): DataState {
  const phase = phaseOf(kind);
  const message =
    refusal && /^(INVALID_REQUEST|UNSUPPORTED)$/.test(code)
      ? refusal
      : phase === 'denied'
        ? 'Access to this data was refused.'
        : phase === 'unavailable'
          ? 'This data cannot be reached right now.'
          : UNREAD;
  return ownState(phase, held, { code, class: kind, message });
}

/** The state of a binding whose open the host refused: the denial that the refusal is, if it is one, or the problem. */
export const refusedState = (
  problem: AppError,
  denial?: { readonly cause: AppError; readonly notLent?: boolean; readonly notOffered?: boolean },
): DataState => {
  // What the plugin has not been lent keeps the host's code, which is also the code of a lending that the host ends.
  const state = failedState(
    denial?.notLent ? 'GRANT_DENIED' : (denial?.cause.code ?? problem.code),
    loadingState,
    problem.detail,
    denial ? 'denied' : problem.class,
  );
  // The host's sentence for the limit on lent reads is known by its whole text, so that no other text of an error is told.
  const reason = denial?.notLent
    ? 'not_lent'
    : problem.code === 'OWNER_UNAVAILABLE'
      ? 'not_running'
      : problem.detail === REASONS.get('read_limit') && 'read_limit';
  // What the owner does not offer is said apart from what this plugin was not given: both are not shared.
  return reason
    ? {
        ...state,
        error: {
          ...state.error!,
          reason,
          message: denial?.notOffered ? NOT_OFFERED : REASONS.get(reason)!,
        },
      }
    : state;
};

// Never interpolate a backend code, reason or message into a page.
const REASONS: ReadonlyMap<string, string> = new Map([
  ['not_connected', 'The connection is offline. Reconnect to load this data.'],
  ['observation_timeout', 'The request timed out. Check the connection and try again.'],
  ['read_timeout', 'The request timed out. Check the connection and try again.'],
  ['not_lent', 'This is not shared with this plugin.'],
  ['not_running', 'The plugin that serves this is not running.'],
  ['read_limit', 'This plugin has 16 reads open here, the most it may.'],
]);
const SENTENCES: ReadonlyMap<string, string> = new Map([
  ['UNAUTHORIZED', 'Sign in again, then reconnect to load this data.'],
  [
    'sourceViewSyncFailed',
    'The source could not finish syncing. Retry to load a fresh copy of the data.',
  ],
  ['TIMEOUT', 'The request timed out. Check the connection and try again.'],
  [
    'CERTIFICATE_ERROR',
    'The server certificate could not be verified. Check the certificate and connection settings.',
  ],
  ['CONNECTION_NOT_STARTED', 'The connection is offline. Reconnect to load this data.'],
  ['NOT_FOUND', 'The source was not found. Check the selected connection and scope.'],
  [
    'UNSUPPORTED',
    'This request is not supported. Check the plugin version and available resources.',
  ],
  [
    'PROVIDER_ERROR',
    'The provider could not read this data. Check the plugin status and try again.',
  ],
  ...['CANCELLED', 'CANCELED', 'canceled'].map(
    (code) => [code, 'The request was canceled. Retry to load this data.'] as const,
  ),
  ['RESOURCE_LIMIT', 'This is more data than one request may read. Choose a smaller scope.'],
]);
const CLASS_SENTENCES: Readonly<Record<FailureClass, string>> = {
  denied: 'Access was denied. Ask an administrator for read permission.',
  offline: 'The source is unavailable. Check the connection and try again.',
  retrying: 'The data changed while it was read. Retry to load a fresh copy.',
  busy: 'Omniview is busy with other requests. Retry in a moment.',
  invalid: 'The source rejected the request. Check the selected scope and filters.',
  internal: UNREAD,
};

/** What a page tells the person: the sentence of the reason or of the code where one says more, and that of the class otherwise. Only `invalid` asks to change what was asked. */
function guidance({ phase, error }: DataState): string {
  if (!error) return phase === 'denied' ? CLASS_SENTENCES.denied : UNREAD;
  return (
    REASONS.get(error.reason ?? '') ??
    (error.class === 'busy'
      ? CLASS_SENTENCES.busy
      : (SENTENCES.get(error.code) ?? CLASS_SENTENCES[phase === 'denied' ? 'denied' : error.class]))
  );
}

function failureDetails(state: DataState) {
  const traceId = state.error?.traceId;
  return { message: guidance(state), ...(traceId && { traceId }) };
}

/** What the page contract of a list says of its source (`ListSourceState`). */
export type BindingListState =
  | { readonly kind: 'loading' }
  | { readonly kind: 'ready' }
  | {
      readonly kind: 'failed';
      readonly traceId?: string;
      readonly message?: string | undefined;
      readonly retry?: (() => void) | undefined;
    };

/** What the page contract of a detail page says of its object (`DetailState`). */
export type BindingDetailState =
  | { readonly kind: 'loading' }
  | { readonly kind: 'ready' }
  | {
      readonly kind: 'not-found';
      readonly title?: string | undefined;
      readonly message?: string | undefined;
    }
  | { readonly kind: 'denied'; readonly traceId?: string; readonly message?: string | undefined }
  | {
      readonly kind: 'failed';
      readonly traceId?: string;
      readonly message?: string | undefined;
      readonly retry?: (() => void) | undefined;
    };

/**
 * The state of a list's source, as the page contract words it, for the state of a binding. `idle` and `loading` are `loading`; `ready` is `ready`, whatever the freshness (the rows that there are are on screen, and the
 * list's own `complete` says whether they are all of it: only `coverage` `complete` says that, and `partial` and `unknown` never do). A denial and every failure are `failed` with safe recovery guidance; a binding of a list has no
 * object to lose, so `not-found` and `replaced` are failures there too. `retry` is given to a failure that asking again can help, and not to a denial.
 */
export function listSourceStateOf(state: DataState, retry?: () => void): BindingListState {
  const { phase } = state;
  if (phase === 'ready') return { kind: 'ready' };
  if (phase === 'idle' || phase === 'loading') return { kind: 'loading' };
  return {
    kind: 'failed',
    ...failureDetails(state),
    ...(phase !== 'denied' && retry && { retry }),
  };
}

/**
 * The state of a detail page's object, as the page contract words it, for the state of a binding. `idle` and `loading` are `loading`; `ready` is `ready`; `not-found` is `not-found`, and so is `replaced` (the address
 * exists, but another object has it: the one the page names is gone). A denial is `denied`, and `failed` and `unavailable` are `failed` with safe recovery guidance. `retry` is given to a failure that asking again can help,
 * and not to the others.
 */
export function detailStateOf(state: DataState, retry?: () => void): BindingDetailState {
  const { phase } = state;
  if (phase === 'ready') return { kind: 'ready' };
  if (phase === 'idle' || phase === 'loading') return { kind: 'loading' };
  if (phase === 'not-found') return { kind: 'not-found' };
  if (phase === 'replaced')
    return { kind: 'not-found', message: 'Another object has taken its place.' };
  return phase === 'denied'
    ? { kind: 'denied', ...failureDetails(state) }
    : { kind: 'failed', ...failureDetails(state), ...(retry && { retry }) };
}
