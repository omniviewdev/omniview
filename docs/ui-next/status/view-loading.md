# Status: view-loading (chrome first, load only the data region, no layout shift)

- Goal: on a kind switch the header, search, filters, table header and footer are on screen at once and never move; only the rows are a loading state; a revisited list shows its last rows at once.
- Worktree: `~/omniview/wt/view-loading-dev`; branch `feat/view-loading-states` (host), `ui-next/view-loading-states` (Kubernetes plugin).
- Docs for plugin authors: `docs/ui-next/loading-states.md`. Must-not-regress rows MNR-T17 and MNR-D11 added to `optimisations.md`.

## Finding

The kit already drew the mock's skeleton, but the host list page drew the filter toolbar only once the source was readable, and the skeleton replaced the table header, so the toolbar (28 px) and a Delete lane (28 px) and the real header appeared when the rows did: the body moved 85 px. A revisit flashed "data is stale" for a frame. The cause is in `ui-next/page/ListPage.tsx` (toolbar gated on a readable scope; selection lane gated on rows) and the kit's `DataView` loading body (`LoadingBody`, a table-less skeleton).

## Decision: cache layer

Service worker rejected: `navigator.serviceWorker.register()` throws in the app ("script URL whose protocol is either HTTP or HTTPS"; the page is `wails:`), and every plugin call is a POST to `/wails/runtime` with a call id. A host-page cache keyed by plugin, connection, page and scope (`ui-next/page/retained.ts`) knows what a list is: 12 lists, 20,000 rows, memory only, one connection at a time, rows kept by reference. It adds no query-client entry (MNR-D8 holds).

## Measurements (homelab, 208 pods, WebKit native, Xvfb 1440x900, load average 33 to 45 on a shared machine)

Harness: `docs/ui-next/status/view-loading/measure-kind-switch.js` (below). Times are ms from the sidebar click.

| Switch | Chrome (header, toolbar, table header) before / after | First rows before / after | Body shift before / after |
|---|---|---|---|
| Pods, cold | 374 (title) and 15,952 (toolbar, header) / 349 | 15,952 / 11,413 | 85 px for 727 frames / 0 |
| Deployments, cold | 393 and 1,211 / 198 | 1,211 / 3,566 | 85 px / 0 |
| DaemonSets, cold | 204 and 725 / 244 | 725 / 746 | 85 px / 0 |
| StatefulSets, cold | 235 and 628 / 211 | 628 / 743 | 85 px / 0 |
| Pods, revisit | 123 and 718 / 1,011 | 718 / 1,011 | 85 px / 0 |
| Deployments, revisit | 422 and 1,468 / 516 | 1,468 / 516 | 85 px / 0 |
| DaemonSets, revisit | 735 and 1,348 / 317 | 1,348 / 317 | 85 px / 0 |

Revisits drew an error body ("data is stale", one frame) before and draw none after. Cold first-row times are the cluster's and the machine's load (Pods 6.5 s on an earlier idle run before, 11.4 s after under load 33): the change does not touch the read. Long frames (over 50 ms) and DOM mutations per switch are within the noise (before 3 to 11 and 59 to 251; after 3 to 11 and 62 to 259). WebKit reports no layout-shift or long-task entries, so shift is the bounding boxes of the header block, toolbar, table header, body and footer compared in every frame (`requestAnimationFrame`) with their final boxes. Render commits were not counted (no profiler build): DOM mutations stand in for them.

Cache memory: not measured in the engine. Bound by construction: at most 20,000 rows held by reference; the arrays cost one pointer a row, and the objects stay alive as long as an entry holds them [INFERENCE: tens of MB at the cap].

Artificial backend delay: delaying only the `OpenSourceView`, `Enumerate` and `SyncSourceView` calls by patching `window.fetch` (as `measure-kind-switch.js` does with its `DELAY` parameter) made the page report "No connections" on this build and could not be used; the cluster's own cold read (1 to 16 s) was slow enough to show the loading state, so no delay was used.

## Not verified

Other plugins (only the fixture tests and Kubernetes); Chromium; macOS and Windows; 1280x800 pixels; a live rows update while a retained list is shown; cache memory in the engine; the host cluster check (`scripts/ui-next-pods`) and the kit and shell probes.

## Dev tools

- `docs/ui-next/status/view-loading/measure-kind-switch.js`: async function body for the MCP `js_eval` tool; replace `__KIND__` and `__DELAY__`.
