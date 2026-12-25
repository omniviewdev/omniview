# Status: DQ4 (lists that send only the fields they show)

- Goal: a reader names the fields of a record that it draws, and is sent only those. A list that the host already holds reaches the window as fast as its bytes allow.
- Worktree: `../worktrees/dq4-fields`

| PR | Branch | What |
|---|---|---|
| 1 | `perf/dq4-row-memory` | An event is charged for one decoded record and its own bytes |
| 2 | `perf/dq4-fields` | A reader names fields inside each item of a list, and only those are decoded |
| 3 | Kubernetes plugin, `perf/dq4-fields` | Each kind names the fields its list reads |
| 4 | `perf/dq4-audit` | Findings of the audit of Dec 23 |

## Log

- 2026-12-23: audited what was merged since Dec 22. The checks, the signals, the tool catalog and the graph's new reads all go through the shared sessions.
- 2026-12-23, PR 1: each row of a snapshot reserved what decoding it can take at worst, about 1.2 MB for a Pod of 5 KB, until its window was told of it. So a window was told one chunk of 110 Pods for each interval of 100 ms, whatever its bytes. The worker decodes one record at a time, so an event is now charged for its largest record and four times its bytes, and for the bytes alone once it is encoded. The batch limit, the queue limits and the allowance of a window are as they were.
- 2026-12-23, PR 1: the test that pinned the wait between two chunks states the new rule, and the test of a backlog reserves the scratch of the window that does not pull, because an encoded event no longer holds it.

## Measured, PR 1

A list of whole Pods that the host already holds, from the open to its end, in the host with no cluster (Linux, 4 cores, load average 1.6 to 1.9):

| Pods | Before | After |
|---|---|---|
| 300 | 0.14 s | 0.05 s |
| 1,000 | 0.74 s | 0.18 s |
| 3,000 | 2.56 s | 0.58 s |

A list of 5,000 whole Pods (28 MB) still takes 3.6 s in the app: the allowance of the window (16 MiB at once, 4 MiB a second) paces it. With the fields of PR 2 and 3 it is 5.6 MB and takes 0.6 s in the prototype.

## NOT verified

- The desktop app on macOS.
