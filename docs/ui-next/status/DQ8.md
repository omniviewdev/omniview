# Status: DQ8 (namespaces and details from what the host holds)

- Goal: a list narrowed to one namespace, and the page of one object, each opened another stream for rows the host already held. Two pull requests: scopes, then details.
- Worktree: `../worktrees/dq8`
- Branch: `perf/dq8-scopes`, then `perf/dq8-details`
- PR: see the PR for the branch (ready, base `main`)

## Log

- 2026-12-23, scopes: a list that asks for less than a session of its audience follows and holds joins that session (`joinWider` in `source_cover.go`). Its view keeps what it asked for (`sourceView.scope`) and is told those rows alone, in snapshots and changes, and their own count.
- 2026-12-23: the rules of admission are as they were. The session asks about the target it reads, at every frame. So a reader joins only when the host admits it for all of that target, and a reader who may see one namespace reads that namespace in a session of its own.
- 2026-12-23: a wide list that fails, or that the host stops showing a reader, must not take a narrower one with it, which could still be read. The host asks the page to open its binding again (a reset with the reason `reopen`, `leaveLocked`), and the new view reads a session of its own.
- 2026-12-23: an independent review (rule 36) found no way to be told a row, a removal or a count of another namespace. It found that a watch of the graph joined wider lists too, with no view to filter them; that a page stayed on the failure of the wide list until someone pressed Refresh; that a reader refused the wide list was closed; and that a list with rows missing served narrower ones. All are fixed, each with a test.
- What a plugin picks itself (a dimension that is not part of an object's identity) is not in the row, so a list narrowed by it still asks the plugin.

## Costs

- Refresh on a page of one namespace lists again what its session reads, which may be every namespace.
- A page of one namespace keeps the wide list it reads alive after the page of that list is closed.

## Measured

Linux, 4 cores, load average 2. The app: the host in browser server mode with the graph store, the Kubernetes plugin, Chromium, and a local API server with 300 Pods. The list of all Pods is open, and the namespaces are chosen in the scope lane. From the press to the complete list:

| | Before | After |
|---|---|---|
| One namespace | 184 ms, 2 new watches and 3 lists | 82 ms, none |
| Two namespaces | 227 ms, 2 new watches and 2 lists | 104 ms, none |
| The first of them alone again | 135 ms | 86 ms |

The one request left in both is the picker's own list of namespaces. The local API server answers in about 10 ms; a remote cluster adds its own time to the numbers of "Before" only.

## NOT verified

- The desktop app on macOS.
- A real person who may list in one namespace and not in the cluster. A host test covers the rule.
