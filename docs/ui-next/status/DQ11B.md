# Status: DQ11B (background work that uses what the host already holds)

- Goal: a quiet, connected cluster is read again and again by the name search, the catalog check and the health checks. Read what is already there instead.
- Worktree: `../worktrees/dq11b`
- Branch: `perf/dq11b-catalog-check`, `perf/dq11b-name-search`
- PR: see the PR for each branch (ready, base `main`)

## Log

- 2026-12-23, catalog: the check of every 15 s asked the plugin to discover its types again, which the Kubernetes plugin did every 30 s: three reads of the API server, a list of every APIService and a new projection of the whole catalog, to find nothing changed. The plugin watches the definitions and the APIServices and serves a change of them by itself. The check now reads what the plugin serves, and asks it to discover every 5 minutes, which is also how often the plugin does so itself.
- 2026-12-23: the plan had the plugin tell the host of a change. The check that reads what the plugin serves is 3% of what the idle host uses (a CPU profile of a minute), so a new event in the SDK would save nothing that can be measured.
- 2026-12-23, health: both checks stay. The plugin's probe (`GET /version` every 10 s) asks whether any answer arrives, counts the events of the watches as one, and after three misses resets the watches of the connection. The host's check (every 30 s) asks as the person whether the cluster still lets them in and is still the same cluster, and what it finds is shown. Either in place of the other loses a case: a watch that hangs is found later, or a person whose access ended sees a connection that looks healthy. Together they are five small reads a minute.

## Costs

- A person who may not watch custom resource definitions finds a new custom type within 5 minutes, and before within 45 s. Connecting again discovers at once. An API group that did not answer is not part of this: the plugin asks for it again by itself (`followCatalogHealLocked`).

## NOT verified

- The desktop app on macOS.
- A provider other than Kubernetes that changes its types while it is connected. None does today.
