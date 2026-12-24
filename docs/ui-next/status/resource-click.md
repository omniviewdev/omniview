# Resource click to detail

2026-12-20 — Reduce cold detail latency without speculative reads. Host `../worktrees/resource-click` (`wip/resource-click`, base 011799383); Kubernetes `../worktrees/resource-click-k8s` (`wip/resource-click-next`, base 676d4d68).

## Backend catalog

2026-12-20 — TANGENTIAL: Kubernetes `pkg/plugin/resource/resourcers/base.go:724` waited on client-go's 100 ms polling interval. Wait on the handler registration's completion channel, not the shared informer's readiness. Keep the context deadline. Host `backend/pkg/plugin/resource/source_view.go:1373` now expedites the first one-record snapshot end. Previously the row arrived alone and waited another batch interval before it could display. Browser pages can advance their shared bare notice to 16 ms; private pulls, ordering and byte budgets remain. No UI workaround.

## Dev tools

2026-12-20 — Production browser server, kind-kind, Chromium 1440×900, CDP 4× CPU slowdown, GOMAXPROCS=2, fresh host per build, same plugin assets, matched Go overlays for baseline. Blocked marketplace downloads and compared installed binaries after runs: auto-update replaced a local binary in an earlier run, excluded. Playwright opened three distinct rows per kind with Back between clicks. Measured captured click to first animation frame containing a detail section, not compositor presentation. Each click issued ResolveTarget and Open. Load averages baseline 26.79/42.08/38.75, candidate 22.69/42.49/38.81. Small sample on a busy shared machine, not a percentile gate.

| ms in click order | Baseline | Candidate | Candidate without CDP slowdown |
|---|---|---|---|
| Pod | 398, 357, 342 | 196, 187, 266 | 79, 81, 82 |
| Deployment | 344, 385, 359 | 337, 265, 241 | 82, 82, 82 |

Visible skeleton lines in 6/6 baseline clicks, 0/6 candidate. Sync start to first Pull fell from 121–126 ms to 29–60 ms; candidate received snapshot and end together. No priority change. CDP median task time 178 → 223 ms and script time 88 → 115 ms across click samples (includes automation overhead). Net JS heap delta 3.22 → 3.12 MB is not allocation volume. No evidence of CPU or allocation savings. Normal renderer load averages 26.14/40.94/38.42. Native WKWebView and large remote clusters not verified.

2026-12-20 — `ovperf local snapshot --runtime-dir "$(realpath "$runtime")" --min-samples 1` read live diagnostics. Binding and interaction SLIs returned no data; timings above came from browser fetch and frame instrumentation. Suggested ovperf improvements:

- Canonicalize macOS `/var` versus `/private/var` before directory identity comparison. Preserve identity validation.
- Distinguish missing instrumentation from zero observations. Add a local click-to-first-detail SLI with trace phases for resolve, open, handler sync, queue wait, notification, pull, and render. Separate active work from blocked time.
- Attach CPU restriction, actual host/plugin build IDs, update events, cold versus reused reads, visible skeleton frames and per-process allocation samples to comparisons. Warn on binary drift and insufficient samples.

2026-12-20 — Targeted Go delivery, source view, informer lease, resource and scope tests passed. Reviewed browser screenshots for both detail views. No PR or native run.

## Second pass: where the remaining time goes

2026-12-20 — In the 265 ms Deployment sample, ResolveTarget started at 21 ms, Open at 73 ms, Sync at 101 ms, first Pull returned at 152 ms, content frame at 265 ms. The concurrent 104 ms acknowledgement Pull was not blocking the content. Browser Resource Timing on a later 128 ms click put the acknowledgement response at 74 ms but its JS continuation at 125 ms. Binding wall time includes main-thread contention.

2026-12-20 — `go tool pprof -top -cum` on the browser server during navigation (5 s, load 35.20/37.99/37.50): SDK `Client.Catalog` accounted for 43% of sampled host CPU. A separate `allocs` delta over six clicks and Back navigations (load 28.08/35.84/36.73) included 1,102 MiB of host allocations, 69% under `Client.Catalog`, 58% under background inventory. These stacks overlap. Not per-click costs. CDP CPU sampling also showed focus, table measurement and layout, including Back navigation. ovperf should separate transport response, JS callback, first committed content and actual presentation; attribute background work separately.

