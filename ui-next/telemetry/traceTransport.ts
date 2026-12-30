// How a binding call's traceparent reaches Go. Wails v3.1 has no per-call metadata hook: `$Call.ByID(id, ...args)` builds
// a JSON envelope and `fetch`es the custom-scheme runtime URL (`/wails/runtime`); Go's asset chain → HTTPTransport →
// processBody → BoundMethod.Call keeps the request context (docs/development-wkperf.md, "Wails source checks").
//
// Three transports, one interface, so the choice can change without touching call sites:
//
//  (a) trailing-arg   appends `{ traceparent }` as a last argument. Only for methods whose Go signature takes a trailing
//                     `telemetry.Carrier` (BoundMethod.Call rejects an argument-count mismatch). Changes generated TS types
//                     that plugins compile against; every Go method must opt in.
//  (b) set-next       calls `TraceContextService.SetNext(tp)` right before the real call. Two IPC round trips per call,
//                     and Wails dispatches each request on its own goroutine, so concurrent calls read each other's slot
//                     (test: "set-next races under concurrency").
//  (c) request-scope  the per-call id is the binding's own HTTP request. The wrapper parks the traceparent in a slot,
//                     calls the generated function, which synchronously reaches `fetch`; a fetch interceptor moves the slot
//                     into `traceparent` / `x-omniview-op` headers of that one runtime request, for a Go asset middleware to
//                     read into the request context, which Wails carries into the bound method's `ctx`. No binding
//                     signature changes, one IPC per call. A *hit* means the headers were attached to the request that
//                     dispatches the call, not that Go read them. A call whose dispatching request did not get them is
//                     counted as a *miss*, never mis-parented: its fetch did not happen synchronously (a runtime change, a
//                     wrapper that awaits first), or the body took Wails' chunked path (>512 KiB), whose dispatching request
//                     is the last chunk, sent after an await.
//
// Recommended: (c), with the miss counter as its tripwire, and an upstream Wails request for a per-call header option on
// `Call.ByID` so the interceptor can go away.

import type { BindingOp } from './bindingTracer';

export type BindingCall = {
  readonly service: string;
  readonly method: string;
  readonly op: BindingOp;
  readonly traceparent: string;
};

export type AnyFn = (...args: unknown[]) => unknown;

export type TraceTransport = {
  readonly name: 'trailing-arg' | 'set-next' | 'request-scope' | 'none';
  /** Calls `fn` with `args`, carrying `call.traceparent` to Go. Must return exactly what `fn` returns (Wails' CancellablePromise). */
  invoke(call: BindingCall, fn: AnyFn, args: unknown[]): unknown;
};

export const noTransport: TraceTransport = {
  name: 'none',
  invoke: (_call, fn, args) => fn(...args),
};

// ---------------------------------------------------------------- (a) trailing argument

/** The carrier object Go decodes into `telemetry.Carrier{Traceparent string}`. */
export type Carrier = { readonly traceparent: string };

export function createTrailingArgTransport(): TraceTransport {
  return {
    name: 'trailing-arg',
    invoke(call, fn, args) {
      if (!call.op.carrier) {
        return fn(...args);
      }

      const carrier: Carrier = { traceparent: call.traceparent };
      return fn(...args, carrier);
    },
  };
}

// ---------------------------------------------------------------- (b) SetNext side call

export function createSetNextTransport(setNext: (traceparent: string) => unknown): TraceTransport {
  return {
    name: 'set-next',
    invoke(call, fn, args) {
      try {
        const p = setNext(call.traceparent) as { catch?: (f: () => void) => unknown } | undefined;
        p?.catch?.(() => undefined);
      } catch {
        /* telemetry must not alter the call */
      }

      return fn(...args);
    },
  };
}

// ---------------------------------------------------------------- (c) request scope (recommended)

