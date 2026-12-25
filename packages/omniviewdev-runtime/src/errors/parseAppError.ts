import type {
  AppError,
  AppErrorAction,
  AppErrorProviderAccess,
  AppErrorShellAttempt,
  AppErrorShellReason,
  AppErrorShellSource,
} from './types';
import { ErrorTypes } from './types';
import { classIn, classOf } from './failureClass';
import { openExternalURLOrReport } from '../openExternal';
import { navigateActivePage } from '../context/windows/activePageNavigator';
import type { DiagnosticAction, NotificationOptions } from '../activity/types';

/** Canonical resource classifications mirror backend/pkg/apperror/resource.go. */
const resourceCodes: Record<string, readonly [string, number, AppError['recovery']]> = {
  INVALID_REQUEST: [ErrorTypes.VALIDATION, 400, 'correctRequest'],
  UNSUPPORTED: [ErrorTypes.NOT_IMPLEMENTED, 501, 'refreshContract'],
  FORBIDDEN: [ErrorTypes.RESOURCE_FORBIDDEN, 403, 'none'],
  UNAUTHORIZED: [ErrorTypes.RESOURCE_UNAUTHORIZED, 401, 'none'],
  NOT_FOUND: [ErrorTypes.RESOURCE_NOT_FOUND, 404, 'none'],
  CONFLICT: [ErrorTypes.RESOURCE_CONFLICT, 409, 'refreshContract'],
  ALREADY_EXISTS: [ErrorTypes.RESOURCE_CONFLICT, 409, 'refreshContract'],
  CANCELLED: [ErrorTypes.CANCELLED, 499, 'none'],
  DECLINED: [ErrorTypes.ACTION_DECLINED, 499, 'none'],
  CONFIRMATION_UNAVAILABLE: [ErrorTypes.CONNECTION_FAILED, 503, 'none'],
  ENDING: [ErrorTypes.CONNECTION_FAILED, 503, 'none'],
  TIMEOUT: [ErrorTypes.RESOURCE_TIMEOUT, 408, 'none'],
  UNAVAILABLE: [ErrorTypes.CONNECTION_FAILED, 503, 'reconnect'],
  CONNECTION_ERROR: [ErrorTypes.CONNECTION_FAILED, 503, 'reconnect'],
  CERTIFICATE_ERROR: [ErrorTypes.CONNECTION_FAILED, 502, 'reconnect'],
  RESOURCE_LIMIT: [ErrorTypes.RESOURCE_LIMIT, 429, 'correctRequest'],
  CONTINUATION_EXPIRED: [ErrorTypes.RESOURCE_CONTINUATION_EXPIRED, 410, 'restartQuery'],
  RESET_REQUIRED: [ErrorTypes.RESOURCE_RESET_REQUIRED, 409, 'restartQuery'],
  PARTIAL_RESULT: [ErrorTypes.RESOURCE_PARTIAL, 422, 'none'],
  PROVIDER_ERROR: [ErrorTypes.RESOURCE_PROVIDER_ERROR, 502, 'none'],
  CREDENTIAL_STORE_UNREADABLE: [ErrorTypes.CREDENTIAL_STORE_UNAVAILABLE, 424, 'none'],
  CREDENTIAL_RECORD_DAMAGED: [ErrorTypes.CREDENTIAL_STORE_UNAVAILABLE, 424, 'none'],
  CREDENTIAL_REMOVAL_LIST_UNUSABLE: [ErrorTypes.CREDENTIAL_STORE_UNAVAILABLE, 424, 'none'],
  CREDENTIAL_ISSUER_UNAVAILABLE: [ErrorTypes.CREDENTIAL_STORE_UNAVAILABLE, 424, 'reconnect'],
  CREDENTIAL_UNUSABLE: [ErrorTypes.CREDENTIAL_STORE_UNAVAILABLE, 424, 'none'],
  INTERNAL: [ErrorTypes.INTERNAL, 500, 'none'],
};

/**
 * The title and sentence of the credential classes whose words are the host's own: no provider's text is shown under their codes,
 * as backend/pkg/apperror/resource.go (classTextOnly) never shows one. The C02 corpus test compares them with what the host says.
 */
