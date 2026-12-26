# Status: DQ4, PR 4 (findings of the audit of Dec 23)

- Goal: what was merged since Dec 22 keeps to the rules of the shared sources: one stream for each list, a bound on what the background holds, and no loss for want of room.
- Worktree: `../worktrees/dq4d`, branch `perf/dq4-audit`

## Done

- 2026-12-23: the checks follow at most 48 types of a connection, the number that the history records. A type that is left out says `over-limit`. A pack that selects `*` opened a session for every type that can be followed; the catalog of the test cluster has 109. No pack that ships today does.
- 2026-12-23: a read of a check that the host has no room for at the moment keeps what was read and its session, and is made again after a while. It gave up the session and listed the type again.
- 2026-12-23: a read that follows a record reads it in the list that the host holds, as the page of the record does. It opened a stream of its own.
- 2026-12-23: a scan of names that reads a held list puts a page of it in order, not all that is left of it, under the lock of the list.
- 2026-12-23: `validateReadTarget` had no caller, and `boolInt` did what `boolOf` does. `rangeRows`, `get` and `sourceFramePreflight` had none but tests, and are in the tests.

## Looked at and left

- A follow of the host reads the catalog three times before its list starts: to plan, to admit and to open. Counted in the app while it connects to a cluster of 5,000 Pods: 410 reads in 40 s, 1.2 ms each at the median, 258 of them a page of the scan of names each. The first read of the 29 follows is 7% of them, and each read is a check of what may have changed since the one before.

## NOT verified

- The desktop app on macOS.
