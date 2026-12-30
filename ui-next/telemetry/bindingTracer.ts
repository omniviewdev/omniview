// Wraps generated Wails binding functions: `omniview.binding.duration` for every call, a `binding.call` span when the
// trace is sampled (or the call failed / was slow), and a traceparent handed to Go through a TraceTransport.

import type { Clock, Recorder } from './types';
import { ATTR, METRIC, SPAN, type ErrorType, type OpDomain, type Outcome } from './registry';
import {
  formatTraceparent,
  type ContextManager,
  type IdGenerator,
  type TraceContext,
} from './traceContext';
import type { AnyFn, TraceTransport } from './traceTransport';

export type BindingOp = {
  readonly domain: OpDomain;
  /** `omniview.op.name` on the `binding.call` span (never on the metric: per-op latency comes from span-metrics, contract v2). */
  readonly name: string;
  /** Go signature takes a trailing telemetry.Carrier (transport (a) only). */
  readonly carrier?: boolean;
};

/** Keyed `<Service>.<Method>`, Service being the name `bindingNames.gen.ts` gives the module (bindingOps.ts builds it). */
export type BindingAllowList = Readonly<Record<string, BindingOp>>;

export const OTHER_OP: BindingOp = Object.freeze({ domain: 'other', name: 'other' });

export function opFor(allow: BindingAllowList, service: string, method: string): BindingOp {
  return Object.hasOwn(allow, `${service}.${method}`) ? allow[`${service}.${method}`] : OTHER_OP;
}

export type Classified = { readonly outcome: Outcome; readonly errorType: ErrorType };

/** Omniview app error codes (backend/pkg/apperror) → contract `error.type`. */
const CODE_MAP: Readonly<Record<string, Classified>> = {
  NOT_FOUND: { outcome: 'error', errorType: 'not_found' },
  UNAUTHORIZED: { outcome: 'error', errorType: 'unauthorized' },
  FORBIDDEN: { outcome: 'error', errorType: 'forbidden' },
  CONFLICT: { outcome: 'error', errorType: 'conflict' },
  ALREADY_EXISTS: { outcome: 'error', errorType: 'conflict' },
  RESET_REQUIRED: { outcome: 'error', errorType: 'conflict' },
  INVALID_REQUEST: { outcome: 'error', errorType: 'invalid' },
  UNSUPPORTED: { outcome: 'error', errorType: 'invalid' },
  UNAVAILABLE: { outcome: 'error', errorType: 'unavailable' },
  CONNECTION_ERROR: { outcome: 'error', errorType: 'unavailable' },
  CERTIFICATE_ERROR: { outcome: 'error', errorType: 'unavailable' },
  RESOURCE_LIMIT: { outcome: 'error', errorType: 'unavailable' },
  TIMEOUT: { outcome: 'timeout', errorType: 'timeout' },
  CANCELLED: { outcome: 'canceled', errorType: 'canceled' },
  DECLINED: { outcome: 'canceled', errorType: 'canceled' },
  INTERNAL: { outcome: 'error', errorType: 'internal' },
  PROVIDER_ERROR: { outcome: 'error', errorType: 'internal' },
};

const CODE_RE = /"code"\s*:\s*"([A-Z_]{2,40})"/;

/** Problem types (backend/pkg/apperror/types.go) that carry no `code`: `apperror.Cancelled()` sets only its type. */
const TYPE_MAP: Readonly<Record<string, Classified>> = {
  'omniview:cancelled': { outcome: 'canceled', errorType: 'canceled' },
  'omniview:action/declined': { outcome: 'canceled', errorType: 'canceled' },
};

const TYPE_RE = /"type"\s*:\s*"(omniview:[a-z/_-]{1,60})"/;

