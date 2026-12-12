# Action model P0

Goal: migrate the host and Kubernetes plugin to SDK v0.36.0 without an action API cutover, and capture comparable baselines before and after the pin. Worktree: `~/Repos/omniviewdev/worktrees/action-model/omniview`; branch `action-model/p0`. The Kubernetes and SDK worktrees are siblings on the same branch.

- **2026-12-12:** Captured the v0.35.0 consumer baseline before migrating both consumers to v0.36.0; kept the SDK-only v0.36.0 measurements separate. This is not a native UI or cluster acceptance run.
- **2026-12-12:** Applied review corrections and reran the host RPC, disk, MCP, and UI probes. Updated the [baseline tables and recipes](../optimisations.md#13-action-model-p0-baseline-2026-12-12) with the final measurements. No PR opened.

## Exit checks

- Host `GOWORK=off go build -o ../output/omniview .` and Kubernetes `GOWORK=off go build -o ../output/plugin ./pkg` passed. Host bindings freshness and audit-gate checks passed.
- Focused host, SDK, and Kubernetes tests passed. Activity tests covered headroom to finalize active records and the canonical `observation-lost` reason for new unknown outcomes. The standalone `fakevault` fixture module moved to v0.36.0 to remain eligible under the host SDK floor; its package check passed.
- Runtime and host UI typechecks passed. Runtime tests: 75 passed. Host UI tests: 472 passed, 2 opt-in tests skipped. Both opt-in probes passed separately on both pins (2 selected tests per run, 106 skipped by name filtering).

The environment capture recorded Apple M5 Max / Darwin arm64 and load 10.03 / 6.86 / 6.17. Individual pre-run loads are in the [baseline table](../optimisations.md#13-action-model-p0-baseline-2026-12-12); the 1-minute values ranged from 4.12 to 13.44. Treat work counts as the baseline and timings as descriptive. No native UI, browser server mode, real cluster, or end-to-end MCP acceptance. No new action API or performance gate claimed.

## Dev tools

The `ActionBaseline` Go probes, UI tests filtered by `action baseline:`, and isolated catalog export use synthetic data. Raw logs and the frozen v0.35.0 probe sources are under the parent workspace's `evidence/p0/`; the two SDK-pin reproduction recipe is in the performance notes. No logs were added to the repository.

## Backend catalog

- **WIRE** — `backend/pkg/plugin/resource/action_baseline_rpc_bench_test.go:18`: warm unary and stream dispatch use 6 plugin RPCs before readiness; tracked stream uses 8. The UI retains the existing runtime path during P0. The planned SDK prepared-dispatch contract must remove discovery calls without weakening server-side admission.
