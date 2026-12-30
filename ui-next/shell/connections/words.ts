import { ErrorTypes, parseAppError, type AppError } from '@omniviewdev/runtime/ui/v2';
import { connectionSentence } from '../../../packages/omniviewdev-runtime/src/connection/connectionSentence';
import { nameText } from './connectionName';
import { labelOf } from './labels';
import type {
  ConnectOutcome,
  ConnectionBusy,
  ConnectionState,
  HostConnection,
  StateFace,
} from './types';

// The words of a connection (HM1): what each state is called, which of the host's answers is which state, and the one line a person may be shown about a failure. The host says what happened in its own
// vocabulary (a readiness word, an `apperror` envelope, a status code) and a plugin adds text of its own; this is the one place that turns both into what the window draws. Framework-free, like `published.ts`.
//
// The class of a failure is read from the host's envelope (`parseAppError`, the runtime's one parser: decision R13) and never from the text a plugin wrote. The text is shown only when it is one plain
// sentence (`safeReason`): anything that looks like a stack, a payload or a page of output gives way to a sentence of the host's own.

/** What is said of a connection that moved where its name is not said. `reaches` is the host's word for what it reaches (`HostConnection.reaches`). */
export const movedElsewhere = (reaches = 'cluster'): string =>
  `This connection now points at another ${reaches}.`;

/** The states a start can fail into: what the person can do about it (sign in, ask for access, trust the server's certificate, wait for the server), or nothing in particular (`failed`). */
export type FailedState = Extract<ConnectOutcome, { readonly status: 'failed' }>['state'];

/** A failure as the window says it: its class and one line that is safe to show. */
export type Failure = { readonly state: FailedState; readonly reason: string };

/** What the host's readiness says of a connection: the state and, for a failure the host classified, its line and its code. */
export type Readiness = {
  readonly state: ConnectionState;
  readonly reason: string | undefined;
  readonly code?: string | undefined;
};

/** The word and the role of each state, one word for each state so that two states are never told apart by a glyph alone. The words are the design mock's. */
const FACES: Readonly<Record<ConnectionState, StateFace>> = {
  connected: { role: 'healthy', word: 'Connected' },
  connecting: { role: 'progress', word: 'Connecting…' },
  disconnected: { role: 'stopped', word: 'Disconnected' },
  unauthorized: { role: 'attention', word: 'Needs sign-in' },
  forbidden: { role: 'error', word: 'Access denied' },
  certificate: { role: 'error', word: 'Certificate problem' },
  unreachable: { role: 'error', word: 'Not responding' },
  failed: { role: 'error', word: 'Connection failed' },
};

/** The word and the role of a connected connection whose login is not done yet. */
export const LOGGING_IN: StateFace = { role: 'progress', word: 'Logging in' };
/** Of one whose last check waited for something else. */
export const CONNECTING: StateFace = { role: 'progress', word: 'Connecting' };

/** The code of a start that gave up while its login program still runs. */
const LOGIN_RUNS = 'CONFLICT';

/** What the button about the login of a connection says: sign in where it was refused, start over where it is not done, also after a start that gave up waiting for it. Undefined: it needs nothing. */
export function loginActOf({
  state,
  loggingIn,
  code,
}: Pick<HostConnection, 'state' | 'loggingIn' | 'code'>): 'Sign in' | 'Start over' | undefined {
  return loggingIn === true || (state === 'failed' && code === LOGIN_RUNS)
    ? 'Start over'
    : state === 'unauthorized'
      ? 'Sign in'
      : undefined;
}

/**
 * The one rule of where a disconnect is offered: whatever runs, also where it failed. A connection that failed runs where the host lost it after its start (`since`), where its plugin did not say how it stands and no person disconnected it, and where its login program
 * goes on. A start that failed left nothing to disconnect, and one under way is cancelled instead. None is offered while a verb holds the connection.
 */
