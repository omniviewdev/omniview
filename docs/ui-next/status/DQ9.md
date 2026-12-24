# Status: DQ9 (a plugin stream that does no work it already did)

- Goal: a source that is open costs what changes. A reader of a kind the plugin already holds asks the cluster nothing, changes travel together, the catalog is read when it changes, and frames are bounded by their bytes.
- Worktree: `../worktrees/dq9-host`
- Branches: `perf/dq9-plugin-stream` (plugin-sdk #251), `perf/dq9-list-probe` (Kubernetes plugin #489), `perf/dq9-change-batches` (Kubernetes plugin #492), `fix/dq9-change-batches` (#1619), `perf/dq9-sdk-batches` (here)
- PR: see the PR for the branch (ready, base `main`)

## Log

- 2026-12-22: the SDK reads a source's catalog when the plugin says that it changed, takes a batch of changes of any length, and keeps a frame of several records under 256 KiB (plugin-sdk #251).
- 2026-12-22: the Kubernetes plugin asks for list access once per source (#489). Of nine page opens in the real app, five asked the cluster for a list of one object before, and none after.
- 2026-12-22: with the plugin collecting the changes of 50 ms, a burst of 5,000 new ConfigMaps ended in three to four full reloads of the page's list. The estimate of one event of 256 changes is over `viewdata.BatchBytes`, and the view took that for a reader that fell behind. A view now tells a large batch in several events (`queueChangesLocked`); only a queue that is full, or one change that no event can hold, is an overflow.
- 2026-12-22: the host takes SDK v0.64.0 and asks for 256 records a frame, the most the SDK sends. The SDK keeps such a frame under 256 KiB, which is what the 256 MiB transient pool needs: a plugin built with an older SDK would fill it by count alone, and 256 dense Pods do not fit.

## Measured (real app: browser server mode, graph store, Kubernetes plugin, local API server; Linux, 4 cores, load average 2 to 3)

5,000 ConfigMaps created in 2.3 to 2.6 s, then deleted. The time is from just before each request to the host's receipt of the change.

| | Before | All parts of DQ9 |
|---|---|---|
| Messages for the 10,000 changes | 10,000 | 184 |
| Create to host, median and longest | 1.14 s, 1.22 s | 0.24 s, 0.31 s |
| Full reloads of the page's list | 0 | 0 (3 to 4 without #1619) |
| Frames for 300 Pods, and the largest | 19, 113 KB | 9, 262 KB |

## NOT verified

- The native app on macOS, and a real cluster.
