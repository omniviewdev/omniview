// Uncaught errors, unhandled rejections and React boundary catches → `ui.error` events + `omniview.ui.error.count`.
//
// Upstream-eligible fields: `omniview.ui.error.type` (closed enum), a scrubbed one-line message (≤200 chars, scrub.ts), a
// fingerprint of the top function names, the source, the surface and a host-attributed plugin id (`plugin_id`: the host's
// IngestFrontend keeps `omniview.plugin.id` for a plugin's own `plugin.<id>.*` records). The raw message, raw stack and
// component stack go only into `local` fields (data class `local`: the hub keeps them in the local store / issue bundles and
// strips them before any upload).

import type { PageEnv } from './env';
import type { Clock, Recorder } from './types';
import {
  ATTR,
  EVENT,
  isPluginId,
  LOCAL,
  METRIC,
  type ErrorSource as RegistryErrorSource,
  type UiErrorType,
} from './registry';
import { classifyBindingError } from './bindingTracer';
import { parseComponentNames, parseStackFunctions, scrubMessage, stackFingerprint } from './scrub';
import type { ContextManager } from './traceContext';

export type ErrorSource = RegistryErrorSource;

export type ErrorReport = {
  readonly errorType: UiErrorType;
  readonly fingerprint: string;
  readonly message: string;
  readonly source: ErrorSource;
  readonly surface: string;
  readonly pluginId?: string;
  readonly local: {
    readonly message: string;
    readonly stack: string;
    readonly componentStack?: string;
  };
};

export type ErrorReporterOptions = {
  readonly recorder: Recorder;
  readonly clock: Clock;
  readonly getSurface: () => string;
  readonly contexts?: ContextManager;
  /** Host module map: script URL → plugin id. URLs are read locally and never recorded. */
  readonly resolvePlugin?: (scriptUrl: string) => string | undefined;
  readonly dedupeMs?: number;
  readonly maxPerMinute?: number;
  /** Local listeners (Problems panel, report-a-problem draft). Receives the raw fields. */
  readonly onReport?: (report: ErrorReport) => void;
};

export type ErrorReporter = {
  report(
    thrown: unknown,
    source: ErrorSource,
    scope?: { pluginId?: string; componentStack?: string },
  ): ErrorReport | undefined;
  stats(): { reported: number; deduped: number; rateLimited: number };
};

const CHUNK_RE =
  /dynamically imported module|Importing a module script failed|Loading (?:CSS )?chunk \d+ failed|error loading dynamically imported/i;
const URL_IN_FRAME =
  /(?:\(|@|at\s)((?:https?|wails|file|omniview-plugin|blob):\/\/[^\s)]+?)(?::\d+){1,2}\)?\s*$/;

function readString(obj: unknown, key: string): string {
  try {
    const v =
      obj && typeof obj === 'object'
        ? (Object.getOwnPropertyDescriptor(obj, key)?.value ??
          (obj as Record<string, unknown>)[key])
        : undefined;
    return typeof v === 'string' ? v : '';
  } catch {
    return '';
  }
}

/** Built-in error constructor names (and the DOMException names the page meets) → `omniview.ui.error.type`. Any other name is `custom`. */
export const BUILTIN_ERROR_TYPES: Readonly<Record<string, UiErrorType>> = Object.freeze(
  Object.fromEntries<UiErrorType>([
    ['Error', 'error'],
    ['TypeError', 'type_error'],
    ['RangeError', 'range_error'],
    ['ReferenceError', 'reference_error'],
    ['SyntaxError', 'syntax_error'],
    ['URIError', 'uri_error'],
    ['EvalError', 'eval_error'],
    ['AggregateError', 'aggregate_error'],
    ['AbortError', 'abort_error'],
    ['NetworkError', 'network_error'],
    ['QuotaExceededError', 'quota_exceeded_error'],
    ['SecurityError', 'security_error'],
    ['NotAllowedError', 'not_allowed_error'],
    ['DataCloneError', 'data_clone_error'],
    ['ChunkLoadError', 'chunk_load_error'],
  ]),
);