const hostCredentialWords: Record<string, { readonly title: string; readonly detail: string }> = {
  CREDENTIAL_STORE_UNREADABLE: {
    title: 'Credentials unavailable',
    detail:
      'The credential store cannot be read, so the credentials for this plugin are unavailable until it can.',
  },
  CREDENTIAL_RECORD_DAMAGED: {
    title: 'Credential damaged',
    detail:
      "A stored credential for this connection, or the record of which credential it uses, is damaged and cannot be read. Delete the damaged credential, or clear the connection's credential, and choose a credential again.",
  },
  CREDENTIAL_REMOVAL_LIST_UNUSABLE: {
    title: 'Credential bindings unavailable',
    detail:
      'Omniview cannot use the list of removed connections whose credential bindings are still to be deleted, so the credentials for this connection are unavailable until it can.',
  },
  CREDENTIAL_ISSUER_UNAVAILABLE: {
    title: 'Credential issuer unavailable',
    detail:
      'The plugin that issues a credential for this connection is not running, so the credential is unavailable until it is. Check that the plugin is installed and enabled, then connect again.',
  },
  CREDENTIAL_UNUSABLE: {
    title: "Credential can't be used",
    detail:
      "A credential for this connection can't be used now, so the connection was not started. The Credentials page says why and what to do about it.",
  },
};

/** The words of the classes that the host alone raises, outside the credential store: the person's answer in the confirmation window, a window that could not be asked, and a run refused because what it runs on is ending. */
const hostClassWords: Record<string, { readonly title: string; readonly detail: string }> = {
  DECLINED: { title: 'Declined', detail: 'The request was not approved.' },
  CONFIRMATION_UNAVAILABLE: { title: 'Confirmation unavailable', detail: 'Omniview could not ask for a confirmation.' },
  ENDING: { title: 'Not started', detail: 'The action did not run: what it runs on is ending.' },
};

/** The tokens a terminal's SHELL_UNAVAILABLE problem uses (backend/pkg/terminal, internal/shellenv); any other token is 'other'. */
const shellSources: readonly AppErrorShellSource[] = ['requested', 'environment', 'account', 'fallback'];
const shellReasons: readonly AppErrorShellReason[] = ['not-found', 'not-executable', 'not-a-shell'];

function record(value: unknown): Record<string, unknown> | undefined {
  return typeof value === 'object' && value !== null
    ? (value as Record<string, unknown>)
    : undefined;
}
function text(value: unknown, limit: number): value is string {
  return typeof value === 'string' && value.length > 0 && value.length <= limit;
}
function cancellation(): AppError {
  return {
    type: ErrorTypes.CANCELLED,
    code: 'CANCELLED',
    class: classOf('CANCELLED'),
    title: 'Cancelled',
    status: 499,
    detail: 'The operation was cancelled.',
    recovery: 'none',
  };
}
const maxProviderReason = 200;
const maxProviderTargets = 1024;

/** The host cleans and bounds a plugin's denial in Go; this is a second fence. Anything outside its shape is no denial at all. */
function decodeProviderAccess(value: unknown): AppErrorProviderAccess | undefined {
  const denial = record(value);
  if (!denial) return undefined;
  const { reason, denied, targets } = denial;
  if (
    !Number.isInteger(denied) ||
    !Number.isInteger(targets) ||
    (denied as number) < 0 ||
    (denied as number) > (targets as number) ||
    (targets as number) > maxProviderTargets ||
    (reason !== undefined && !text(reason, maxProviderReason))
  ) {
    return undefined;
  }
  return reason === undefined
    ? { denied: denied as number, targets: targets as number }
    : { reason: reason as string, denied: denied as number, targets: targets as number };
}
// The host's bounds of a field map. A sentence of 200 characters is at most 400 UTF-16 units.
const maxFields = 32;
const maxFieldKey = 256;
const maxFieldSentence = 400;

/**
 * The field map of a problem, read once into a frozen copy of its own, without running a getter. A map that is not one the host sends (a list, too many places, a
 * key that is no pointer, a sentence that is not bounded text) is no map.
 */
function decodeFields(value: unknown): Readonly<Record<string, string>> | undefined {
  if (!record(value) || Array.isArray(value)) return undefined;
  const map = value as object;
  const keys = Object.keys(map);
  if (keys.length === 0 || keys.length > maxFields) return undefined;
  const fields: Record<string, string> = {};
  for (const key of keys) {
    const sentence: unknown = Object.getOwnPropertyDescriptor(map, key)?.value;
    if (key[0] !== '/' || key.length > maxFieldKey || !text(sentence, maxFieldSentence)) return undefined;
    fields[key] = sentence;
  }
  return Object.freeze(fields);
}

