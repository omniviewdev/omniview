# Relationship diagnostics

Branch `wip/graph-signals`, worktree `~/Repos/omniviewdev/worktrees/graph-signals`. Distinguish failed graph reads from background work and show evidence in the status bar.

2026-12-16: Traced the detail section to the host neighbourhood binding. The section drops the error code; the state mapper deliberately withholds upstream text. Load averages 43.19 20.06 10.60 before profiling. Next: surface safe codes and observed recording progress.

2026-12-16: Added window activity handles, recording observers and a recent-results panel. Relationship reads now show the host's public diagnosis; activity keeps a short binding digest for log correlation. Per-kind readiness changes no longer refetch the catalog. No timer reads the graph.

2026-12-16: Measured the real host on kind-kind (20 Pods), local builds held fixed, Chromium 1280×800, GOMAXPROCS=2. Ordinary CoreDNS read returned 10 nodes and 13 edges. A throwaway plugin blocking declaration replies produced TIMEOUT/declarations; the footer and logs agreed on the read key, and the host measured 5,001 ms. A registry update replaced both initial test binaries during startup; excluded those runs and compared installed binaries to the inputs for the isolated runs. Did not run native WKWebView, a linked history provider or the reported cluster.

## Backend catalog

- BLOCKER: `backend/pkg/plugin/resource/graph_live.go:288` requests declarations for every kind to include reverse relationships. Kubernetes used to validate the entire catalog twice per request. The plugin worktree `~/Repos/omniviewdev/worktrees/kubernetes-graph-signals` reuses the checked snapshot under the connection lease. At 500 kinds, one two-worker in-memory gRPC declaration sweep took 2,988 ms and allocated 2,270 MB before, 17 ms and 9.06 MB after. This does not measure peak memory or the full read.
- TANGENTIAL: `backend/pkg/plugin/resource/graph_ingest_project.go:358` converts packed bodies for live and recorded reads. On 1,000 Pod-sized holders it accounted for 86% of warm allocation bytes. Keep wire validation and scratch bounds when optimizing this path.
- WIRE: `backend/pkg/viewdata/state.go` adds an optional safe reason to the host binding error. The UI still decodes generic codes from an older host. Plugin transport unchanged.

## Dev tools

Focused Vitest and Go benchmarks. [JetBrains progress guidance](https://plugins.jetbrains.com/docs/intellij/progress-bar.html): show background operations without blocking, and only quantify known work.

Used `scripts/ui-next-pods/host.sh`, Playwright, an isolated kind kubeconfig, a disposable delayed plugin binary, `ps` RSS sampling, Go benchmark overlays and pprof. Load averages before browser sampling: 13.69 17.56 16.52. Timings are observations, not budgets. No PR or push.