export type FetchLike = (
  input: unknown,
  init?: { [k: string]: unknown; headers?: unknown },
) => unknown;
export type FetchHost = { fetch: FetchLike };

export const TRACEPARENT_HEADER = 'traceparent';
export const OP_HEADER = 'x-omniview-op';
/** Set on every request of Wails' chunked path (patches/@wailsio__runtime@3.1.0.patch, `sendChunked`). */
export const WAILS_CHUNK_HEADER = 'x-wails-chunk-id';

export type RequestScopeTransport = TraceTransport & {
  /** Wraps `host.fetch`; returns an uninstall function. Install before the first binding call. */
  installFetchInterceptor(host: FetchHost, isRuntimeUrl?: (url: string) => boolean): () => void;
  stats(): { hits: number; misses: number };
};

export function defaultIsRuntimeUrl(url: string): boolean {
  return url.includes('/wails/runtime');
}

function urlOf(input: unknown): string {
  if (typeof input === 'string') {
    return input;
  }

  if (input && typeof input === 'object') {
    const u = (input as { href?: unknown; url?: unknown }).href ?? (input as { url?: unknown }).url;
    if (typeof u === 'string') {
      return u;
    }
  }

  return String(input);
}

function mergeHeaders(headers: unknown, extra: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {};
  if (Array.isArray(headers)) {
    for (const [k, v] of headers as Array<[string, string]>) {
      out[k] = v;
    }
  } else if (headers && typeof (headers as { forEach?: unknown }).forEach === 'function') {
    (headers as { forEach(cb: (v: string, k: string) => void): void }).forEach((v, k) => {
      out[k] = v;
    });
  } else if (headers && typeof headers === 'object') {
    Object.assign(out, headers);
  }

  return Object.assign(out, extra);
}

function isChunked(headers: unknown): boolean {
  for (const k of Object.keys(mergeHeaders(headers, {}))) {
    if (k.toLowerCase() === WAILS_CHUNK_HEADER) {
      return true;
    }
  }

  return false;
}

/** `consumed`: headers attached to the dispatching request (a hit). `spent`: the call's runtime request was seen, without them. */
type Slot = { traceparent: string; op: string; consumed: boolean; spent: boolean };

export function createRequestScopeTransport(
  onMiss?: (call: BindingCall) => void,
): RequestScopeTransport {
  let pending: Slot | undefined;
  let hits = 0;
  let misses = 0;

  return {
    name: 'request-scope',
    invoke(call, fn, args) {
      const slot: Slot = {
        traceparent: call.traceparent,
        op: `${call.op.domain}.${call.op.name}`,
        consumed: false,
        spent: false,
      };
      const previous = pending;
      pending = slot;
      try {
        return fn(...args);
      } finally {
        pending = previous;
        if (slot.consumed) {
          hits++;
        } else {
          misses++;
          try {
            onMiss?.(call);
          } catch {
            /* an observer must not replace the binding's own result or exception */
          }
        }
      }
    },
    installFetchInterceptor(host, isRuntimeUrl = defaultIsRuntimeUrl) {
      const original = host.fetch;
      const intercepted: FetchLike = function (this: unknown, input, init) {
        const slot = pending;
        if (slot && !slot.consumed && !slot.spent && isRuntimeUrl(urlOf(input))) {
          if (isChunked(init?.headers)) {
            // The first chunk: the call is dispatched by the last one, after an await, which this slot cannot reach.
            slot.spent = true;
          } else {
            slot.consumed = true;
            init = {
              ...(init ?? {}),
              headers: mergeHeaders(init?.headers, {
                [TRACEPARENT_HEADER]: slot.traceparent,
                [OP_HEADER]: slot.op,
              }),
            };
          }
        }

        return original.call(this, input, init);
      };

      host.fetch = intercepted;
      return () => {
        if (host.fetch === intercepted) {
          host.fetch = original;
        }
      };
    },
    stats: () => ({ hits, misses }),
  };
}
