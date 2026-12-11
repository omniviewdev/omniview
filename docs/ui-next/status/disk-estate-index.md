# Disk-backed estate inventory

Workspace: `~/Repos/omniviewdev/worktrees/disk-estate-index`, branch `feat/disk-estate-index`, based on `530ace0d6`.

Goal: keep eligible inventory names searchable after their hot data leaves memory. Verify exact, prefix, and near matches beyond the old memory cap, resource use under contention, bounded disk pressure, permission revocation, and native selection. Compare the real IDE with inventory enabled and disabled using host and plugin profiles. Never retain profile payloads or cluster identities as build artifacts.

## Exit checks

The integrated 100k corpus fit under both budgets. All 16 routes exhausted, and exact, prefix, and typo searches for last-page records matched the exhaustive oracle. Both runs started with no decoded rows cached; the operating system's file cache was not flushed. The initial uncompressed postings implementation failed this gate even at 512 MiB.

| Synthetic provider, 100k identities | Default (512 MiB disk, 8 MiB cache) | Tight (256 MiB disk, no decoded cache) |
| --- | ---: | ---: |
| Cold acquisition | 3.60 s | 3.69 s |
| Database file size | 209.53 MB | 211.28 MB |
| Post-GC Go heap increase | 4.00 MB | 4.06 MB |
| Peak RSS / process footprint (Darwin) | 316.0 / 84.7 MB | 316.6 / 84.4 MB |
| Query p95, settled and warm | 0.459 ms | 0.507 ms |
| Query / exact Get p95 during late ingestion | 4.544 / 10.869 ms | 7.829 / 30.504 ms |

These are shared-host observations, not guarantees. Peak RSS included about 195 MiB of clean, reclaimable mapped database pages. Cumulative allocations during each cold load were 8.43 GB, not retained heap. Disk transactions and posting updates accounted for about 59% of sampled cold allocations; catalog and authority checks accounted for about 33%. An unchanged 20k refresh grew neither file, took 296–303 ms and allocated about 493 MB cumulatively. Follow-up performance work should measure these write and validation paths before increasing concurrency.

The real Chromium browser-server check used the Kubernetes plugin and two logical connections to one cluster. It covered disabled, default, and zero-cache inventory, native navigation after exact Get, session file removal and actual host/plugin profiling during startup, idle, and ranking. This is separate from the synthetic 100k corpus. Native WKWebView was not exercised.

## Dev tools

`TestHostEstateInventoryColdCoverage` exercises full ingestion and query results. The `BenchmarkHostEstateInventory*` benchmarks in `backend/pkg/plugin/resource` cover cold load, steady queries, publication contention and refresh. The real browser/profile command is `node scripts/ui-next-pods/estate-inventory.check.mjs <server> <plugin-archive>`; add `--profiles-only` for pprof. Discovery policy and tuning examples are in `docs/resource-inventory.md`.