export const canDisconnect = ({
  state,
  busy,
  since,
  unanswered,
  held,
  code,
}: Pick<HostConnection, 'state' | 'busy' | 'since' | 'unanswered' | 'held' | 'code'>): boolean =>
  busy === undefined &&
  state !== 'connecting' &&
  (state === 'connected' ||
    since !== undefined ||
    (unanswered === true && held !== true) ||
    (state === 'failed' && code === LOGIN_RUNS));

/** What a person is told when the host gave no line that is safe to show, by the class of the failure. */
const REASONS: Readonly<Record<FailedState, string>> = {
  unauthorized: 'The connection needs you to sign in.',
  forbidden: 'You do not have access to this connection.',
  certificate: 'The certificate of the server could not be verified.',
  unreachable: 'The server did not answer.',
  failed: 'The connection did not start.',
};

/** What a connection is called when its plugin gave it no name. Never its key: a key is the plugin's id for it and is not for reading. */
const UNNAMED = 'Unnamed connection';

/** The longest line shown as the reason of a failure. */
const REASON_LIMIT = 200;

/**
 * A line break (a text that has one is a page of output, not a line), the word a Go crash dump starts with, or a stack frame like `at start (file.js:10:5)`. The same rules as the runtime's
 * `safeMessage` (`connectionReadiness.ts`, which is not exported), with the Unicode line separators counted as line breaks.
 */
const NOT_A_LINE = /[\r\n\u2028\u2029]|\bgoroutine\b|\bat\s+\S+\s+\(.*:\d+:\d+\)/;

/** The word and the role a connection is drawn with: of its state, unless something is laid over it (`HostConnection.face`). */
export function faceOf({ state, face }: Pick<HostConnection, 'state' | 'face'>): StateFace {
  return face ?? FACES[state];
}

/**
 * The one line a person may be shown about a failure: `text` trimmed, when it is a single plain line of at most 200 characters; else `fallback`. A text with a line break, a stack frame, the word `goroutine`,
 * one that starts like a payload (`{` or `[`), a blank one and one that is longer is never shown.
 */
export function plainLine(text: string | undefined, fallback: string): string {
  const line = typeof text === 'string' ? text.trim() : '';
  if (
    line === '' ||
    line.length > REASON_LIMIT ||
    line.startsWith('{') ||
    line.startsWith('[') ||
    NOT_A_LINE.test(line)
  ) {
    return fallback;
  }

  return line;
}

/** `plainLine` of a failure of a connection, in a connection's own words where the host's sentence is of any operation. Of nothing else: a port forward has words of its own. */
export function safeReason(text: string | undefined, fallback: string): string {
  // The host can send what is no text.
  return plainLine(typeof text === 'string' ? connectionSentence(text) : undefined, fallback);
}

/**
 * The class of a failure by what the host's envelope says (the checks run in this order, so a 401 that also says `reconnect` is a sign-in, not a server that is silent): a 401, the code UNAUTHORIZED or its type is
 * `unauthorized`; a 403, the code FORBIDDEN or its type is `forbidden`; the code CERTIFICATE_ERROR, which the host sends as a failed connection with a 502 and `reconnect` and so is told from a server that does not answer by its
 * code alone, `certificate`; the host says to reconnect, the type says the connection failed or timed out, or the status is a 502, 503 or 504, `unreachable`; anything else `failed`.
 */
function classOf(error: AppError): FailedState {
  if (
    error.status === 401 ||
    error.code === 'UNAUTHORIZED' ||
    error.type === ErrorTypes.RESOURCE_UNAUTHORIZED
  ) {
    return 'unauthorized';
  }

  if (
    error.status === 403 ||
    error.code === 'FORBIDDEN' ||
    error.type === ErrorTypes.RESOURCE_FORBIDDEN
  ) {
    return 'forbidden';
  }

  if (error.code === 'CERTIFICATE_ERROR') {
    return 'certificate';
  }

  // A server that answered with an error is sent with a 502 too, and is not a silent one.
  if (error.code === 'PROVIDER_ERROR') {
    return 'failed';
  }

  if (
    error.recovery === 'reconnect' ||
    error.type === ErrorTypes.CONNECTION_FAILED ||
    error.type === ErrorTypes.RESOURCE_TIMEOUT ||
    error.status === 502 ||
    error.status === 503 ||
    error.status === 504
  ) {
    return 'unreachable';
  }

  return 'failed';
}