/** Default classifier. Production passes one built on the runtime's `parseAppError` so there is one decoder. */
export function classifyBindingError(error: unknown): Classified {
  try {
    const e = error as {
      name?: unknown;
      code?: unknown;
      type?: unknown;
      message?: unknown;
      cause?: { code?: unknown; type?: unknown };
    } | null;
    const name = typeof e?.name === 'string' ? e.name : '';
    if (name === 'CancelError' || name === 'AbortError' || name === 'CancelledRejectionError') {
      return { outcome: 'canceled', errorType: 'canceled' };
    }

    if (name === 'TimeoutError') {
      return { outcome: 'timeout', errorType: 'timeout' };
    }

    const message = typeof e?.message === 'string' ? e.message.slice(0, 4096) : '';
    let code =
      typeof e?.code === 'string'
        ? e.code
        : typeof e?.cause?.code === 'string'
          ? e.cause.code
          : undefined;
    if (!code && message) {
      code = CODE_RE.exec(message)?.[1];
    }

    if (code && Object.hasOwn(CODE_MAP, code)) {
      return CODE_MAP[code];
    }

    let type =
      typeof e?.type === 'string'
        ? e.type
        : typeof e?.cause?.type === 'string'
          ? e.cause.type
          : undefined;
    if (!type && message) {
      type = TYPE_RE.exec(message)?.[1];
    }

    if (type && Object.hasOwn(TYPE_MAP, type)) {
      return TYPE_MAP[type];
    }
  } catch {
    /* a hostile getter: fall through */
  }

  return { outcome: 'error', errorType: 'unknown' };
}

export type BindingTracerOptions = {
  readonly allow: BindingAllowList;
  readonly transport: TraceTransport;
  readonly contexts: ContextManager;
  readonly ids: IdGenerator;
  readonly clock: Clock;
  /** False when the effective level is `off`: the wrapper then calls straight through. */
  readonly enabled: () => boolean;
  /**
   * Bumped each time collection switches off. A call records only if it is unchanged when the call settles, so a call
   * started before an off → on switch does not record its old trace and timing under the new enabled period.
   */
  readonly epoch?: () => number;
  /** Head sampling decision for new roots. */
  readonly sample?: () => boolean;
  readonly classify?: (error: unknown) => Classified;
  /** Unsampled calls at least this slow still get a span (`omniview.sampling.reason=slow`). */
  readonly slowMs?: number;
  /** Service keys passed through untouched (the telemetry ingest binding must not trace itself). */
  readonly exclude?: readonly string[];
};

type Thenable = { then(ok: (v: unknown) => unknown, err: (e: unknown) => unknown): unknown };

function isThenable(v: unknown): v is Thenable {
  return (
    v !== null &&
    (typeof v === 'object' || typeof v === 'function') &&
    typeof (v as Thenable).then === 'function'
  );
}

export function wrapBinding(
  service: string,
  method: string,
  fn: AnyFn,
  recorder: Recorder,
  opts: BindingTracerOptions,
): AnyFn {
  const op = opFor(opts.allow, service, method);
  const classify = opts.classify ?? classifyBindingError;
  const sample = opts.sample ?? (() => true);
  const slowMs = opts.slowMs ?? 250;
  // The metric keeps `op.domain` x `outcome` (+ `error.type` on failure) only: contract v2, plan 04 open issue 7.
  const okAttrs = Object.freeze({ [ATTR.OP_DOMAIN]: op.domain, [ATTR.OUTCOME]: 'success' });

  const wrapped = function (this: unknown, ...args: unknown[]): unknown {
    if (!opts.enabled()) {
      return fn.apply(this, args);
    }

    const parent = opts.contexts.active();
    const ctx: TraceContext = {
      traceId: parent ? parent.ctx.traceId : opts.ids.traceId(),
      spanId: opts.ids.spanId(),
      sampled: parent ? parent.ctx.sampled : sample(),
    };
    const traceparent = formatTraceparent(ctx);
    const start = opts.clock.now();
    const epoch = opts.epoch?.();

    const finish = (failed: boolean, error?: unknown): void => {
      if (!opts.enabled() || opts.epoch?.() !== epoch) {
        return; // switched off since the call began (and maybe on again): not this period's call
      }

      try {
        const end = opts.clock.now();
        const ms = end - start;
        let attrs: Record<string, string> = okAttrs;
        let c: Classified | undefined;
        if (failed) {
          c = classify(error);
          attrs = {
            [ATTR.OP_DOMAIN]: op.domain,
            [ATTR.OUTCOME]: c.outcome,
            [ATTR.ERROR_TYPE]: c.errorType,
          };
        }

        const isError = failed && c!.outcome !== 'canceled';
        const reason = ctx.sampled ? 'head' : isError ? 'error' : ms >= slowMs ? 'slow' : undefined;
        // The span below is kept, so the point can name it as its exemplar.
        recorder.histogram(
          METRIC.BINDING_DURATION,
          ms,
          attrs,
          reason ? { traceId: ctx.traceId, spanId: ctx.spanId } : undefined,
        );
        if (reason) {
          recorder.span({
            name: SPAN.BINDING,
            traceId: ctx.traceId,
            spanId: ctx.spanId,
            parentSpanId: parent?.ctx.spanId,
            startMs: start,
            endMs: end,
            status: isError ? 'error' : 'ok',
            attrs: {
              ...attrs,
              [ATTR.OP_NAME]: op.name,
              [ATTR.SAMPLING_REASON]: reason,
              [ATTR.PROPAGATION]: `${opts.transport.name}.${parent ? parent.via : 'root'}`,
            },
          });
        }
      } catch {
        /* telemetry must not alter the call */
      }
    };

    let result: unknown;
    try {
      result = opts.transport.invoke({ service, method, op, traceparent }, fn, args);
    } catch (error) {
      finish(true, error);
      throw error;
    }

    // Return the original object: a Wails CancellablePromise keeps `.cancel()`. Observing it attaches a rejection
    // handler, so an unhandled binding rejection is reported here (outcome) rather than through `unhandledrejection`.
    if (isThenable(result)) {
      result.then(
        () => {
          finish(false);
        },
        (e) => {
          finish(true, e);
        },
      );
    } else {
      finish(false);
    }

    return result;
  };

  return wrapped;
}

