// The telemetry a plugin's page records through: `telemetry()` of `@omniviewdev/runtime/ui/v2`.
//
// The host gives each plugin page its own handle when the page loads (`ui-next/plugins/loader/importBundle.ts`). The handle records only the spans, events and
// metrics the `telemetry.ui` block of the plugin's manifest declares, under `plugin.<id>.<name>`, with the declared attributes and each value within its
// declared enum, range or bool. The host stamps the plugin id and limits the rate. A name or value the manifest does not declare is dropped and counted;
// it never throws. Outside a plugin's page (a host window that imports this entry) the handle records nothing.

/** An attribute value: the manifest declares an enum string, an integer in a range, or a bool. */
export type PluginTelemetryValue = string | number | boolean;

/** The attributes of one record, by their full `plugin.*` key. */
export type PluginTelemetryAttrs = Readonly<Record<string, PluginTelemetryValue>>;

/** A span that has begun: `end` records it once, and a later call does nothing. */
export type PluginTelemetrySpan = { end(failed?: boolean, attrs?: PluginTelemetryAttrs): void };

/** The whole telemetry surface of a plugin's page. */
export type PluginTelemetry = {
  /** The plugin this handle records for, as the host loaded it. */
  readonly pluginId: string;
  startSpan(name: string, attrs?: PluginTelemetryAttrs): PluginTelemetrySpan;
  recordSpan(
    name: string,
    attrs: PluginTelemetryAttrs,
    startMs: number,
    endMs: number,
    failed: boolean,
  ): void;
  count(name: string, inc?: number, attrs?: PluginTelemetryAttrs): void;
  observe(name: string, value: number, attrs?: PluginTelemetryAttrs): void;
  event(name: string, attrs?: PluginTelemetryAttrs): void;
};

const NO_SPAN: PluginTelemetrySpan = Object.freeze({ end: () => undefined });

/** A handle that records nothing. */
export const noTelemetry: PluginTelemetry = Object.freeze({
  pluginId: '',
  startSpan: () => NO_SPAN,
  recordSpan: () => undefined,
  count: () => undefined,
  observe: () => undefined,
  event: () => undefined,
});