/**
 * The host's codes for a start it refused on the connection's credential (`backend/pkg/apperror/resource.go`), and the one line that says why in the window's own words. The host's sentences for them are longer than a line that is safe to show, and the
 * class they would fall into says the wrong thing: a credential that is not valid for the server, that was approved for another, whose issuer is not running, that is damaged or whose store cannot be read is not a sign-in, a person's access or a server
 * that does not answer. Signing in again does not end it; the person ends it on the Credentials page (`ConnectionV1.credentialRefused`, `ConnectionsHostV1.openCredentials`), so each line is only the cause, short enough for a row.
 */
const CREDENTIAL_REFUSALS: Readonly<Record<string, string>> = {
  CREDENTIAL_TARGET_MISMATCH: 'Its credential was approved for another server.',
  CREDENTIAL_AUDIENCE_MISMATCH: 'Its credential is not valid for this server.',
  CREDENTIAL_ISSUER_UNAVAILABLE: 'The plugin that issues its credential is not running.',
  CREDENTIAL_RECORD_DAMAGED: 'A record of its credential is damaged.',
  CREDENTIAL_UNUSABLE: "Its credential can't be used now.",
  CREDENTIAL_STORE_UNREADABLE: "The credential store can't be read now.",
  CREDENTIAL_REMOVAL_LIST_UNUSABLE: 'Its credentials are unavailable for now.',
};

/** The window's line for a code the host refused a start on the connection's credential with; nothing for any other code, an inherited member of an object included. */
function refusalLine(code: string | undefined): string | undefined {
  return code !== undefined && Object.hasOwn(CREDENTIAL_REFUSALS, code)
    ? CREDENTIAL_REFUSALS[code]
    : undefined;
}

/** Whether the host refused the start on the connection's credential, by the code it kept (`HostConnection.code`): what a person sees as the Credentials page's business, and not as a sign-in. */
export function isCredentialRefusal(code: string | undefined): boolean {
  return refusalLine(code) !== undefined;
}

/** The class of an envelope and the line to show with it: for a refusal of the credential, the window's line for its code, as a connection that did not start; else its detail when that is safe, else the class's own sentence. */
function describe(error: AppError): Failure {
  const refusal = refusalLine(error.code);
  if (refusal !== undefined) {
    return { state: 'failed', reason: refusal };
  }

  // The host's own sentence names it by its ids.
  if (error.type === ErrorTypes.CONNECTION_NOT_FOUND) {
    return { state: 'failed', reason: NOT_LISTED };
  }

  const state = classOf(error);
  return { state, reason: safeReason(error.detail, REASONS[state]) };
}

/**
 * What a start that threw came to, from what it threw (the host's envelope as the runtime delivers it, or anything else). A cancellation is a failure here too: whether it is shown is for the caller to decide.
 * What is not the host's envelope has no class and none of its text: it is `failed`, with the runtime's own sentence.
 */
export function failureOf(error: unknown): Failure {
  return describe(parseAppError(error));
}

/** Whether a call's answer was lost: the connection to the host broke under it, which `fetch` says as a `TypeError` in every engine. It says nothing of what the host did with the call. A `TypeError` that the host words is its answer: the runtime gives that one a `cause`, if an undefined one. */
export const isLost = (error: unknown): boolean =>
  error instanceof TypeError && !('cause' in error);

/** Whether the host is still at the plugin's first list: the window then has no connection of it, and that says nothing of what it has. */
export const isReading = (
  state: {
    readonly reading?: readonly string[] | undefined;
    readonly connections: ReadonlyArray<{ readonly plugin: string }>;
  },
  plugin: string,
): boolean =>
  state.reading?.includes(plugin) === true &&
  !state.connections.some((row) => row.plugin === plugin);

