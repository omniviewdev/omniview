# Catalog-backed resource inventory

Worktree: `../worktrees/catalog-estate-discovery` (`feat/catalog-estate-discovery`).

Verify that resource search follows started connections' registered types without per-type setup, and that a slow inventory does not hold up connection or foreground use.

## Live catalog proof

Passed `--catalog-only` in Chromium 156 browser server mode at 1440 × 900. Both live modes used the same production `ui_next,server` host build on macOS arm64. The Kubernetes archive came from the Pods workflow pin `8a92d07bb905ee27bcb5f0bdcf131b5363b2b00a`; the shared-specifier and vendored-ancestry checks passed. Each run created and deleted a fresh Kind v1.35.0 cluster. The IDE only received credentialless loopback URLs. The gate forwarded allowed GETs using a fixture RBAC identity, not the cluster admin identity.

- With inventory disabled, three cold searches stayed empty and made no checked-kind List or exact Get. No inventory database was created. The focused Go control separately confirmed passive search still works.
- An explicit rule acquired ConfigMaps in one selected namespace only. The same-named ConfigMap in the other namespace and an excluded ClusterRole were not listed or found.
- With no policy file, both ConfigMaps and the new custom resource appeared in search. The proof installed the CRDs and their instances after the single connection start, with provider pages closed and before querying either new kind. The accepted kind's paged List completed 34.878 s after installation began. The other registered kind reached Kubernetes and received a real HTTP 403 after 34.801 s; its object did not appear in search.
- The settled typing window sent zero new API requests. The index contained the custom resource identity but not its body-only marker. Shutdown removed the private session directory before harness cleanup.
- Deletion withdrew the visible custom result in 29.038 s with the same query still open and no reconnect.
- **Selection and navigation differ:** Enter issued a successful exact Get for each of the custom resource and ConfigMap, and the resolved identities matched the Kind oracle's UID and namespace. Neither Enter opened a detail page. The palette stayed open and said “No detail page is available for this resource.” The pinned bundle's built-in detail definitions do not declare the catalog `tile.type` that the host requires for the mapping. The newer provider's generic custom page is not an existing host resource-to-page contract. An alternate archive was not used to turn this into a navigation pass.

## Foreground release gate

Passed `--connect-gate`: four matched pairs, ordered off/on, on/off, off/on, on/off. Each trial used a fresh host and browser window, with the same provider archive, Kind cluster, and fixture. The fixture contained one Pod and 257 ConfigMaps with 4 KiB of synthetic data each. Inventory pages were 128 rows. Both modes added the same 175 ms after the API server returned headers for every paged List; this was not a network-bandwidth or packet-loss simulation. The click-dispatch clock includes Playwright action scheduling. The load average at trial start was 6.68–7.15 (one minute).

| From click dispatch | Inventory off, median [range] ms | Inventory on, median [range] ms | Paired on-minus-off, ms |
| --- | ---: | ---: | --- |
| Connected response | 81.5 [65, 97] | 83.5 [79, 85] | +19, −14, −3, +4 |
| Usable Pods list | 454 [382, 478] | 418 [380, 460] | −66, −98, +73, −1 |
| Selected Pod's loaded native detail | 843 [780, 877] | 811.5 [780, 848] | −44, −97, +63, −14 |

Every on trial started two background ConfigMap Lists before the loaded Pod detail, including one populated partition. Peak finite proxy requests were 12–14 off and 15 on. Of those waiting for actual Kind response headers, peaks were 4–6 off and 4–5 on. A separate run parked the populated background List response without releasing it. The connection succeeded at 81 ms; the List started at 242 ms and parked at 246 ms. The Pods list was usable at 373 ms. The selected Pod's scoped snapshot ran at 434–437 ms, and its loaded detail appeared at 586 ms. The parked List had neither completed nor closed at that point. The hold overlapped foreground use, not StartConnection.

These four pairs and the held-response control show no wait-for-inventory barrier in this fixture. They do not establish statistical equivalence, a speedup, or a bound for other providers, larger estates, native WKWebView, or catalog/authority disk-write contention. No prior-main timing or full legacy profile run was taken.

## Synthetic breadth and checks

The 96-type fixture searched every registered type without per-type policy, with no provider calls during queries. A separate catalog-shaped fixture reached the final namespace out of 136 before normal refresh, preserved earlier results, skipped a denied partition, and did not wrap into a repeated cold scan. The continuation, explicit rotation, passive-search and blocked-page isolation tests passed under `-race`.

The cache-off width microbenchmark used one resource per type on one route, 96 queries per case, and default acquisition pace. This is a Go test provider, not Kind, and B/op is cumulative allocated memory per query, not retained memory.

| Catalog types | Cold scan | Search | Allocated per search |
| ---: | ---: | ---: | ---: |
| 16 | 175.8 ms | 74.4 µs | 97,889 B |
| 96 | 1,062 ms | 421.3 µs | 550,301 B |

## Dev tools

Install workspace dependencies and build the shared packages before building the host. Build the real Kubernetes archive from the exact workflow pin with its `hack/package.sh 0.21.2 darwin_arm64` recipe (use the local platform). Set `ARCHIVE` and `HOST` to paths outside the worktree. The commands below use the prepared host module file and tracked Wails bindings.

```sh
HOST_MODFILE="$(GOWORK=off task --silent host:prepare)"
OMNIVIEW_UI=next PRODUCTION=true pnpm exec vite build
GOWORK=off GOTOOLCHAIN=local go build -tags production,server,ui_next -modfile="$HOST_MODFILE" -o "$HOST" .
node scripts/ui-next-pods/estate-inventory.check.mjs "$HOST" "$ARCHIVE" --catalog-only
node scripts/ui-next-pods/estate-inventory.check.mjs "$HOST" "$ARCHIVE" --connect-gate
node --test scripts/ui-next-pods/estate-inventory.test.mjs
GOWORK=off GOTOOLCHAIN=local go test -tags server,ui_next -modfile="$HOST_MODFILE" . ./internal/estatepolicy -run 'TestResourceInventoryHostSession|TestDefaultPolicy|TestExplicitPolicy|TestDisabledOrMalformed|TestInventoryTuning'
GOWORK=off GOTOOLCHAIN=local go test -race -tags server -modfile="$HOST_MODFILE" ./backend/pkg/plugin/resource -run 'TestAutomaticEstateInventoryReachesLatePartitions|TestEstateInventoryRotatesBoundedScopes|TestHostEstateInventoryPageDoesNotBlock|TestHostEstateInventoryOffKeepsSearchPassive'
GOWORK=off GOTOOLCHAIN=local go test -tags server -modfile="$HOST_MODFILE" ./backend/pkg/plugin/resource -run 'TestHostEstateInventoryColdCoverageAcrossCatalogTypes' -bench '^BenchmarkHostEstateInventoryCatalogWidth$' -benchtime=96x -benchmem
```

`--connect-gate` accepts `OMNIVIEW_ESTATE_CONNECT_PAIRS`, `OMNIVIEW_ESTATE_CONNECT_LIST_DELAY_MS`, and `OMNIVIEW_ESTATE_CONNECT_CONFIGMAPS` for fixture scaling. `--require-custom-detail` adds the strict navigation assertion after catalog/removal checks; it was not a passing gate on this pin.