function decode(error: unknown, depth: number): AppError | undefined {
  if (depth > 12) return undefined;
  if (error === 'cancelled') return cancellation();
  if (typeof error === 'string') {
    const raw = error.trim();
    // Decode structured causes after Go operation context, never the raw prefix.
    const start = raw.indexOf('{');
    if (start < 0 && !raw.startsWith('"')) return undefined;
    try {
      return decode(JSON.parse(raw.startsWith('"') ? raw : raw.slice(start)), depth + 1);
    } catch {
      return undefined;
    }
  }
  const parsed = record(error);
  if (!parsed) return undefined;
  if (parsed.name === 'AbortError' || parsed.name === 'CancelError') return cancellation();
  // Only a complete host envelope is accepted. Provider-controlled fields are
  // sanitized authoritatively in Go; the SDK fallback below fails safely too.
  if (
    text(parsed.type, 256) &&
    text(parsed.title, 256) &&
    typeof parsed.status === 'number' &&
    Number.isInteger(parsed.status) &&
    parsed.status >= 100 &&
    parsed.status <= 599 &&
    typeof parsed.detail === 'string' &&
    parsed.detail.length <= 4096
  ) {
    const result: AppError = {
      type: parsed.type,
      title: parsed.title,
      status: parsed.status,
      detail: parsed.detail,
    };
    // Preserve the outer operation, but render only the public structured cause.
    const nested = decode(parsed.detail, depth + 1);
    if (nested) {
      result.detail = `${nested.title}: ${nested.detail}`;
    } else if (/^\s*[{"]|:\s*\{/.test(parsed.detail)) {
      result.detail = 'The operation could not be completed.';
    }
    if (text(parsed.code, 64)) result.code = parsed.code;
    const kind = classIn(parsed.class);
    if (kind) result.class = kind;
    if (text(parsed.requestId, 256)) result.requestId = parsed.requestId;
    if (parsed.notDispatched === true) result.notDispatched = true;
    const { retryAfterSeconds } = parsed;
    if (typeof retryAfterSeconds === 'number' && Number.isSafeInteger(retryAfterSeconds) && retryAfterSeconds > 0) result.retryAfterSeconds = retryAfterSeconds;
    const providerAccess = decodeProviderAccess(parsed.providerAccess);
    if (providerAccess) result.providerAccess = providerAccess;
    const fields = decodeFields(Object.getOwnPropertyDescriptor(parsed, 'fields')?.value);
    if (fields) result.fields = fields;
    if (text(parsed.instance, 512)) result.instance = parsed.instance;
    if (Array.isArray(parsed.suggestions))
      result.suggestions = parsed.suggestions
        .filter((item): item is string => text(item, 512))
        .slice(0, 8);
    if (Array.isArray(parsed.actions))
      result.actions = parsed.actions
        .filter((item): item is AppErrorAction => {
          const action = record(item);
          return (
            !!action &&
            ['navigate', 'retry', 'open-url', 'copy'].includes(String(action.type)) &&
            text(action.label, 256) &&
            (action.target === undefined || text(action.target, 4096))
          );
        })
        .slice(0, 8);
    if (Array.isArray(parsed.tried))
      result.tried = parsed.tried
        .map((item): AppErrorShellAttempt | undefined => {
          const attempt = record(item);
          if (!attempt || !text(attempt.path, 4096)) return undefined;
          const source =
            shellSources.find((token) => token === attempt.source) ?? ('other' as const);
          const reason =
            shellReasons.find((token) => token === attempt.reason) ?? ('other' as const);
          const entry: AppErrorShellAttempt = { source, path: attempt.path, reason };
          if (text(attempt.detail, 512)) entry.detail = attempt.detail;
          return entry;
        })
        .filter((item): item is AppErrorShellAttempt => item !== undefined)
        .slice(0, 16);
    if (
      ['correctRequest', 'refreshContract', 'restartQuery', 'reconnect', 'none'].includes(
        String(parsed.recovery),
      )
    )
      result.recovery = parsed.recovery as AppError['recovery'];
    const location = record(parsed.location);
    if (
      location?.unit === 'utf8-byte' &&
      typeof location.start === 'number' &&
      typeof location.end === 'number' &&
      Number.isSafeInteger(location.start) &&
      Number.isSafeInteger(location.end) &&
      location.start >= 0 &&
      location.end >= location.start
    ) {
      result.location = { start: location.start, end: location.end, unit: 'utf8-byte' };
    }
    return result;
  }
  if (
    typeof parsed.code === 'string' &&
    typeof parsed.title === 'string' &&
    typeof parsed.message === 'string'
  ) {
    let code = parsed.code;
    if (code === 'PERMISSION_DENIED') code = 'FORBIDDEN';
    if (['INVALID_INPUT', 'FILTER_UNKNOWN_FIELD', 'FILTER_INVALID_OPERATOR'].includes(code))
      code = 'INVALID_REQUEST';
    if (!Object.prototype.hasOwnProperty.call(resourceCodes, code)) code = 'INTERNAL';
    if (code === 'CANCELLED') return cancellation();
    const [type, status, recovery] = resourceCodes[code]!;
    const hostWords = Object.prototype.hasOwnProperty.call(hostCredentialWords, code)
      ? hostCredentialWords[code]
      : Object.prototype.hasOwnProperty.call(hostClassWords, code)
        ? hostClassWords[code]
        : undefined;
    const safe =
      code === 'FORBIDDEN' ||
      code === 'UNAUTHORIZED' ||
      code === 'INTERNAL' ||
      code === 'PROVIDER_ERROR' ||
      hostWords !== undefined;
    return {
      type,
      status,
      code,
      class: classIn(parsed.class) ?? classOf(code),
      recovery,
      title: safe
        ? code === 'FORBIDDEN'
          ? 'Access denied'
          : code === 'UNAUTHORIZED'
            ? 'Authentication required'
            : (hostWords?.title ?? 'Operation failed')
        : text(parsed.title, 256)
          ? parsed.title
          : 'Operation failed',
      detail: safe
        ? (hostWords?.detail ?? 'The operation could not be completed.')
        : text(parsed.message, 4096)
          ? parsed.message
          : 'The operation could not be completed.',
      ...(!safe && Array.isArray(parsed.suggestions)
        ? {
            suggestions: parsed.suggestions
              .filter((item): item is string => text(item, 512))
              .slice(0, 8),
          }
        : {}),
    };
  }
  return decode(parsed.message, depth + 1) ?? decode(parsed.cause, depth + 1);
}

/** Decode actual Wails/SDK errors without exposing arbitrary raw diagnostics. */
export function parseAppError(error: unknown): AppError {
  return (
    decode(error, 0) ?? {
      type: ErrorTypes.INTERNAL,
      title: error == null ? 'Unknown error' : 'Error',
      status: 500,
      detail:
        error == null ? 'An unknown error occurred.' : 'The operation could not be completed.',
    }
  );
}

export function isCancelledError(error: unknown): boolean {
  return parseAppError(error).type === ErrorTypes.CANCELLED;
}

/** Convert supported diagnostic intents to trusted, same-session callbacks. */
export function actionToNotification(action: AppErrorAction): DiagnosticAction | undefined {
  switch (action.type) {
    case 'navigate':
      return {
        label: action.label,
        onClick: () => {
          navigateActivePage((action.target ?? '/').replace(/^#/, ''));
        },
      };
    case 'open-url': {
      // Only browser-safe documentation URLs may become executable UI callbacks.
      let target: URL;
      try {
        target = new URL(action.target ?? '');
      } catch {
        return undefined;
      }
      if (target.protocol !== 'https:' && target.protocol !== 'http:') return undefined;
      return {
        label: action.label,
        onClick: () => {
          void openExternalURLOrReport(target.href, (error) => {
            console.warn('The host could not open the address of an error action', error);
          });
        },
      };
    }
    case 'copy':
      return {
        label: action.label,
        onClick: () => navigator.clipboard.writeText(action.target ?? ''),
      };
    case 'retry':
      // A caller with a real retry operation can supply its callback to notify.
      return undefined;
  }
}

type NotifyFn = (options: NotificationOptions) => unknown;

function notificationFields(appErr: AppError, contextMessage?: string): NotificationOptions {
  return {
    title: contextMessage ?? (appErr.title !== 'Error' ? appErr.title : 'Operation failed'),
    severity: 'error',
    details: [
      appErr.detail,
      ...(appErr.suggestions?.map((suggestion) => `• ${suggestion}`) ?? []),
    ].join('\n'),
    actions: appErr.actions?.flatMap((action) => actionToNotification(action) ?? []),
  };
}

/** Show a safe diagnostic notification, suppressing cancellation outcomes. */
export function showAppError(notify: NotifyFn, error: unknown, contextMessage?: string): void {
  if (isCancelledError(error)) return;
  void notify(notificationFields(parseAppError(error), contextMessage));
}

/** Create an error callback using the object notification API. */
export function createErrorHandler(
  notify: NotifyFn,
  fallbackTitle: string,
): (error: unknown) => void {
  return (error: unknown) => {
    if (isCancelledError(error)) return;
    const appErr = parseAppError(error);
    void notify(
      notificationFields(appErr, appErr.title !== 'Error' ? appErr.title : fallbackTitle),
    );
  };
}