2026-12-20 — First healthy single-record publication now drains with the event batch rather than waiting for the next frame. Live changes remain frame-coalesced. The tab remembers its last visual at commit without a render-phase update. Source admission rechecks the requested type after whole-catalog validation. Pending inventory pages yield on that route for 100 ms at most once per 500 ms; active work, catalog checks and other routes continue.

Alternating candidate / previous / candidate / previous on the same plugin and fresh host processes. One-minute loads 14.68, 13.47, 12.56, 11.70. Six samples per kind and build at 4×. Previous here means the first pass, not the original unoptimized build. Normal renderer candidate at load 12.00, three per kind.

| Median ms | Previous | Candidate | Previous first Pull return to frame | Candidate first Pull return to frame | Candidate normal CPU |
|---|---:|---:|---:|---:|---:|
| Pod | 163.5 | 164 | 78 | 61 | 78 |
| Deployment | 133.5 | 124.5 | 64.5 | 54.5 | 74 |

No visible skeleton on the 12 constrained candidate clicks. No demonstrated total Pod improvement or isolated inventory speedup. Do not attribute the difference from the earlier 265 ms sample solely to code. The largest remaining backend cost is repeated catalog transport and validation across separate admissions; a revision alone cannot establish equivalent content or permission. Targeted Go resource tests, 261 runtime tests and 149 UI tests passed. Production browser server rebuilt and both detail views inspected. Not verified in WKWebView.

## SDK catalog transport

2026-12-20 — SDK worktree `../worktrees/resource-click-sdk` (`wip/resource-click`, v0.54.0). Both host and Kubernetes builds selected this local SDK explicitly through separate effective modfiles. Published dependencies are unchanged. Release the SDK and update both consumers to ship the optimization.

The provider checks the live connection for every ordinary observation. A repeat response can confirm the exact immutable projection, not just its revision. Each endpoint retains at most one snapshot. A route change, new snapshot, refresh or legacy peer uses the full path. No frontend caching or speculative reads.

`GOWORK=off GOMAXPROCS=2 go test ./pkg/resource/v2/plugin -run '^$' -bench '^BenchmarkCatalogTransport$' -benchtime=200ms -count=2` in the SDK. In-process gRPC, 150 types with five operations and two constraints each. One-minute load 114.27. Both endpoints included. Body bytes exclude metadata and framing.

| Per observation | Full | Confirmed |
|---|---:|---:|
| Time | 18.58–29.55 ms | 0.185–0.273 ms |
| Protobuf response | 38,021 B | 2 B |
| Allocations | 58,412–58,413 | 236 |
| Allocated bytes | 3.15–3.16 MB | 0.192 MB |

Matched host profiles, three Pod and three Deployment clicks plus Back and background work, 4× renderer slowdown, GOMAXPROCS=2. Loads 105.97 and 104.14. Host `Client.Catalog` allocations 408.83 → 28.67 MiB, total 648.30 → 268.10 MiB. In the five-second CPU samples `Client.Catalog` accounted for 290 → 40 ms. These windows include different amounts of inventory work. Profiled click medians were mixed: Pod 1,189 → 450 ms, Deployment 408 → 788 ms.

Separate unprofiled runs, fresh processes, three distinct links per kind. Loads 93.12 (previous), 94.88 (candidate), 107.94 (candidate without renderer slowdown). Do not compare these absolute times with earlier low-load trials.

| Median click to content | Previous 4× | Candidate 4× | Candidate 1× |
|---|---:|---:|---:|
| Pod | 1,290 ms | 479 ms | 87 ms |
| Deployment | 786 ms | 382 ms | 99 ms |

Visible skeleton on all six constrained candidate clicks, none at 1×. Across six candidate clicks, median Sync return to first Pull dispatch was 132 ms at 4× and 49.5 ms at 1×. That interval includes source startup and scheduling. ovperf should split source readiness, first delivery notice and renderer dispatch, and report catalog confirmations, full responses and bytes by operation. Match binding timing by request ID, not URL: parallel Wails calls share a URL. Reject trials without a real row link and detail commit.

Passed SDK catalog, feature, admission, wire and conformance tests, race checks on copies and confirmations, Kubernetes native catalog tests and host resource and extension-read tests. Inspected both detail pages in Chromium. No native WebView measurement.

## Source startup and first delivery