/** The host's codes are upper-case identifiers (`CREDENTIAL_AUDIENCE_MISMATCH`): anything else an envelope says in `code` is not one, and is not kept. */
const CODE = /^[A-Z][A-Z0-9_]{0,63}$/;

/**
 * What the host's readiness word says of a connection (`GetAllConnectionStates`): CONNECTED is connected, PENDING is connecting, FAILED is a failure, by the class of its `error` when the host gave one (and its code, for a page that words a class in
 * its own terms: the line is cut where it is long, the code is not), and DISCONNECTED, UNKNOWN and any word this does not know are disconnected. The error is read only for a FAILED readiness.
 */
export function stateOfReadiness(readiness: string, error?: AppError): Readiness {
  switch (readiness) {
    case 'CONNECTED':
      return { state: 'connected', reason: undefined };
    case 'PENDING':
      return { state: 'connecting', reason: undefined };
    case 'FAILED':
      return error === undefined
        ? { state: 'failed', reason: undefined }
        : {
            ...describe(error),
            ...(typeof error.code === 'string' && CODE.test(error.code)
              ? { code: error.code }
              : {}),
          };
    default:
      return { state: 'disconnected', reason: undefined };
  }
}

/** A start that ended without throwing, as the failure it is: `reason` is the line to show, else the class's sentence. */
function failedWith(state: FailedState, text: string | undefined): ConnectOutcome {
  return { status: 'failed', state, reason: safeReason(text, REASONS[state]) };
}

/**
 * What a status that a start RETURNED (it did not throw) means: CONNECTED is connected, UNAUTHORIZED and FORBIDDEN are those classes, and every other word (NOT_FOUND, ERROR, FAILED, PENDING, DISCONNECTED,
 * UNKNOWN, one this does not know) is a failure that did not start. The line is the status's error, or its details when it has no error, when it is safe to show.
 */
export function outcomeOfStatus(status: {
  readonly status: string;
  readonly error?: string | undefined;
  readonly details?: string | undefined;
}): ConnectOutcome {
  const text = status.error !== undefined && status.error !== '' ? status.error : status.details;
  switch (status.status) {
    case 'CONNECTED':
      return { status: 'connected' };
    case 'UNAUTHORIZED':
      return failedWith('unauthorized', text);
    case 'FORBIDDEN':
      return failedWith('forbidden', text);
    default:
      return failedWith('failed', text);
  }
}

/** What a person is told when a check's status is not one of the classes below and the host gave no line to show. */
const UNHEALTHY = 'The connection is not healthy.';

/**
 * What the status a check RETURNED says of the connection (`CheckConnection`): undefined when it is healthy (CONNECTED), else the one line to tell the person. UNAUTHORIZED and FORBIDDEN say the class's sentence; a connection that is
 * not connected, or still connecting, says so; any other word (NOT_FOUND, ERROR, one this does not know) says the status's own line when it is safe to show, else that the connection is not healthy.
 */
export function unhealthyReason(status: {
  readonly status: string;
  readonly error?: string | undefined;
  readonly details?: string | undefined;
}): string | undefined {
  const text = status.error !== undefined && status.error !== '' ? status.error : status.details;
  switch (status.status) {
    case 'CONNECTED':
      return undefined;
    case 'UNAUTHORIZED':
      return safeReason(text, REASONS.unauthorized);
    case 'FORBIDDEN':
      return safeReason(text, REASONS.forbidden);
    case 'DISCONNECTED':
      return 'The connection is not connected.';
    case 'PENDING':
      return 'The connection is still connecting.';
    default:
      return safeReason(text, UNHEALTHY);
  }
}

