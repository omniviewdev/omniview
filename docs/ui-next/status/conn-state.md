# Status: connection reachability (ticket "Show an unreachable connection as unreachable, not Connected")

- Agent: ConnState
- Goal: a connection whose server stops answering is shown as Not responding (with the reason and since when) and shows Connected again by itself when the server returns.
- Worktree: `~/omniview/workspaces/conn-state/omniview` (development workspace `conn-state`, MCP port 9211)
- Branch: `fix/connection-reachability`

## Cause

The host's readiness (`GetConnectionStatus`, SDK `ConnectionReadinessProvider`) reports only what the plugin registered and never probes the network, so a connection stayed CONNECTED after its server went away. Nothing asked again.

## Change

- Host Go, `backend/pkg/plugin/resource/connection_health.go`: one monitor entry for each started connection (not for each window or page). It calls the plugin's `CheckConnection` every 30 s with a 10 s deadline, one call at a time. The second failed check in a row marks the connection lost: `connectionState` then reports FAILED with the public error (503 "Source unavailable", or 401/403) and `readinessSince`, and the existing `connection/status` event is sent with that error and `since`. A lost connection is checked after 5, 10, 20, 40, then every 60 s; the first healthy check sends CONNECTED. A check a window asks for counts as one more sample. A stop, a failed start, a removed connection and an unloaded plugin remove the entry.
- Windows only consume the event and the list: the host store reads `readinessSince`; the runtime readiness store already maps the event. No UI polling.
- Shell `ScopeLane.tsx`: the connection face shows the kit's `Status` for a state that is not healthy, with the reason in its tip; the picker row leads with "Since HH:MM".

Cost: 2 `CheckConnection` calls a minute for each started connection, whatever the number of windows. Detection latency, worst case, from the moment the server stops: refused, 30 s + about 0 s + 5 s = 35 s; packets dropped, 30 s + 10 s deadline + 5 s + 10 s = 55 s.

## Not done: a start that failed because the server was down

A connection whose start failed (FAILED with a 503 reason) is not started again by itself: the host has no client for it, so there is nothing to check, and starting it again on a timer would create clients and credentials prompts the person did not ask for. It recovers with a click on the connection or Retry. Ticket filed under the epic.

## Backend catalog

- TANGENTIAL, `omniview-plugin-kubernetes/pkg/plugin/resource/connection_provider.go` (`checkConnection`): the check is one `GET /apis`. A plugin that sees watch or informer errors could report loss sooner than the 30 s interval; the host monitor has no input for that yet.
- TANGENTIAL, `plugin-sdk/pkg/types/connection.go:289` (`ConnectionStatusCode`): no code for "server does not answer"; the Kubernetes plugin answers `ERROR`, so every unclassified failed check is read as unavailable.

## Dev tools

- `.local/proxy.sh start|stop` (in the workspace): a socat proxy to the real API server, the stand-in for a stopped cluster; kubeconfig `.local/load-lab.json` points at it. `iptables`-style packet drop was not available, so the dropped-packet latency is from the deadline arithmetic and the Go test, not measured live.

## NOT verified

macOS and Windows; a server that blackholes packets live.

## Log

- 2026-12-07: probes first in the UI, then moved to the host monitor after review; start of a lost connection keeps the loss; window samples are fenced to the entry they asked and events are ordered.
- 2026-12-07: PR https://github.com/omniviewdev/omniview/pull/958. Go `TestHealth*` (race), host and runtime vitest, tsc and eslint pass; native WebKit loss, focus-first path and recovery seen live. CI: see the PR.
- Open: a failed discovery clears the list and with it the monitor entries (`pruneStartFailuresLocked`), so a preserved started client is not watched until its next start; ticket filed.