2026-12-20 — Temporary Go build overlays recorded host and plugin timestamps on the same clock as browser fetch dispatch and return. The earlier 132 ms was a median, not one recorded backend operation. In a new 129 ms Deployment example (4×, load 113.36), Sync returned at 67 ms. Provider admission and resolution ran through 79 ms, the scoped LIST through 105 ms, informer acquisition and synchronization through 130 ms, snapshot and frame processing through 148 ms, delivery to the outbox through 195 ms and the first browser Pull started at 196 ms. These are elapsed times including descheduling. The 47 ms between receiving frames and staging the batch is not evidence of a 47 ms timer.

Use the required exact-name LIST as the initial informer snapshot only when complete and versioned. Watch from that list's resource version. Every attachment still probes access, and partial lists, unversioned lists and broader scopes keep normal informer acquisition. The SDK client checks only the selected descriptor after full admission. The host batches a single initial row with its completion, retaining a bounded flush if interrupted. A bound reader that finishes before Open returns now waits for its first Sync before initial publication. Otherwise Sync could retire the first generation and replay it 100 ms later. The session still acquires data during Open.

After all changes: candidate / previous / previous / candidate, 4× Chromium, GOMAXPROCS=2, fresh host and plugin, loads 86.90 / 88.75 / 90.91 / 88.22. Twelve clicks per build. Separate 1× runs at loads 82.30 / 74.81, six clicks per build. Median wall times in ms, measured with the same tracing approach.

| Stage | Previous 4× | Candidate 4× | Previous 1× | Candidate 1× |
|---|---:|---:|---:|---:|
| Sync return to first Pull dispatch | 169 | 52.5 | 56 | 13.5 |
| Pod click to content | 432 | 318 | 169 | 59 |
| Deployment click to content | 422.5 | 237.5 | 63 | 58 |
| First Pull return to content | 109 | 105.5 | 18.5 | 19.5 |

The first Pull may include another view. Stage medians are not additive. The candidate used the probe result on all 18 clicks. Visible skeleton at 4×: 7/12 → 1/12. None at 1×. The previous build's probe alone took a median 49 ms against 24 ms for the candidate, so host and cluster contention account for some of the difference. In lighter earlier trials, even the previous build had only 8–12 ms between Sync and Pull. No fixed 132 ms saving.

ovperf should correlate Open, Sync, provider probe, list revision reuse, informer ready, snapshot end, queue admission, notice, first Pull containing the view, and first frame using opaque per-attempt IDs. Count duplicate initial generations and separate background traffic. Never log resource names or rows. Temporary instrumentation was not shipped.

Passed SDK source and catalog race tests, Kubernetes source, scope and informer tests including race checks for the informer lifecycle, and host binding, source, page, delivery and snapshot tests. Inspected live Pod and Deployment detail in Chromium. No native WebView run.

## First Pull to detail frame

2026-12-20 — The previous 105.5 ms was a median, not a timer. In one 109.4 ms Pod trace at 4×, the React task started 4.1 ms after the first Pull response and lasted 97.5 ms. Inside it, the table probe forced 9.2 ms of style/layout, then chip measurement forced 16.0 ms after the held list left. The remaining 72.3 ms includes rendering, DOM mutations, effect cleanup, focus and other synchronous work. The next animation callback arrived 7.8 ms after the task. This is a frame opportunity, not presentation; the first Pull is not necessarily exclusive to the detail.

A single chip always fits by shrinking. Six live detail clicks eliminated six chip width reads, twelve observed targets and six font listeners. The browser still needs layout at focus. Dropped experiments with eager small tables and preserving the frame box: neither established a latency win.

Fresh browser-server processes, same Kubernetes plugin, GOMAXPROCS=2, Chromium 1440×900, 4× CPU slowdown, previous/candidate/candidate/previous, twelve first opens per build. Median Pull to frame was 109 → 91.5 ms, but Pod alone was 130.5 → 128 ms and Deployment 83 → 81 ms. The six-click counter run gave 64.5 → 66 ms and normal CPU 15.5 → 18 ms. Load varied; no reliable latency gain. Excluded repeated visits without a fresh Pull. Checked screenshots, keyboard focus and geometry for both resource kinds.

`ovperf local snapshot` still reported no binding or interaction samples. Add renderer task boundaries, staged commit, outgoing tree cleanup, focus, forced style/layout by caller, and first presented frame. Report nested durations separately and distinguish a fresh Pull from a retained view.
