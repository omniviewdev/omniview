# Status: view-loading (chrome first, load only the data region, no layout shift)

- Goal: on a kind switch the header, search, filters, selection lane, table header and footer lane are on screen at once and never move; only the rows are a loading state; a revisited list may show its last rows after the first paint.
- Worktree `~/omniview/wt/view-loading-dev`, branch `feat/view-loading-states` (host); plugin branch `ui-next/view-loading-states`. Plugin-author doc: `docs/ui-next/loading-states.md`. Rows MNR-T17 and MNR-D11 in `optimisations.md`.

## Finding

The host list page drew its filter toolbar only once the source was readable, the selection lane only with rows, and the skeleton replaced the table header, so on a kind switch the toolbar (28 px), the Delete lane (28 px) and the real header arrived with the rows and moved the table 85 px. A revisit flashed "data is stale" for a frame (plugin). Rows lead with a 20 px tile, so real rows are 28 px; the table's probe and the placeholders read 24 px.

## Decisions

- One toolbar. `FilterListToolbar` is mounted from the first frame with `pending`; the kit's `DataView` provides pending to `SearchField` and `ListFilterBar` (context), so plugin authors pass nothing. The search takes a draft while pending and applies it when the rows land; focus and draft survive. One name, `pending`, across `DataTable`, `SearchField`, `ListFilterBar`, `CollectionFooter`.
- The selection column and lane are recalled per list from what the page offered when it was last ready (`recallOffered`), never predicted from what the host could offer any page. A first visit has no memory and the column appears with the rows.
- Rows: a kit `lead` column makes rows as tall as the tile (28 px), so the probe, the placeholders and the virtualizer agree.
- Retained rows (`ui-next/page/retained.ts`): entries hold rows, `complete` and the evidence (no source). Keyed and fenced by plugin generation and connection, cleared on connection removal and generation change. Shown one frame after the first paint, only while the source is loading, its evidence is neither unavailable nor denied, and its key is pending, the same, or it has received nothing. No menu, header command, outlet, selection or delete on them.
- Service worker rejected, with the platform-independent reasons first (calls are RPC POSTs with call ids; rows are events; a URL cache replays mutations and skips connection and epoch fencing). See `loading-states.md`.
- `LoadingRegion` is not in this change (no consumer); a stacked change gives it detail pages.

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

Cache memory: 20,000 row objects of a Pod-like shape are 13.5 MB in Node, held by the plugin whether or not the cache holds them; an entry is the array of references, 156 KB at the cap, and nothing else (no source, no closure).

## Not verified

Other plugins (fixture tests only); Chromium; macOS and Windows; 1280x800 pixels; the retained state on screen (it lasts under 300 ms and keep-alive pages hide it; seen in the frame sequence of the harness and in tests, not in a screenshot); a kind without Delete on screen (a test covers a page without recalled actions); the Pods cluster check; probes with `FONT_DELAY_MS=40`.

## Dev tools

- `status/view-loading/measure-kind-switch.js`: body of an async function for the MCP `js_eval` tool; replace `__KIND__`, `__DELAY__`, `__FORGET__`.
