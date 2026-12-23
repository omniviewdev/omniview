# Status: DQ11B (background work that uses what the host already holds)

- Goal: a quiet, connected cluster is read again and again by the name search, the catalog check and the health checks. Read what the host already holds instead.
- Worktree: `../worktrees/dq8`
- Branch: `perf/dq11b-name-search`
- PR: see the PR for the branch (ready, base `main`)

## Log

- 2026-12-23, name search: the scan of a type reads the names from a list of the reader's audience that follows its source, when one holds all that the scan asks for (`heldInventoryPage`). It asks the plugin only for the types that nobody reads. The pace, the store and the admission of each window are as they were.
- 2026-12-23: the scan picks the list again at every page, by the same rule as a view of a part (`sourceCover`). A list that ends in the middle of a scan starts that scan again at the plugin, so a type moves between the two with no gap. A list that says that rows are missing serves no scan.
- 2026-12-23: the scan asks for the model representation, and every list reads the default one. What identifies a row is the same in both, so the cover of a reader of names does not compare them (`sourceCover.names`). The sidebar counts had the same exception of their own, which is gone.

## Measured

Linux, 4 cores. The app: the host in browser server mode with the graph store, the Kubernetes plugin, Chromium, and a local API server with 300 Pods and 100 types, 31 of them followed. Five minutes with nothing happening, after 2.5 minutes to settle:

| | Before | After |
|---|---|---|
| Lists the cluster was asked for | 176 | 114 |
| Lists of the types that the host follows | 62 | none |
| CPU of the host and the plugin together | 3.3 to 3.8% of a core | 2.6% |

## Costs

- A type that nobody follows is still listed every two minutes. That is the delay after which the palette finds a new object of it.
- A window that does not read a list itself finds a new row of it at the next scan, within two minutes, as before.

## NOT verified

- The desktop app on macOS.