/** The one line a person may be shown about a verb that threw: the host's own line from its envelope when that is one to show, else `fallback` (the verb's own sentence: what did not happen). */
export function verbFailure(error: unknown, fallback: string): string {
  const { detail, type } = parseAppError(error);
  // The host's own sentence names it by its ids.
  if (type === ErrorTypes.CONNECTION_NOT_FOUND) {
    return NOT_LISTED;
  }

  // What the host says of any operation says less than what did not happen.
  return connectionSentence(detail) === detail ? safeReason(detail, fallback) : fallback;
}

/**
 * What a person reads for a connection: its name trimmed and clipped to `NAME_MAX` (`connectionName.ts`: the host's list is one of the places a name comes in, so Home's rows, the picker's options and the palette's rows never draw a longer one), else
 * `Unnamed connection`. Never its key.
 */
export function nameOf(connection: { readonly name?: string | undefined }): string {
  return nameText(connection.name) ?? UNNAMED;
}

/** The longest secondary text Home and the picker draw: the line is clipped and its tip says the rest, and a plugin's text is only a description a person may have written. */
export const DETAIL_MAX = 200;

/** The plugin's secondary text for a connection (the SDK connection's `description`) as one line: whitespace collapsed, at most `DETAIL_MAX` characters; undefined when there is none. */
export function detailOf(connection: {
  readonly description?: string | undefined;
}): string | undefined {
  const text =
    typeof connection.description === 'string'
      ? connection.description.replace(/\s+/g, ' ').trim()
      : '';
  return text === ''
    ? undefined
    : text.length > DETAIL_MAX
      ? `${text.slice(0, DETAIL_MAX - 1)}…`
      : text;
}

/**
 * The labels the plugin's backend put on a connection (the SDK connection's `labels`) that are text, as one frozen record in the order the host gave them; undefined when there are none. The host's list is JSON, so the
 * record may be `null` (a backend that set none), and a label whose value is not text (a number, a list, nothing) is left out: the contract says a label is text.
 */
export function labelsOf(connection: {
  readonly labels?: unknown;
}): Readonly<Record<string, string>> | undefined {
  const { labels } = connection;
  if (typeof labels !== 'object' || labels === null || Array.isArray(labels)) {
    return undefined;
  }

  const text = Object.entries(labels).filter(
    (entry): entry is [string, string] => typeof entry[1] === 'string',
  );
  return text.length === 0 ? undefined : Object.freeze(Object.fromEntries(text));
}

/** Whether two label records say the same: the same labels with the same values, whatever the order. */
export function sameLabels(
  a: Readonly<Record<string, string>> | undefined,
  b: Readonly<Record<string, string>> | undefined,
): boolean {
  if (a === b) {
    return true;
  }

  return (
    a !== undefined &&
    b !== undefined &&
    Object.keys(a).length === Object.keys(b).length &&
    Object.entries(a).every(([key, value]) => Object.hasOwn(b, key) && b[key] === value)
  );
}

/** What a start says that goes on although a person cancelled it. */
export const NOT_CANCELLED = 'Not cancelled';

/** What is said where the connection was removed, or its plugin does not list it now: by every verb, whoever finds it out, the window or the host. */
export const NOT_LISTED = 'This connection is not in the list any more.';

/** What a connection is doing, as a verb that is refused says it. */
const BUSY_WORDS: Readonly<Record<ConnectionBusy, string>> = {
  connecting: 'connecting',
  checking: 'being checked',
  disconnecting: 'disconnecting',
  removing: 'being removed',
};

/**
 * Why a verb may not run on a connection now, in one sentence, or undefined when it may: the window is doing something to it (a start of this window, or a verb that holds it), or the host says it is connecting (a start of another
 * window, or the host's own: a stop waits behind a start that does not end, so a connection that is connecting is not stopped, checked or removed). One verb at a time.
 */
export function refusalOf(connection: HostConnection): string | undefined {
  const busy = connection.busy ?? (connection.state === 'connecting' ? 'connecting' : undefined);
  return busy === undefined
    ? undefined
    : `${labelOf(connection)} is ${BUSY_WORDS[busy]}. Try again when it has finished.`;
}
