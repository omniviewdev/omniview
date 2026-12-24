# Status: DQ11B (background work that uses what the host already holds)

- Goal: a quiet, connected cluster is read again and again by the name search, the catalog check and the health checks. Read what is already there instead.
- Worktree: `../worktrees/dq11b`
- Branch: `perf/dq11b-catalog-check`, `perf/dq11b-name-search`
- PR: see the PR for each branch (ready, base `main`)

## Log

- 2026-12-23, catalog: the check of every 15 s asked the plugin to discover its types again, which the Kubernetes plugin did every 30 s: three reads of the API server, a list of every APIService and a new projection of the whole catalog, to find nothing changed. The plugin watches the definitions and the APIServices and serves a change of them by itself. The check now reads what the plugin serves, and asks it to discover every 5 minutes, which is also how often the plugin does so itself.
- 2026-12-23: the plan had the plugin tell the host of a change. The check that reads what the plugin serves is 3% of what the idle host uses (a CPU profile of a minute), so a new event in the SDK would save nothing that can be measured.
- 2026-12-23, health: both checks stay. The plugin's probe (`GET /version` every 10 s) asks whether any answer arrives, counts the events of the watches as one, and after three misses resets the watches of the connection. The host's check (every 30 s) asks as the person whether the cluster still lets them in and is still the same cluster, and what it finds is shown. Either in place of the other loses a case: a watch that hangs is found later, or a person whose access ended sees a connection that looks healthy. Together they are five small reads a minute.
- 2026-12-23, health: the host's check runs every 10 s while a window reads a source that is followed, so that a page says within 15 s that its rows are the last known. It stays at 30 s for every other connection, and while rows change: a changed row is an answer of the server. That is 6 checks of the host a minute for an idle connection that a page follows, and 2 for any other, as before. While a connection fails there are 13 checks in ten minutes, as before, and none after a login that was refused twice in a row.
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

- A person who may not watch custom resource definitions finds a new custom type within 5 minutes, and before within 45 s. Connecting again discovers at once. An API group that did not answer is not part of this: the plugin asks for it again by itself (`followCatalogHealLocked`).
- A type that nobody follows is still listed every two minutes. That is the delay after which the palette finds a new object of it.
- A window that does not read a list itself finds a new row of it at the next scan, within two minutes, as before.

## NOT verified

- The desktop app on macOS.
- A provider other than Kubernetes that changes its types while it is connected. None does today.
