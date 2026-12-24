# Status: DQ7 (limits that background work cannot use up, and errors that say what happened)

- Goal: a connection held 64 streams, the graph used up to 48 of them, and a page that was left kept one for 30 s more, so a page could be refused because of work nobody asked for. Every limit then told the person to narrow the scope.
- Worktree: `../worktrees/dq7`
- Branch: `perf/dq7-capacity-errors`
- PR: see the PR for the branch (ready, base `main`)

## Log

- 2026-12-23: an idle session is kept by memory (256 MiB for the host, 1 MiB charged for each stream beside its rows) and not by a count and a timer. The one left longest ago closes first, and one that has a reader never does. The readers of the host itself count apart from those of the windows.
- 2026-12-23: every code has one class in one table (`backend/pkg/apperror/class.go`). A test reads the Go sources of the host and fails for a code that is raised and is not in it: it found `INVALID_RESPONSE`, and an `INVALID_ARGUMENT` that a page was told as an internal failure.
- 2026-12-23: the runtime decides by the class what it asks again and what it tells the person, in one place for the first open, an open after a reconnect and a graph read (`viewdata/retry.ts`). Four copies of the list of codes to retry are gone.
- 2026-12-23: an independent review found ten gaps, each fixed, with a test where behaviour changed. The ones that a person would have met: a busy host was told as a request that is too large by every source but `resources`, and by the live graph; a page that came back while the host held every window slot gave up at once; and a graph read that was refused twice in a row stayed loading. The others: sessions that nobody could ask for again (of a window that closed, an agent, an older contract, or one that failed) were kept, the graph's own watches counted as a page's, and shared limits of the graph read as limits of one request.
- 2026-12-23, changed since: a session of one object (an `object` binding, or a scope that names one object by its ID) also closes when it has had no reader for 2 minutes. Lists keep the rule by memory and have no timer. Why: such a session holds one row, so the 256 MiB never bound it, and it keeps watches of its own at the source: 30 visited objects left 210 watches on a cluster.

## Measured

Linux, 4 cores, load average 1 to 3.

| | Main | This |
| --- | --- | --- |
| 130 lists opened in a row beside 0, 30, 48 or 63 types the graph follows, in the host | the 65th list open at once refused, with any number | none refused |
| 55 custom resource lists opened one after another in the app, 0.35 s each | none refused | none refused |
| Memory after them, host and plugin | 310 MB and 159 MB | 318 MB and 165 MB |
| CPU in the minute after them, host and plugin | 1.3% and 0.5% of a core | 1.3% and 0.5% |
| One idle list of 5,000 Pods | 9.7 MB for 30 s | 9.7 MB, charged as 15.6 MB, until the host needs the room |

256 MiB is about 16 such lists. The charge is above what the host holds on purpose: a stream costs the host about 45 kB, and the plugin holds one too.

In the app 55 lists never reached a limit, on main either: the refusal shows when lists follow each other faster than the 30 s, on a connection with more types.

## Not deleted

- `global_views`, `global_interests`, `window_views` and `read_views`: they bound what one window or the host does at once, and have the class `busy`.
- The limits that protect one request from being too large, with the class `invalid`.
