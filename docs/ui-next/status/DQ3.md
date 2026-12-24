# Status: DQ3 (lists that do not move while they load)

- Goal: a list keeps its columns and its rows in place while its rows are a first page, are read again or are stale; a new list opens at its start; and a plugin is told which snapshot its rows are of.
- Worktree: `../worktrees/dq3-page-correctness`
- Branch: `fix/dq3-page-correctness`
- PR: see the PR for the branch (ready, base `main`)

## Log

- 2026-12-22: failing tests first: the column of checkboxes went on a first page and on a stale reply, and a list that opens again after one of them had none; a new list opened at the offset of the list before it.
- 2026-12-22: `PluginHost` remembers what a list offers only from rows its source vouches for, and keeps the column for every other state. The header's checkbox is part of it, so nothing is drawn later.
- 2026-12-22: rows of a first page can be seen and filtered, and none can be selected until the snapshot replaces them, so a plugin may offer its actions from the first rows and the column is there from the start.
- 2026-12-22: a tab keeps the offsets of its scrollers by the place in its history. A new list opens at its start, Back returns to where the page was, and the same page opened anew starts at its start.
- 2026-12-22: `BindingResult.publication` names the snapshot that the rows are of. `generation` was taken: it counts deliveries.
- 2026-12-22: measured in the real app (host in browser server mode with the graph store, the Kubernetes plugin with its half of this change, a local API server with 300 Pods, Chromium, Linux, 4 cores, load average 0.2 to 4):

| Case | Before | After |
|---|---|---|
| Lists that drew rows without their checkboxes, first opens and returns after a minute | 3 of 8 (ConfigMaps, Services, Nodes opened right after Pods) | 0 of 8, and 0 of 15 in a longer run |
| ConfigMaps, first open: rows, then checkboxes | 0.14 s, 0.26 s | 0.08 s, 0.08 s |
| Pods opened anew from the sidebar just after its tab came back, last scrolled to 2,500 px | opens at 2,500 px | opens at the top |
| Back to Pods, and a return to its tab | 2,500 px | 2,500 px |

## Not done, and why

- The brief asked to read the table's font once for each theme, because the profile put 15 ms of each move on that read. With the read taken away the move costs the same (95 and 89 ms with it, 85 and 102 ms without): the browser does the pending style work at the next read instead. Nothing was changed there.

## NOT verified

- Not measured in the native app on macOS.
