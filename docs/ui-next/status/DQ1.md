# Status: DQ1 (real sizes, and a snapshot that ends at once)

- Goal: a window is charged the bytes it is sent, not a worst case of six bytes a character, and the end of a snapshot is never paced, because its rows cannot be drawn before it.
- Worktree: `../worktrees/dq1-real-sizes`
- Branch: `perf/dq1-real-sizes`
- PR: see the PR for the branch (ready, base `main`)

## Log

- 2026-12-22: failing test first: 300 rows of 4 KiB were charged about six times their JSON.
- 2026-12-22: `materialize` measures the encoded event for every reader; `emitLoop` sends each `snapshotEnd` at once, with the last chunk. The special case for a snapshot of one row is gone.
- 2026-12-22: three tests pinned the old pacing and now state the new rule: the refresh hand-off test spends the window's budget to hold the refresh, the degraded test uses a smaller budget, and the snapshot test expects the end with its last chunk.
- 2026-12-22: measured in the host with no cluster (Linux, 4 cores, load average 1.1 to 2.0), before and after:

| Case | Before | After |
|---|---|---|
| 300 whole Pods, first of a series of lists | 2.79 s | 0.35 s |
| The 40-row lists after it | 0.85 s | 0.04 to 0.05 s |
| A 100-row list after it | 2.14 s | 0.12 s |
| 1,000 whole Pods (11.4 MiB of JSON) | 18.5 s | 1.55 s |

## Unchanged

- The allowance (16 MiB at once, 4 MiB a second), the batch limit, and the memory reserved before a row is encoded, which stays a worst case.

## NOT verified

- Not measured in the native app on macOS. The numbers are the host's delivery alone, with test Pods of 5.2 KB.