/**
 * Wraps every function of every service object in `modules` (shape of `@omniviewdev/runtime/api`: `{ ResourceClient: {Get, …}, … }`).
 * Returns a new frozen object; the input is not mutated (ES module objects are immutable anyway).
 */
export function wrapBindings<T extends Record<string, unknown>>(
  modules: T,
  recorder: Recorder,
  opts: BindingTracerOptions,
): T {
  const exclude = new Set(opts.exclude ?? []);
  const out: Record<string, unknown> = {};
  for (const [service, value] of Object.entries(modules)) {
    if (exclude.has(service) || value === null || typeof value !== 'object') {
      out[service] = value;
      continue;
    }

    const ns: Record<string, unknown> = {};
    for (const [method, member] of Object.entries(value as Record<string, unknown>)) {
      ns[method] =
        typeof member === 'function'
          ? wrapBinding(service, method, member as AnyFn, recorder, opts)
          : member;
    }

    out[service] = Object.freeze(ns);
  }

  return Object.freeze(out) as T;
}

/**
 * The single choke point: wraps Wails' `Call.ByID(methodID, ...args)` so *every* generated binding — the host's, the
 * runtime hooks', and plugins' calls through the shared runtime — is traced without touching a call site.
 * `names` is generated after `task bindings` by scanning `return $Call.ByID(<id>, …)` in each generated module
 * (`<id>` → `<Service>.<Method>`, Service being the `@omniviewdev/runtime/api` export name). Unknown ids are `other`.
 * Wrapped functions are created once per id and cached.
 */
export function wrapCallByID(
  byID: (methodID: number, ...args: unknown[]) => unknown,
  names: Readonly<Record<number, string>>,
  recorder: Recorder,
  opts: BindingTracerOptions,
): (methodID: number, ...args: unknown[]) => unknown {
  const exclude = new Set(opts.exclude ?? []);
  const cache = new Map<number, AnyFn>();
  return function tracedByID(this: unknown, methodID: number, ...args: unknown[]): unknown {
    let fn = cache.get(methodID);
    if (!fn) {
      const qualified = Object.hasOwn(names, methodID) ? names[methodID] : 'Unknown.other';
      const dot = qualified.indexOf('.');
      const service = dot > 0 ? qualified.slice(0, dot) : qualified;
      const method = dot > 0 ? qualified.slice(dot + 1) : 'other';
      const direct: AnyFn = (...a) => byID(methodID, ...a);
      fn = exclude.has(service) ? direct : wrapBinding(service, method, direct, recorder, opts);
      if (cache.size < 4096) {
        cache.set(methodID, fn);
      }
    }

    return fn.apply(this, args);
  };
}
