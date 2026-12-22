# DQ11A: a name search that does not compete with the first page

Goal: list each type once across the cluster, and let pages go first. Branch `perf/dq11a-name-search-scan`, from main at `897b3655`.

## Cause

The scan never tried a read of the whole cluster. `estateInventoryClauses` takes what the catalog offers, usually any namespace, and `discoverEstateInventoryAxes` then replaced every open identity dimension by the names that the provider gave for it. So a type was planned once for each namespace: 51 types with a namespace and 16 namespaces made 816 of the 859 lists. Only a provider that could not name its namespaces was read whole.

## What changed

- 2026-12-22: A type is planned whole. A refusal (`FORBIDDEN` and the like, `UNSUPPORTED`, `INVALID_REQUEST`, or the host's own) is kept on the connection's lane, and the type joins the cold tour that already walks its namespaces. A rule in `resource-inventory.yaml` is followed as before.
- 2026-12-22: `estate_inventory_pages.go` replaces `yieldToWindow`. The first scan waits for a page to load, or 10 s. A view that opens, until its first snapshot is told, and a finite read of a window pause the scan, each for at most 10 s. Catalog checks are not paused.

## Measured

Real app, server mode, Kubernetes plugin, local API server with 300 Pods, 60 nodes, 16 namespaces and 20 custom resource types. Linux, 4 cores, one-minute load 1 to 3 when each run ended. The first minute after connecting, with no page opened but the Overview:

| | Before | After |
| --- | ---: | ---: |
| List requests, all | 901 | 118 |
| List requests of the scan | 859 | 82 |
| Scan runs from, to (after the first request) | 0.1 s, 23.2 s | 2.0 s, 5.0 s |
| CPU of host and plugin over the minute | 23.1 s, 35% of a core | 8.9 s, 13% of a core |

The first list of the scan came 0.9 s after the last request of the Overview's views. The palette found the same 22 of 23 listed types by the name of one object each, before and after. The one it misses in both is ComponentStatus.

## Not verified

`scripts/ui-next-pods/estate-inventory.check.mjs` needs a Kind cluster, and this machine has no Docker. Its checks accept a list of the whole cluster or of one namespace.