export function errorTypeOf(thrown: unknown): UiErrorType {
  if (thrown === null || typeof thrown !== 'object') {
    return 'non_error';
  }

  const name = readString(thrown, 'name');
  const message = readString(thrown, 'message');
  if (CHUNK_RE.test(message)) {
    return 'chunk_load_error';
  }

  if (Object.hasOwn(BUILTIN_ERROR_TYPES, name)) {
    // `class X extends Error {}` inherits name 'Error': report the subclass as custom, not as a plain Error.
    let ctor: unknown;
    try {
      ctor = Object.getPrototypeOf(thrown)?.constructor;
    } catch {
      /* proxy trap */
    }

    // A native DOMException's constructor is `DOMException` whatever its `name` (AbortError, QuotaExceededError, …).
    const ctorName = typeof ctor === 'function' ? ((ctor as { name?: string }).name ?? '') : '';
    const builtin =
      typeof ctor !== 'function' ||
      ctor === Object ||
      ctorName === 'DOMException' ||
      Object.hasOwn(BUILTIN_ERROR_TYPES, ctorName);
    return builtin ? BUILTIN_ERROR_TYPES[name] : 'custom';
  }

  const app = classifyBindingError(thrown);
  if (app.errorType !== 'unknown') {
    return app.errorType;
  } // a binding's app error that nobody handled

  return thrown instanceof Error || name ? 'custom' : 'non_error';
}

export function pluginFromStack(
  stack: string,
  resolve: ((url: string) => string | undefined) | undefined,
): string | undefined {
  if (!resolve || !stack) {
    return undefined;
  }

  for (const line of stack.split('\n', 20)) {
    const m = URL_IN_FRAME.exec(line);
    if (!m) {
      continue;
    }

    const id = resolve(m[1]);
    if (id) {
      return id;
    }
  }

  return undefined;
}

export function createErrorReporter(opts: ErrorReporterOptions): ErrorReporter {
  const dedupeMs = opts.dedupeMs ?? 1000;
  const maxPerMinute = opts.maxPerMinute ?? 30;
  const lastSeen = new Map<string, number>();
  let windowStart = 0;
  let inWindow = 0;
  let reentrant = false;
  const st = { reported: 0, deduped: 0, rateLimited: 0 };

  return {
    report(thrown, source, scope) {
      if (reentrant) {
        return undefined;
      }

      reentrant = true;
      try {
        const errorType = errorTypeOf(thrown);
        const rawMessage = typeof thrown === 'string' ? thrown : readString(thrown, 'message');
        const rawStack = readString(thrown, 'stack');
        const fns = parseStackFunctions(rawStack);
        const comps = parseComponentNames(scope?.componentStack);
        const fingerprint = stackFingerprint(errorType, fns.length ? fns : comps);
        const claimed = scope?.pluginId ?? pluginFromStack(rawStack, opts.resolvePlugin);
        // The host refuses a whole record whose plugin_id is not a plugin id: one that is not is dropped, the error kept.
        const pluginId = isPluginId(claimed) ? claimed : undefined;
        const surface = opts.getSurface();

        const countAttrs: Record<string, string> = {
          [ATTR.UI_ERROR_TYPE]: errorType,
          [ATTR.ERROR_SOURCE]: source,
          [ATTR.UI_SURFACE]: surface,
        };
        if (pluginId) {
          countAttrs[ATTR.ATTRIBUTED_PLUGIN] = pluginId;
        }

        opts.recorder.count(METRIC.UI_ERROR_COUNT, 1, countAttrs);

        // The fingerprint groups one bug across plugins and sources; dedupe is per plugin and source, so one plugin's
        // error in a shared component cannot hide another plugin's (or another source's) report of it.
        const now = opts.clock.now();
        const dedupeKey = `${fingerprint}\u0000${pluginId ?? ''}\u0000${source}`;
        const prev = lastSeen.get(dedupeKey);
        if (prev !== undefined && now - prev < dedupeMs) {
          st.deduped++;
          return undefined;
        }

        if (now - windowStart >= 60_000) {
          windowStart = now;
          inWindow = 0;
        }

        if (++inWindow > maxPerMinute) {
          st.rateLimited++;
          opts.recorder.count(METRIC.TELEMETRY_DROPPED, 1, {
            [ATTR.TELEMETRY_REASON]: 'error_rate_limited',
          });
          return undefined; // not marked seen: no event went out, so a repeat once the window resets still reports
        }

        const report: ErrorReport = {
          errorType,
          fingerprint,
          message: scrubMessage(rawMessage),
          source,
          surface,
          pluginId,
          local: {
            message: rawMessage.slice(0, 2000),
            stack: rawStack.slice(0, 8000),
            componentStack: scope?.componentStack?.slice(0, 4000),
          },
        };
        const active = opts.contexts?.active()?.ctx;
        const local: Record<string, string> = {
          [LOCAL.ERROR_RAW_MESSAGE]: report.local.message,
          [LOCAL.ERROR_RAW_STACK]: report.local.stack,
        };
        if (report.local.componentStack) {
          local[LOCAL.ERROR_COMPONENT_STACK] = report.local.componentStack;
        }

        opts.recorder.event(
          EVENT.UI_ERROR,
          {
            ...countAttrs,
            [ATTR.ERROR_FINGERPRINT]: fingerprint,
            [ATTR.ERROR_MESSAGE]: report.message,
          },
          local,
          active ? { traceId: active.traceId, spanId: active.spanId } : undefined,
        );
        st.reported++;
        lastSeen.delete(dedupeKey); // re-inserted last: the oldest report is the one evicted
        lastSeen.set(dedupeKey, now);
        if (lastSeen.size > 256) {
          lastSeen.delete(lastSeen.keys().next().value!);
        }

        try {
          opts.onReport?.(report);
        } catch {
          /* a listener must not turn one error into two */
        }

        return report;
      } catch {
        return undefined;
      } finally {
        reentrant = false;
      }
    },
    stats: () => ({ ...st }),
  };
}

