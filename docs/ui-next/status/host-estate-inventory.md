# Host estate inventory

Workspace: `~/Repos/omniviewdev/worktrees/host-estate-inventory`, branch `feat/host-estate-inventory`, stacked on palette resource ranking PR #1070 (`d7d80536b`).

Goal: discover authorized resource identities without visiting their pages. No SDK change, provider call from typing, automatic connection start, or inferred permission to scan. Use bounded, explicitly eligible inventories and report partial coverage rather than treating unscanned space as empty.

Verification targets: fresh-window discovery with last-page and multi-connection controls; cancellation and isolation; query latency under ingestion; actual host and plugin pprof captures. Raw profiles and credentials do not belong in the repository.

The host enumerates reviewed, authorized plugin/type/partition combinations in the background. It never lists on a keystroke. An exhausted best-effort cursor is not a deletion witness. `resource-inventory.yaml` overrides shipped policy; `OMNIVIEW_DISABLE_ESTATE_INVENTORY=1` disables background work without disabling ordinary observed results.

## Exit checks

Chromium against the real browser-server host and plugin, two logical routes into one cluster, nine namespaces: a clean disabled window missed both targets without listing or getting them. Enabled found the two same-named ServiceAccounts across namespaces and the ClusterRole on both started routes. Enter issued the authorized exact Get and opened the correct native detail. First role page arrived at 195 ms, both account rows appeared at 1,455 ms, and the measured global input-to-frame time was 40 ms. Last-page discovery is separately covered by a deterministic paginated native-provider fixture. Native WKWebView was not exercised.

On Darwin arm64, a 1,000-row fixture fit completely. With 20,000 offered, 40 pages yielded 4,741 retained rows; with 100,000 offered, 41 pages yielded 4,756. Neither larger run found its last-page probes. These are partial results under a quota, **not** 100,000 searchable resources. The initial unbounded 100,000-row scan allocated 3.16 GB cumulatively. Backpressure cut this to 217 MB on that workload without reducing retained rows.

Five fresh-process pairs with 20,000 offered identities, eight routes, 256 catalog types per route, four Go processors and concurrent foreground traffic: median query p95 off/on 0.335/2.654 ms, exact resolve + Get p95 7.068/9.096 ms, peak RSS 83.43/92.65 MB. Traffic overlapped actual page publication. Retirement left zero indexed rows, workers, and blocked provider calls. These figures use an in-process provider, not a Kubernetes network benchmark.

Matched five-second real host/plugin CPU profiles spanned connection startup. Enabled produced 38 inventory-shaped Lists; disabled produced zero. Host/plugin sampled CPU was 1,290/1,250 ms enabled, 760/660 ms disabled, and 20/0 ms in enabled idle. Both post-GC heaps and execution traces were captured. Load averages differed (15.96/12.96); one pair is not an isolated CPU overhead estimate. Profiles were discarded after inspection.

These historical profile measurements predate the tighter API gate and recording-overlap check. Do not compare them directly with new captures.

## Dev tools

- `node scripts/ui-next-pods/estate-inventory.check.mjs <host-bin> <plugin-archive>` runs the cold disabled/enabled browser control. Append `--profiles-only` for matched host and plugin captures. It uses private temporary profiles and a read-only API gate.
- `BenchmarkHostEstateInventoryCold` measures acquisition and retention. Use `-benchtime=1x -benchmem -cpu=4`. `BenchmarkHostEstateInventoryDuringScan` measures foreground latency during publication. Use fresh processes for off/on peak RSS and alternate trial order.
