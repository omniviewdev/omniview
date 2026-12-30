/**
 * The report service's Wails binding, for the Report a problem window only.
 *
 * Plugin code runs in the main window's realm and imports `@omniviewdev/runtime`, `/api`, `/runtime` and `/models`, so a binding exported from any of them is a
 * binding every plugin can call. This one reads the logs and traces a person is about to share. Import it from here, never from the runtime package, and never share
 * it through the loader's shared modules (`ui-next/plugins/loader/shared.ts`).
 *
 * This keeps the calls out of the shared modules. It is not an access check: the Go service cannot tell host code from plugin code in the same window. What keeps
 * plugin code out of the window that shows the draft is that the window loads none (`window.imports.test.ts`).
 */
export * as ReportBinding from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/telemetry/hub/report/binding';

/** The slowness capture's calls live on the telemetry binding, the one the page already holds; they are listed here so that the window has one place it reads bindings from. */
export * as TelemetryBinding from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/telemetry/telemetrybinding';