/** window `error` (capture: also failed <script>/<link> loads) and `unhandledrejection`. Returns the uninstaller. */
export function installGlobalErrorHandlers(env: PageEnv, reporter: ErrorReporter): () => void {
  const offError = env.on(
    'window',
    'error',
    (e: { error?: unknown; message?: string; target?: unknown; currentTarget?: unknown }) => {
      // A resource load failure arrives as an Event whose target is the element, with no `error`.
      if (e.target && e.currentTarget && e.target !== e.currentTarget && e.error === undefined) {
        reporter.report({ name: 'Error', message: 'resource failed to load' }, 'resource');
        return;
      }

      reporter.report(e.error ?? e.message ?? 'unknown', 'window');
    },
    { capture: true },
  );
  const offRejection = env.on('window', 'unhandledrejection', (e: { reason?: unknown }) => {
    reporter.report(e.reason, 'rejection');
  });
  return () => {
    offError();
    offRejection();
  };
}

export type BoundaryScope = {
  /** The plugin whose placement the boundary holds, from the host's own record of what it drew; never the plugin's word. */
  readonly pluginId?: string;
  /** Which boundary caught it: the root (`root_boundary`), a placement (`placement`), or another (`boundary`). */
  readonly source?: Extract<ErrorSource, 'boundary' | 'root_boundary' | 'placement'>;
};

/**
 * Framework-agnostic boundary hook: pass the result as React's `onError`/`componentDidCatch` (or PlacementBoundary's
 * `onError`). The host supplies `pluginId` from the placement it rendered, never the plugin.
 */
export function boundaryReporter(
  reporter: ErrorReporter,
  scope: BoundaryScope = {},
): (error: unknown, info?: { componentStack?: string | null }) => void {
  return (error, info) => {
    reporter.report(error, scope.source ?? 'boundary', {
      pluginId: scope.pluginId,
      componentStack: info?.componentStack ?? undefined,
    });
  };
}
