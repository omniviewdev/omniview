/**
 * The crash notice service's Wails binding, for the host window's own notice only.
 *
 * Plugin code runs in the main window's realm and imports `@omniviewdev/runtime`, `/api`, `/runtime` and `/models`, so a binding exported from any of them is a binding every plugin can call. This one sends crash summaries
 * and removes crash reports. Import it from here, never from the runtime package, and never share it through the loader's shared modules (`ui-next/plugins/loader/shared.ts`). It is not an access check: the Go service cannot tell
 * host code from plugin code in the same window.
 */
export * as CrashNoticeBinding from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/telemetry/crashsend/binding';
