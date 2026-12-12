/**
 * The MCP relay's Wails binding for the host's AI Tools settings page.
 * It manages relay policy and can copy the bearer token to the clipboard.
 * Agent approvals use the isolated native consent window, not this binding.
 *
 * Plugin code runs in this realm and imports `@omniviewdev/runtime`, `/api`,
 * `/runtime` and `/models`, so a binding exported from any of them is a binding
 * every plugin can call. Import it from here, never from the runtime package,
 * and never share it through `shared_dependencies.ts` or the Vite plugin's
 * `SHARED_PACKAGES`.
 *
 * This keeps the calls out of the shared modules. It is not an access check:
 * the Go service cannot tell host code from plugin code in the same window.
 */
export * as McpRelayClient from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/mcprelay/servicewrapper';
