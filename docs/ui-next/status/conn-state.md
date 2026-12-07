# Status: connection reachability (ticket "Show an unreachable connection as unreachable, not Connected")

- Agent: ConnState
- Goal: a connection whose server stops answering is shown as Not responding (with the reason and since when) and shows Connected again by itself when the server returns.
- Worktree: `~/omniview/workspaces/conn-state/omniview` (development workspace `conn-state`, MCP port 9211)
- Branch: `fix/connection-reachability`

## Cause

The host's readiness (`GetConnectionStatus`, SDK `ConnectionReadinessProvider`) reports only what the plugin registered and never probes the network, so a connection stays CONNECTED after its server goes away. Nothing asked again: the runtime's readiness store (`connectionReadiness.ts`) checked once per mount and on window focus, and the host's connection store (`ui-next/plugins/host/connections/store.ts`) only re-read the host's list.

## Change

- Runtime `connectionReadiness.ts`: while a page uses a connection that is connected, it is probed with `CheckConnection` every 30 s; a probe that fails twice in a row publishes what it found (`error`, `unauthorized`, `forbidden`, with the plugin's line); a lost connection is probed with 5 s, 10 s, 20 s, 40 s, 60 s waits until it answers. No probe while the window is hidden, the plugin is unavailable, or an operation runs.
- Host `connections/store.ts`: the same rule for every connection the host lists as connected (the window's chrome: the scope lane's picker, Home, the palette). The state becomes `unreachable` ("Not responding", role `error`) or the class of the answer, with `reason` and `since`.
- Shell `ScopeLane.tsx`: the connection face shows the kit's `Status` for a state that is not healthy, with the reason in its tip. A healthy state shows nothing extra.

## Backend catalog

- TANGENTIAL, `backend/pkg/plugin/resource/controller.go:975` (`connectionState`) and `plugin-sdk/pkg/resource/v2/domain.go:497` (`ConnectionReadinessProvider`): readiness never probes health, so every window and the runtime probe on their own (two probe streams for a connection a page shows: the runtime's and the host store's). A host-side monitor (one probe per connection, with this backoff, sent as the existing `connection/status` event with a state) would remove the polling from the UI. Interim: the two probes in the UI.
- TANGENTIAL, `plugin-sdk/pkg/types/connection.go:289` (`ConnectionStatusCode`): no code for "server does not answer"; the Kubernetes plugin returns `ERROR` for a refused connection or a timeout (`connection_provider.go`, `checkConnection`), so the UI treats any unclassified probe failure as unreachable.

## Dev tools

- `.local/proxy.sh start|stop` (in the workspace): a socat proxy to the real API server, the stand-in for a stopped cluster; kubeconfig `.local/load-lab.json` points at it.

## NOT verified

macOS and Windows; a server that blackholes packets (the probe timeout path is covered by unit tests only); more than one window.
