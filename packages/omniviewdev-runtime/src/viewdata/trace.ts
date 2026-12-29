import { parseAppError } from '../errors/parseAppError';
import { frontendSpanSchema, sanitizeFrontendAttributes } from '../telemetry/frontendSpanSchema';
import { frontendRecorder, type ViewTrace } from '../telemetry/recorder';
import { sourceSyncFailure } from './failure';
import type { DataState } from './state';

const name = 'frontend.source_view.sync';
const schema = frontendSpanSchema[name];
type Operation = (typeof schema)['omniview.op.name']['values'][number];
export type SyncMode = (typeof schema.mode.values)[number];
export type SyncReason = (typeof schema.reason.values)[number];
type Code = (typeof schema)['omniview.error.code']['values'][number];
const classes: Record<Code, (typeof schema)['error.type']['values'][number]> = {
  FORBIDDEN: 'forbidden',
  UNAUTHORIZED: 'unauthorized',
  NOT_FOUND: 'not_found',
  CONFLICT: 'conflict',
  INVALID_REQUEST: 'invalid',
  UNSUPPORTED: 'invalid',
  UNAVAILABLE: 'unavailable',
  RESOURCE_LIMIT: 'unavailable',
  TIMEOUT: 'timeout',
  CANCELED: 'canceled',
  INTERNAL: 'internal',
  PROVIDER_ERROR: 'internal',
  SOURCE_SYNC_FAILED: 'internal',
  UNKNOWN: 'unknown',
};

function safeCode(value: string | undefined): Code {
  switch (value) {
    case sourceSyncFailure:
      return 'SOURCE_SYNC_FAILED';
    case 'CANCELLED':
    case 'canceled':
      return 'CANCELED';
    case 'timeout':
      return 'TIMEOUT';
    case 'GRANT_DENIED':
    case 'DELEGATION_NOT_ACTIVE':
    case 'PERMISSION_DENIED':
      return 'FORBIDDEN';
    case 'ALREADY_EXISTS':
    case 'RESET_REQUIRED':
      return 'CONFLICT';
    case 'CONNECTION_ERROR':
    case 'OWNER_UNAVAILABLE':
    case 'CONNECTION_NOT_STARTED':
    case 'CERTIFICATE_ERROR':
      return 'UNAVAILABLE';
    default:
      return schema['omniview.error.code'].values.find((code) => code === value) ?? 'UNKNOWN';
  }
}

export function rejection(error: unknown) {
  const problem = parseAppError(error);
  // The UI decoder falls back to INTERNAL/500 for an unfamiliar SDK code.
  // Do not report that fallback as an actual server response.
  const raw = error && typeof error === 'object' && 'code' in error ? error.code : undefined;
  if (problem.code === 'INTERNAL' && typeof raw === 'string' && raw !== 'INTERNAL') {
    return { code: safeCode(raw) };
  }
  const status = problem.code || problem.status !== 500 ? problem.status : undefined;
  const code =
    problem.code ?? (status === 403 ? 'FORBIDDEN' : status === 401 ? 'UNAUTHORIZED' : undefined);
  return { code, status };
}

/** Indexed by attempt, not by a thrown value: the same error may reject two concurrent opens. */
export const openingTraces = new WeakMap<Promise<unknown>, string>();

export function tracedState(state: DataState, traceId?: string): DataState {
  return state.error && traceId ? { ...state, error: { ...state.error, traceId } } : state;
}

export interface SyncSpan {
  mode: SyncMode;
  reason: SyncReason;
  attempt: number;
  operation: Operation;
  readonly traceId?: string;
  call: ViewTrace['call'];
  end(
    op?: Operation,
    failure?: { code?: string; status?: number; terminal?: boolean },
    records?: number,
  ): void;
}

export function sourceSpan(
  pluginID: string,
  resourceType: string,
  mode: SyncMode,
  reason: SyncReason,
  attempt = 1,
): SyncSpan {
  const start = Date.now();
  const recorder = frontendRecorder.current;
  let scope: ViewTrace | undefined;
  try {
    scope = recorder?.beginSourceView?.(pluginID, resourceType);
  } catch {
    /* No telemetry must still allow the read. */
  }
  const finish = recorder?.beginSourceView ? scope?.finish : recorder;
  const traceId = scope?.traceId;
  return {
    mode,
    reason,
    traceId,
    attempt,
    operation: mode,
    call<T>(method: 'Open' | 'Sync' | 'Refresh', invoke: () => T): T {
      return scope ? scope.call(method, invoke) : invoke();
    },
    end(op, failure, records) {
      if (!finish) return;
      try {
        const code = failure && safeCode(failure.code);
        const outcome =
          code === 'CANCELED' && !failure?.terminal ? 'canceled' : failure ? 'error' : 'success';
        finish(
          name,
          sanitizeFrontendAttributes(name, {
            mode: this.mode,
            reason: this.reason,
            attempt: this.attempt,
            records,
            plugin_id: scope?.resourceKind ? pluginID : undefined,
            'omniview.resource.kind': scope?.resourceKind ?? 'other',
            'omniview.op.name': op ?? this.operation,
            'omniview.outcome': outcome,
            'error.type': code && classes[code],
            'omniview.error.code': code,
            'http.response.status_code': failure?.status,
          }),
          start,
          Date.now(),
          outcome === 'error',
        );
      } catch {
        /* A recorder failure never replaces a source answer. */
      }
    },
  };
}
