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
- 2026-12-23, PR 2: a projection could cut a body to pointers, and no list of a plugin used it, for four reasons. A list could be named whole or by one index only, so the names of a Pod's containers cost their probes and environments. A parent whose named fields were all missing went with them, so a Deployment with no ready replica looked like one with no status. An action whose condition reads a missing field was not offered, because nothing said whether the field was cut or absent. And the whole body was decoded before it was cut.
- 2026-12-23, PR 2: `*` in a pointer names each element of a list. The kinds of the Kubernetes plugin already write their filter paths so.
- 2026-12-23, PR 2: the decoder steps over what the reader did not name, so the pass that pruned the decoded tree is gone. The maps and lists on the way to a named field stay.
- 2026-12-23, PR 2: a cut record says which fields its reader named (`coverage.fields`). The conditions of actions read it, and the relationship menu's own way to fill in absent fields is gone.
- 2026-12-23, PR 2: one module makes JSON pointers in the host's pages (`ui-next/plugins/host/pointer.ts`). There were six copies.
- 2026-12-27, PR 2: what is covered (`conceal`) and what is lent to another plugin is judged by the whole record, so for these two readers the record is decoded whole and cut after (`sourceFieldMask.cut`). Every other reader's is cut as it is decoded. A field of every item (`*`) is judged in each.
- 2026-12-23, PR 4: the checks follow at most 48 types of a connection, the number that the history records, and say `over-limit` for the rest. A pack that selects `*` opened a session for every type that can be followed; the catalog of the test cluster has 109. No pack that ships today does.
- 2026-12-23, PR 4: a scan of names that reads a held list puts a page of it in order, not all that is left of it, under the lock of the list.
- 2026-12-28, PR 4: taken out, to come back alone if it is worth it: a read that follows a record still opens a stream of its own beside a list that holds the record. Joining the list broke two things that a follow of its own does not: a Refresh of the list told the held rows again and did not ask the plugin, and a list that failed for itself ended the follow. A follow needs what a view does when the wider list can no longer tell of its record.
- 2026-12-23, PR 4: looked at and left: a follow of the host reads the catalog three times before its list starts (to plan, to admit and to open). Counted in the app while it connects to a cluster of 5,000 Pods: 410 reads in 40 s, 1.2 ms each at the median, 258 of them a page of the scan of names each. The first read of the 29 follows is 7% of them, and each read is a check of what may have changed since the one before.
- 2026-12-28, PR 4: a read of a check that the host has no room for keeps the session and is made again after a growing wait. After three refusals in a row the type says `over-limit` and its findings are stale, until a read is admitted. A change that arrives meanwhile does not lengthen the wait.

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

## Measured, PR 2

The host with no cluster, 300 and 5,000 Pods of 5.2 KB, with the 31 pointers that the Pods list needs: 1.65 MiB become 0.52 MiB, and 27.6 MiB become 8.7 MiB.

## NOT verified, PR 2

- The desktop app on macOS.
- No list names its fields yet: the Kubernetes plugin's lists do in PR 3, and the numbers in the app come with it.
