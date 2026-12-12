# Disk-backed estate inventory

Workspace: `~/Repos/omniviewdev/worktrees/disk-estate-index`, branch `feat/disk-estate-index`, based on `530ace0d6`.

Review worktree: `~/Repos/omniviewdev/worktrees/estate-review`, branch `fix/estate-review`. PR: [#1072](https://github.com/omniviewdev/omniview/pull/1072).

Goal: keep eligible inventory names searchable after their hot data leaves memory. Verify exact, prefix, and near matches beyond the old memory cap, resource use under contention, bounded disk pressure, permission revocation, and native selection. Compare the real IDE with inventory enabled and disabled using host and plugin profiles. Never retain profile payloads or cluster identities as build artifacts.

## Progress

- 2026-12-11: Verified 100k capacity in both disk profiles and exercised the real browser-server UI with Kubernetes.
- 2026-12-11: Split unit behavior checks from full capacity, rank allocation, and quota churn gates. Ran both tiers and recaptured synthetic measurements with pre-run load.

## Exit checks

The integrated 100k corpus fit under both budgets. All 16 routes exhausted, and exact, prefix, and typo searches for last-page records matched the exhaustive oracle. Both runs started with no decoded rows cached; the operating system's file cache was not flushed. The initial uncompressed postings implementation failed this gate even at 512 MiB.

The original measurements below used a pre-series `uptime` reading, not a reading per profile. The 1-, 5-, and 15-minute loads were 17.22 / 13.90 / 10.20 before cold acquisition, 9.56 / 11.95 / 10.24 before settled traffic, and 10.24 / 12.51 / 9.89 before publication contention.

| Synthetic provider, 100k identities | Default (512 MiB disk, 8 MiB cache) | Tight (256 MiB disk, no decoded cache) |
| --- | ---: | ---: |
| Cold acquisition | 3.60 s | 3.69 s |
| Database file size | 209.53 MB | 211.28 MB |
| Post-GC Go heap increase | 4.00 MB | 4.06 MB |
| Peak RSS / process footprint (Darwin) | 316.0 / 84.7 MB | 316.6 / 84.4 MB |
| Query p95, settled and warm | 0.459 ms | 0.507 ms |
| Query / exact Get p95 during late ingestion | 4.544 / 10.869 ms | 7.829 / 30.504 ms |

These are shared-host observations, not guarantees. Peak RSS included about 195 MiB of clean, reclaimable mapped database pages. Cumulative allocations during each cold load were 8.43 GB, not retained heap. Disk transactions and posting updates accounted for about 59% of sampled cold allocations; catalog and authority checks accounted for about 33%. An unchanged 20k refresh grew neither file, took 296–303 ms and allocated about 493 MB cumulatively. Follow-up performance work should measure these write and validation paths before increasing concurrency.

The original refresh series started at load 9.01 / 10.77 / 9.98.

### Review recapture, 2026-12-11

The 100k capacity gate passed again in both profiles, including exhaustive ranking and exact open. The full-size disk quota benchmark reclaimed space after reader-pinned cleanup reached the hard cap. The 5k and 100k rank benchmarks stayed below their 600 cold and 350 warm allocation ceilings.

| Synthetic provider, 100k identities; one trial per profile | Default | Tight |
| --- | ---: | ---: |
| Pre-cold load (1 / 5 / 15 min) | 3.70 / 3.15 / 3.73 | 3.66 / 3.16 / 3.73 |
| Cold acquisition | 2.073 s | 2.055 s |
| Database file size | 177.29 MB | 177.25 MB |
| Cumulative allocation / post-GC heap increase | 2.00 GB / 4.02 MB | 2.00 GB / 3.23 MB |
| Peak RSS / process footprint (Darwin) | 274.25 / 74.14 MB | 272.70 / 72.57 MB |
| Pre-mixed load | 3.97 / 3.37 / 3.74 | 3.97 / 3.37 / 3.74 |
| Query p95, settled and warm | 0.556 ms | 0.328 ms |
| Pre-late load | 3.66 / 3.16 / 3.73 | 3.85 / 3.21 / 3.74 |
| Query / exact Get p95 during late ingestion | 1.247 / 9.094 ms | 2.359 / 9.702 ms |

Each cold process used a separate `vmmap` capture at `-count=1`. At settlement the database mapping held 165.3 MiB and 165.8 MiB of clean resident pages, respectively. The unchanged 20k refresh had no file growth in either profile and took 248–252 ms at pre-series load 3.86 / 3.22 / 3.74. These runs used a different code snapshot and lower load than the original series; they do not validate a timing budget.

The real Chromium browser-server check used the Kubernetes plugin and two logical connections to one cluster. It covered disabled, default, and zero-cache inventory, native navigation after exact Get, session file removal and actual host/plugin profiling during startup, idle, and ranking. This is separate from the synthetic 100k corpus. Native WKWebView was not exercised.

## Dev tools

`TestHostEstateInventoryColdCoverage` uses two pages per route. Run the full capacity, allocation, and churn gates explicitly:

```sh
GOWORK=off go test ./backend/pkg/plugin/resource -run='^$' -bench='^BenchmarkHostEstateInventoryCapacity$' -benchtime=1x -cpu=4
GOWORK=off go test ./backend/pkg/plugin/resource/namesearch -run='^$' -bench='^BenchmarkDisk(RankCommon|StoreQuota)$' -benchtime=1x -cpu=4 -benchmem
```

The other `BenchmarkHostEstateInventory*` cases cover cold load, steady queries, publication contention and refresh. The contention metric samples publication after all foreground readers join; it does not establish that publication beat the last reader. The real browser/profile command is `node scripts/ui-next-pods/estate-inventory.check.mjs <server> <plugin-archive>`; add `--profiles-only` for pprof. Discovery policy and tuning examples are in `docs/resource-inventory.md`.
