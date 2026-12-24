# Status: DQ6 (counts that are followed, not polled)

- Goal: a sidebar count is the size of a list the host already holds, told again when it changes. The sidebar asked the graph up to nine separate questions, only when a group opened, and a type the graph does not record drew nothing.
- Worktree: `../worktrees/dq6`
- Branches: `perf/dq6-followed-counts` (here, and in the Kubernetes plugin)
- PR: see the PR for the branch (ready, base `main`)

## Log

- 2026-12-22: the schema arm held everything a second source of one shared answer needs. It is generic now (`viewdata.AnswerArm`), and the schemas and the counts are its two sources, rather than two copies of its fences.
- 2026-12-22: the owner of the counts (`counts_view_owner.go`) reads the source sessions a page of the same reader could join. It opens none.
- 2026-12-23: an independent review found seven gaps, each fixed with a test. The two that a person would have met: every change of a list read the plugin's catalog again, and while changes came faster than that read the counts were never told. The resolved types are kept now until a catalog or an authority changes, so a change is counted from what the host holds. The others: a plugin that is out is asked until it answers (every minute at most) and no question takes longer than 30 s; a list that was read once no longer wins over one that is followed; a refusal is not undone by an older answer; only a person's refresh asks the plugin again.

## Measured

In the real app: browser server mode, graph store linked, the Kubernetes plugin, `navigation.check.mjs` (DQ12) on its cluster of 300 Pods, 60 Nodes and 60 custom resource types. Linux, 4 cores, load average 1 to 2.

| | Main | This and the plugin's half |
| --- | --- | --- |
| Counts blank 30 s after connecting, every group open | 4 of 31 | 0 of 31 |
| Counts blank 3.6 s after the press on the connection, 8 readings | not measured | 0 of 31, each time |
| Views the counts hold | 1, and up to 9 with a few namespaces chosen | 1 |
| List requests in the first minute | 155 | 159: one for each of the 4 types that nobody lists |
| Host and plugin CPU in the first minute, median of 3 taken in turns | 19.0% of a core | 18.8% |
| Press to the Overview's Pods total, median of 8 taken in turns | 2.48 s | 2.52 s (each spreads over 0.3 s) |
| Return to 300 Pods after 60 s | 0.33 s | 0.33 s |

40 ConfigMaps created and then deleted beside their open list: the sidebar's count reaches the footer's number within 0.3 s, and the two are the same whenever nothing changes. The changes of 250 ms are told together, so while a burst runs the footer is ahead.

## Not deleted

- The count mode of the graph's `find`: the agent tool and a plugin's backend still ask it. Its read of one record is the one the counts use (`enumerateCount`).

## NOT verified

- The native app on macOS, and a real cluster.
