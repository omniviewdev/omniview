# Observed resource search

Workspace: `~/Repos/omniviewdev/worktrees/resource-search-audit`, branch `feat/observed-resource-search`, based on `93a7d02`.
Pull request: [#1064](https://github.com/omniviewdev/omniview/pull/1064).

Goal: find resources by their observed public names in the new shell, without adding a plugin SDK operation. Exact names outrank near matches. Searching must not connect, enumerate, or watch upstream resources.

Verification targets: independent relevance judgments, retrieval parity, scoped lifecycle and activation tests, comparative query benchmarks, and the real palette surface.

2026-12-10: Passed the real Chromium/server-mode check against `kind-kind`, using the Kubernetes plugin pinned in `ui-next-pods.yml`. From Overview, both the exact ClusterRole name and the transposed query selected `system:controller:certificate-controller`; Enter opened its verified identity. Native WKWebView was not tested.

## Dev tools

- `scripts/ui-next-pods/observed-search.check.mjs` exercises the real palette against a throwaway host profile. It requires the built-in certificate controller ClusterRole and makes no cluster changes.
- `bench/resourcenamesearch` compares ranked scan, indexed Go, and Bleve. The final 1k run measured warm p95 of 101, 49, and 452 microseconds respectively. The 100k Go run measured 3.71 ms warm p95 across 17 queries; all 19 judged queries met the relevance gate. Four of 40 parity queries reached the work limit; on those four, mean recall@5 was zero and recall@20 was 0.213. Machine load at measurement: 6.50, 4.99, 4.59; timings are observations, not guarantees.
- Targeted Go ranking, observation lifecycle, source ownership, and audit gateway tests passed. Palette tests: 441 passed. Both app and test TypeScript checks passed.

## Broad and multi-connection search

2026-12-10: The paired 100k benchmark used the same corpus, 20 rounds, two Go processors, and a separate process per engine version. The broad name queries `a`, `api`, and `api-gateway-can` used to score 4,096 candidates each and miss the oracle's top five. Each now scored 20 candidates for 20 results and matched the exhaustive order at both limits. The sparse allow-predicate-only case remains incomplete. On this trace, query p95 went from 2.60 to 2.18 ms, average CPU from 579 to 300 µs per query, and allocation from 188 to 24 KiB per query. Retained engine heap increased from 90.0 to 93.5 MiB and build time from 470 to 635 ms. Machine load at the two runs: 2.60 and 5.41 (one-minute averages). These are workload measurements, not latency guarantees.

`BenchmarkObservedSearchWindowFootprint` measures a saturated window's retained search store, including its handles, receipts and engine. Run `GOWORK=off GOMAXPROCS=2 go test ./backend/pkg/plugin/resource -run '^$' -bench '^BenchmarkObservedSearchWindowFootprint$' -benchtime=1x -count=3`. One connection retained about 10.4 MiB for 6,946 observations; eight connections retained about 9.4 MiB total for 7,060 observations. The workload deliberately repeats names across routes. The window's accounting budget is not a process RSS ceiling.

The browser check accepts `OMNIVIEW_CHECK_SECOND_CONTEXT` to exercise two distinct kubeconfig connections to the same cluster. Scoped search showed one ClusterRole, unscoped search showed both, and choosing the second opened its verified identity on the second connection. The benchmark also compares identical queries globally and within `prod` and `dev`.
