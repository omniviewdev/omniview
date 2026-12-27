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

- 2026-12-23, details: the page of one object is a view of the list that holds it (`sourcePart.object`), with a phase of its own: ready, replaced, not found. Types that are read by name, which every Kubernetes type is, are served as well. `source_tap.go`, the hand-over from a list to a stream of the page's own, and their tests are gone: about 620 lines of code and 1,250 of tests.
- 2026-12-23: the rules of #1567 hold. A reader of a list is admitted for the list, so an object is read from it only for a reader that no policy can refuse the object (`invocation.Boundary.Unconditional`: the windows). Every other reader has a point read, admitted for the one record at every frame. A binding that requires a type that is not sensitive has a point read too. What a list says that it left out is told as the host's own sentence.
- 2026-12-23: a list serves an object only while it holds it. Whether an object that a list lacks exists is asked of the plugin.
- 2026-12-23: a point read is no longer of one window. The key named the window because a page could read the list of its window, and no page does that now.
- 2026-12-24: a list that names its rows by their IDs (`name` of a Kubernetes type) lost the names when it joined a wider list, and was told every row of the namespace. The names are kept now (`namedRowKeys`): it joins a list that holds every row it names, is told those alone, and asks the plugin otherwise. The plugin has to read by the ID that its catalog says it reads by; a row that it answers besides is dropped, in a session of its own too.

## Costs

- Refresh on the page of one object tells it again what the list that follows it holds, and asks the cluster nothing. If the watch ever missed a change, refreshing the list repairs both.
- A window that opened only the page of an object finds that object in the inventory search, and no longer among the rows it holds.
- The windows with such a page are told the visual changes (icons, status colors) of the whole list, and its linked sources stay open, as for a page of the list.
- A point read stays open after its last page as a list does, within the 256 MiB of the idle sessions, and no longer ends with its window.

- Refresh on a page of one namespace lists again what its session reads, which may be every namespace.
- A page of one namespace keeps the wide list it reads alive after the page of that list is closed.

## Measured

Linux, 4 cores, load average 2. The app: the host in browser server mode with the graph store, the Kubernetes plugin, Chromium, and a local API server with 300 Pods. The list of all Pods is open, and the namespaces are chosen in the scope lane. From the press to the complete list:

| | Before | After |
|---|---|---|
| One namespace | 184 ms, 2 new watches and 3 lists | 82 ms, none |
| Two namespaces | 227 ms, 2 new watches and 2 lists | 104 ms, none |
| The first of them alone again | 135 ms | 86 ms |

The page of a Pod, opened from its list:

| | Before | After |
|---|---|---|
| Requests to the cluster | 2 lists and 2 watches | none |
| From the press to the page | 121 to 145 ms | 141 to 149 ms (the page draws from the row in both) |

The one request left for a namespace, before and after, is the picker's own list of namespaces. The local API server answers in about 10 ms; a remote cluster adds its own time to the numbers of "Before" only.

## NOT verified

- The desktop app on macOS.
- A real person who may list in one namespace and not in the cluster. A host test covers the rule.
