# Status: view-loading (chrome first, load only the data region, no layout shift)

- Goal: on a kind switch the header, search, filters, selection lane, table header and footer lane are on screen at once and never move; only the rows are a loading state; a revisited list may show its last rows after the first paint.
- Worktree `~/omniview/wt/view-loading-dev`, branch `feat/view-loading-states` (host); plugin branch `ui-next/view-loading-states`. Plugin-author doc: `docs/ui-next/loading-states.md`. Rows MNR-T17 and MNR-D11 in `optimisations.md`.

## Finding

The host list page drew its filter toolbar only once the source was readable, the selection lane only with rows, and the skeleton replaced the table header, so on a kind switch the toolbar (28 px), the Delete lane (28 px) and the real header arrived with the rows and moved the table 85 px. A revisit flashed "data is stale" for a frame (plugin). Rows lead with a 20 px tile, so real rows are 28 px; the table's probe and the placeholders read 24 px.

## Decisions

- One toolbar. `FilterListToolbar` is mounted from the first frame with `pending`; the kit's `DataView` provides pending to `SearchField` and `ListFilterBar` (context), so plugin authors pass nothing. The search takes a draft while pending and applies it when the rows land; focus and draft survive. One name, `pending`, across `DataTable`, `SearchField` and `ListFilterBar`; the footer uses `withoutCount`.
- The selection column is kept while rows load or are read again, from what the page offered when it was last ready (`ui-next/page/offered.ts`: a fact per list, keyed by plugin, generation, connection, page and scope; 48 lists; no rows). A first visit in a session has no memory and the column arrives with the rows.
- Rows: a kit `lead` column makes rows as tall as the tile (28 px), so the probe, the placeholders and the virtualizer agree.
- No row cache and no service worker (reasons and the condition for revisiting in `loading-states.md`). The cache that was built (rows per list, fenced by generation and connection, shown one frame after the first paint) measured as a wash: first paint the same, rows 20 to 60 ms earlier, settle 45 to 210 ms later (16 runs, homelab, load 19 to 33).
- `LoadingRegion` is not in this change (no consumer); a stacked change gives it detail pages.

## Backend catalog

- **TANGENTIAL** (plugin contract): the selection column of a first visit. Whether a list page offers selection is known only when its rows are (the plugin's `deleteTarget` is built from the rows and the catalog's `delete` capability, both after the first frame), so the column and its 44 px of header shift arrive with the rows once per list per session. Fix: a static declaration on the list page entry (for example `ListPageV1.selection: 'resources'`) that the host reads before any data, with the plugin declaring it per kind. Location: `ui-next/plugins/contract/v1.ts` (host) and the plugin's `ui/src/contract/v1.ts`, `kinds/useKindPage.ts`. Interim: the per-list memory above (`offered.ts`).

## Re-verification on the final build (workspace view-loading-2, homelab, load 15 to 20)

Cold (first visit of a kind in the session) and revisit, frame by frame:
- Header block, toolbar, body and footer: 0 frames moved on every switch (the toolbar no longer grows: selection commands live in the footer since #961).
- Revisit (page kept alive): table header columns 0 px, except 8 px on Deployments, Pods and ReplicaSets when the rows arrive and the column widths are planned from them.
- Cold: the table header columns move once when the rows arrive. The selection column (about 44 px, no memory of the page on a first visit) and the column widths, which the table plans from the rows (the Name column takes the width its text needs: up to a thousand pixels for the columns after it). Not fixed here: the placeholder table cannot know the widths; a fix is a table-fit change (plan the placeholder like the loaded table from the declared widths) or a persisted width per list. Recorded as open.

## Measurements (homelab, 208 pods, native WebKit, Xvfb 1440x900; shared machine, load average 19 to 33, `uptime` before and after each series in the run logs)

Harness: `status/view-loading/measure-kind-switch.js` (frame-by-frame boxes of the header block, toolbar, table header, body and footer and the x of every table header against the final ones; WebKit has no layout-shift entries). Times in ms from the click.

Layout shift, cold switches before (main) and after, one run each series: body shift 85 px for 4 to 727 frames before, 0 px after on revisits; first visits still move once (below).

| Switch (revisit, medians of 8 to 16 runs) | Chrome on screen | First rows | Final rows |
|---|---|---|---|
| DaemonSets, no retained rows (n 9) | 141 (range 90 to 247) | 303 (251 to 409) | 303 |
| DaemonSets, retained rows shown (n 7) | 126 (100 to 242) | 281 (202 to 526) | 349 (310 to 720) |
| Deployments, no retained rows (n 3) | 170 (107 to 180) | 534 (446 to 557) | 534 |
| Deployments, retained rows shown (n 13) | 143 (105 to 246) | 473 (416 to 718) | 742 (611 to 899) |

Reading it: the retained rows never delay the first paint (chrome at 126 to 143 ms with them, 141 to 170 without), they bring rows 20 to 60 ms earlier on a LAN cluster whose backend answers a revisit in about 300 ms, and they cost 45 to 210 ms of settle time because the fresh rows replace them (rows are new objects). On this cluster the cache is a wash; it can only win where the backend is slower than mounting the rows. A keep-alive page (the last five) never uses it: those pages come back as they were. The runs are grouped by whether the retained state showed (`Refreshing…` in the footer in the frame sequence), because the on/off toggle of the harness (a local edit that reads `window.__vlNoRetain`) did not take effect on every run. A delay of the data calls was not usable: wrapping `fetch` for `OpenSourceView`, `Enumerate` and `SyncSourceView` did not delay them on this build.

First visits: Nodes cold shows the toolbar growing by 28 px and the selection column arriving with the rows (no memory yet); a revisit with memory does not.

Row height: placeholder `tr` 28 px, real `tr` 28 px, probe 28 px after (24, 28, 24 before).

The per-list memory holds no rows (a few action labels per list).

## Verification run on the final tree

Kit `verify`: `generate:check`, `typecheck` and `lint:css` pass; 7 tests fail under load or by time zone and do not touch this change (the vocabulary guard times out at 5 s and passes with 60 s; LogView and comparator counts time out; Markdown; two DST age walks); `ListFilterBar` "discloses clipped plain field names" fails the same on origin/main. Page and PluginHost suites pass. Root `pnpm test` is red here for tests unrelated to this change.

## Not verified

The probes with `FONT_DELAY_MS=40` and the Pods cluster check (no quiet machine); Chromium; macOS; Windows; 1280x800 pixels; other plugins (fixture tests only).

## Dev tools

- `status/view-loading/measure-kind-switch.js`: body of an async function for the MCP `js_eval` tool; replace `__KIND__`, `__DELAY__`, `__FORGET__`.
