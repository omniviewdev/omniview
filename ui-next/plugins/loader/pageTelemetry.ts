import {
  noPluginTelemetry,
  type PluginTelemetry,
  type PluginTelemetryManifest,
} from '../../telemetry/pluginAttribution';

// The telemetry a plugin's page is given (`telemetry` on its owner runtime, importBundle.ts; plans/04 section 2.7): the window's own recorder, scoped to the
// plugin by `forPlugin` (telemetry/pluginAttribution.ts) from the `telemetry.ui` block of the plugin's manifest as the host holds it. The plugin id is the
// loader's, the plugin's page never names it, and the handle records nothing once its load is withdrawn. ui-next/main.tsx gives the issuer when the window's
// telemetry starts; until then, and in a window without it, a page gets a handle that records nothing.

/** Issues a plugin's telemetry from its manifest's `telemetry.ui` block: `UiTelemetry.forPlugin`. */
export type PageTelemetryIssuer = (
  pluginId: string,
  manifest: PluginTelemetryManifest | undefined,
) => PluginTelemetry;

let issuer: PageTelemetryIssuer | undefined;

/** Called once by the window that starts telemetry. Answers the call that takes it back. */
export function providePageTelemetry(issue: PageTelemetryIssuer): () => void {
  issuer = issue;
  return () => {
    if (issuer === issue) {
      issuer = undefined;
    }
  };
}

/** The `telemetry.ui` block of a manifest the host gives (`PluginMeta.telemetry`), or undefined: anything that is not an object declares nothing. */
export function telemetryBlockOf(meta: unknown): PluginTelemetryManifest | undefined {
  const telemetry: unknown =
    typeof meta === 'object' && meta !== null ? Reflect.get(meta, 'telemetry') : undefined;
  const ui: unknown =
    typeof telemetry === 'object' && telemetry !== null ? Reflect.get(telemetry, 'ui') : undefined;
  return typeof ui === 'object' && ui !== null ? ui : undefined;
}

/** A handle that passes nothing on once `signal` (the page's load) is aborted. */
function withinLoad(telemetry: PluginTelemetry, signal: AbortSignal): PluginTelemetry {
  const live = (): boolean => !signal.aborted;
  return Object.freeze({
    pluginId: telemetry.pluginId,
    startSpan(name, attrs) {
      const span = telemetry.startSpan(name, attrs);
      return Object.freeze({
        end(failed?: boolean, more?: Parameters<typeof span.end>[1]) {
          if (live()) {
            span.end(failed, more);
          }
        },
      });
    },
    recordSpan(name, attrs, startMs, endMs, failed) {
      if (live()) {
        telemetry.recordSpan(name, attrs, startMs, endMs, failed);
      }
    },
    count(name, inc, attrs) {
      if (live()) {
        telemetry.count(name, inc, attrs);
      }
    },
    observe(name, value, attrs) {
      if (live()) {
        telemetry.observe(name, value, attrs);
      }
    },
    event(name, attrs) {
      if (live()) {
        telemetry.event(name, attrs);
      }
    },
  } satisfies PluginTelemetry);
}

/**
 * The telemetry of one load of a plugin's page. A failure to issue it (an id the recorder refuses) leaves the page a handle that records nothing: telemetry
 * never stops a page from loading.
 */
export function pageTelemetry(
  pluginId: string,
  manifest: PluginTelemetryManifest | undefined,
  signal: AbortSignal,
): PluginTelemetry {
  let issued: PluginTelemetry;
  try {
    issued = issuer?.(pluginId, manifest) ?? noPluginTelemetry(pluginId);
  } catch {
    issued = noPluginTelemetry(pluginId);
  }

  return withinLoad(issued, signal);
}
