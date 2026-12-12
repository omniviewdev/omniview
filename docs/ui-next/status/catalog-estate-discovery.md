# Catalog-backed resource inventory

Worktree: `../worktrees/catalog-estate-discovery` (`feat/catalog-estate-discovery`).

Verify that resource search follows started connections' registered types without per-type setup, and that a slow inventory does not hold up connection or foreground use.

## Immutable workflow pin: discovery and foreground baseline

The earlier catalog discovery and `--connect-gate` checkpoint used the same production `ui_next,server` host, SHA-256 `c99fc6f844769286431bf09a9de259f1db0fef6cd5640a38e9cd01821b6d6fb7`. The non-test resource Go source manifest matched `785817d730c3bb8d5049cecce7e2e67f1889eeb8b14dd57d1533a39fb5065e9c` before and after the build. The measurements below belong to that checkpoint, not to the native navigation changes.

The Pods workflow archive came from pin `8a92d07bb905ee27bcb5f0bdcf131b5363b2b00a` (SHA-256 `64877a5cddc86000fc6210277ec3e4e30e62699f3866cd652938b8bc4274c622`); the shared-specifier and vendored-ancestry checks passed.

Both modes used Chromium 156 in browser server mode at 1440 × 900 on macOS arm64. Each run created and deleted a fresh Kind v1.35.0 cluster. The IDE only received credentialless loopback URLs. The gate forwarded allowed GETs using a fixture RBAC identity, not the cluster admin identity.

- With inventory disabled, three cold searches stayed empty and made no checked-kind List or exact Get. No inventory database was created. The focused Go control separately confirmed passive search still works.
- An explicit rule acquired ConfigMaps in one selected namespace only. The same-named ConfigMap in the other namespace and an excluded ClusterRole were not listed or found.
- With no policy file, both ConfigMaps and the new custom resource appeared in search. The proof installed the CRDs and their instances after the single connection start, with provider pages closed and before querying either new kind. The accepted kind's paged List completed 34.793 s after installation began. The other registered kind reached Kubernetes and received a real HTTP 403 after 34.710 s; its object did not appear in search.
- The settled typing window sent zero new API requests. The index contained the custom resource identity but not its body-only marker. Shutdown removed the private session directory before harness cleanup.
- Deletion withdrew the visible custom result in 29.139 s with the same query still open and no reconnect.
- At that checkpoint, Enter performed an exact Get for the ConfigMap and custom instance, but neither reached a detail page. The pinned bundle did not supply a usable detail route for either result.

## Native detail acceptance gate

`--native-detail` requires the built-in ConfigMap and both post-connect custom instances to open their provider pages from the palette. The custom fixtures share a name and kind, but have distinct API groups, scopes, and UIDs. The gate checks the Kind UID, resolved connection ID, visible scope, and loaded page content. A successful Get alone cannot pass.

The paired runs used a production `ui_next,server` host (SHA-256 `df1b1c99b6fa2f572c6e57c19db5888084ebc3f0b89771706c9afe5c9c0a7169`), Chromium 156.0.8078.4 at 1440 × 900, Kind v0.30.0 with the pinned v1.35.0 node image, and kubectl v1.35.0 on macOS arm64. Each run used a new isolated cluster and private host state.

- **Immutable pin:** `--control-native-detail-unavailable` passed for all three selections. Exact Get matched each UID, but the palette showed “No detail page is available for this resource.” No tab or page opened. `--native-detail` on that identical pin exited nonzero at the missing detail route, not at discovery or Get.
- **Local provider candidate:** `--native-detail` passed with `kubernetes-native-catalog-refresh-darwin_arm64.tar.gz` (SHA-256 `c347d1cb35b511510dc0f61b9b178718ca798ea06e692bcb26c8dfa431dd5df9`). It was built from uncommitted provider changes based on `e2a95169f1e7f7a8a97ff13e1c36d8cea06bd4de`, vendored from host `e369fb17d109a5395b040b7dba2c14593e9005ea`. Both checkouts passed the shared-specifier and vendored-ancestry checks against the host. Enter dismissed the palette and opened each provider page on `inventory-primary`, with the correct namespace or no namespace. The ConfigMap showed its one-key summary; each custom page showed its own API version.
- **No previsit or search traffic:** both custom instances were created after the single connection start, with no provider page open. Both indexed before typing, with zero upstream calls during the settled search window. The real RBAC-denied kind stayed out. Removing the namespaced CRD withdrew only its result without another keystroke or connection start. Revoking ConfigMap Get produced a real HTTP 403 on Enter, kept the palette open, and opened no tab or page. The host removed its session database at shutdown.
- The first candidate archive opened a tab but showed “Resource not found” for the late custom instance. It failed the strict gate. The passing archive refreshes the provider catalog when that selected kind is missing from the cached catalog.

Seventeen targeted Node tests passed. Fixture-only screenshots and the Chromium log are local, outside the worktree, at `/private/tmp/ov-catalog-search/native-paired.Xsg2nq/native-refresh.cBwaQJ/`. No desktop WKWebView, other provider, other platform, or full Pods workflow was run.

Release requires a PR to `omniviewdev/omniview-plugin-kubernetes` against `feature/ui-next` for the provider routes and the late-catalog refresh. Qualify the merged immutable archive before a separate workflow pin bump. The local candidate is not a released provider or a workflow pin; the current Pods workflow pin is unchanged.

## 2026-12-12 review qualification

The live checks below used one `production,server,ui_next` host (SHA-256 `ee0683c7bc846d9a9816014d85dd4864dc54d572e0a377b5a1fbd1f6c40e5c39`), Chromium 156.0.8078.4 in browser server mode, Kind v0.30.0 at the workflow's v1.35.0 image digest, and kubectl v1.35.0 on macOS arm64. The non-test Go source manifest SHA-256 matched `01a4b2c1cc6b1652f124aca0ceeed5d7fe1ac4b6c9832f6db9bb19d4d86190ac` before and after compilation. After the runs, the working tree's manifest was `72cbf9f561e4b4b2cc401b847f58cac1c54fcce5b81f88a4eecce317a4de0b1e`; the measurements belong to the built checkpoint, not the later source.

- **Pods cluster check:** Ran `OMNIVIEW_CHECK_MODE="$MODE" OMNIVIEW_CHECK_BASE_URL="http://127.0.0.1:$PORT" OMNIVIEW_CHECK_KUBECONFIG="$KUBECONFIG_PATH" node --test scripts/ui-next-pods/pods-cluster.check.mjs` using `host.sh` and the unchanged workflow archive. On the first cluster the Overview reader looked for the old metadata field and failed its count comparison. It now reads the visible section header's count box and still rejects an absent or wrong count, independently of the summary and rows. On a fresh cluster the full replay passed **22/22**: parity 14/14, fixture absent 2/2, plugin absent 2/2, bundle absent 2/2, unavailable group absent 1/1, and unavailable group present 1/1. Both clusters and their private kubeconfigs were removed. This was a local replay of the cluster scenarios, not a hosted `ui-next-pods.yml` run.
- **Paired native detail:** `--control-native-detail-unavailable` passed on the immutable archive; all three exact Gets matched their Kind UIDs and all three selections were refused without opening a tab or page. `--native-detail` passed on local `provider-cleanup-darwin_arm64.tar.gz` (SHA-256 `1ebad14bc4cc2baf9939ca6130552286007472940def025466c9a8d646c544ad`). Both same-named, post-connect custom results and the ConfigMap loaded their own details. The cluster-scoped detail rendered only kind and age, with no namespace fact. Settled queries made zero upstream requests; RBAC denial and revocation stayed fail-closed. Deleting the namespaced CRD withdrew its result in 982 ms on the candidate without another keystroke or connection start.
- **Restricted and legacy controls:** The native runs' restricted trials indexed the permitted ConfigMap without a ConfigMap collection request to any other namespace or all namespaces; the same-name negative search remained separate. The ServiceAccount test distinguishes the first broad page from two independently observed scoped pages and from the later observation of both rows. The optional no-flag legacy replay is not qualified: the immutable archive refused native ServiceAccount navigation; the route-capable candidate opened it, but a peer ClusterRole List entered the later legacy query window. The gate could not attribute that List to scheduled inventory or to the query, so the locality assertion was not relaxed and the no-hot-cache browser leg did not run.
- **Strict foreground gate:** The eight pairs in `--connect-gate` all had a populated-partition List overlap a measured phase: seven overlapped the Pods list and detail, and one the detail only. None overlapped connection startup. Connection, usable list, and loaded detail median paired deltas were −1, +4, and +11 ms (ranges −23 to +11, −85 to +90, and −69 to +85 ms). One-minute load was 6.28–6.93. Foreground enumeration responses in the on trials were observed at 327–351 ms, before the first background Lists at 368–408 ms. No sample that starts after loaded detail can qualify a pair. In the separate stall check, connection succeeded at 37 ms, the background List parked at 207 ms, and the list and detail loaded at 317 and 539 ms while it was still parked. This proves the fixture's forward path did not wait for that held response, not timing equivalence or behavior over a real slow network.

The estate/pin and Overview Node checks passed 21/21 and 48/48, respectively. Evidence is local at `/private/tmp/ov-catalog-search/review-harness.Hof9Jg/`. The workflow pin is unchanged; no native desktop WKWebView, other provider, hosted workflow or other platform was verified in this replay.

## Foreground release gate

Eight pairs alternated off/on and on/off on the frozen build. Each trial started a fresh host and browser window against the same provider archive and Kind cluster. Both modes observed 70 catalog types and added 175 ms after Kind returned headers for each paged List. The fixture had one Pod and 257 ConfigMaps with 4 KiB each; inventory used 128-row pages. Load averages at trial start were 5.28–6.00 (one minute). Off disables inventory, not provider access. A local archive and Kind were used; offline and bandwidth-limited loads were not tested.

The browser's trusted DOM click was aligned to the gate's monotonic clock with five request/response bounds before and after each trial. The largest offset half-width was 0.181 ms. The list marker is Playwright's observation of the usable fixture Pod link. Detail required clicking that real link, a successful scoped Pod snapshot, and loaded container content.

| Phase | Inventory off, median [range] ms | Inventory on, median [range] ms | Paired on-minus-off, ms |
| --- | ---: | ---: | --- |
| Driver dispatch → DOM click | 24.5 [23, 28] | 25 [23, 26] | −3, 0, −5, +3, +2, −1, +1, −1 |
| DOM click → StartConnection request | 4 [3, 5] | 3 [3, 4] | −1, +1, −1, 0, 0, 0, −1, −1 |
| StartConnection request → connected | 34 [31, 39] | 34.5 [33, 37] | −2, +2, 0, +3, +2, −3, −1, +2 |
| DOM click → connected | 37.5 [34, 42] | 38 [36, 40] | −3, +3, −1, +3, +2, −2, −1, +1 |
| Pods control click → usable Pods list | 292 [289, 296] | 292 [291, 294] | −1, 0, −3, 0, +3, 0, −1, +3 |
| DOM click → usable Pods list | 409 [406, 425] | 408.5 [406, 429] | −1, +1, +20, −1, −1, +1, −5, +3 |
| DOM click → loaded native Pod detail | 791.5 [775, 810] | 796 [794, 810] | −1, +20, +20, +3, +20, −3, +3, +23 |

On trials completed the foreground enumeration at 327–342 ms, before the first 128-row background List at 364–375 ms. Each had two background ConfigMap Lists start before loaded detail, one in the populated partition. Peak finite proxy requests were 12–14 off and 13–15 on. Peak requests waiting for Kind headers were 4–5 in each mode.

The separate hold passed. Connection succeeded at 39 ms. The populated background List started at 203 ms and parked at 207 ms, after connection success. The Pods list was usable at 319 ms, the scoped Pod snapshot ran at 383–385 ms, and its loaded detail appeared at 534 ms. The parked List was still unforwarded and open.

Median paired deltas were 0 ms for both connected and usable list, and +11.5 ms for loaded detail. The +20 ms list pair had its trusted Pods click +22 ms later, and its foreground enumeration finished +14 ms later, before any 128-row background List. In the other three largest positive detail pairs, the gap between the observed usable list and actual row click increased by +21, +23, and +24 ms. Paired scoped-fetch duration deltas stayed between −1 and +2 ms. These traces show no wait-for-inventory barrier in the fixture; they do not prove equivalence or rule out smaller interference. Prior outliers are retained below.

## Earlier foreground checkpoints

Checkpoint host SHA-256 `9b4d8ffaa24262b3064b145e7d797e48425db96714c8ac8b24c823b2d9272961` used the same 70-type catalog, 257 ConfigMaps, and 175 ms List delay in eight matched pairs. The load average at trial start was 7.56–8.57 (one minute).

Off disables only inventory, not the provider or network. The artifact and cluster were local. This was not an offline, packet-loss, bandwidth-limited, or cold image-pull test. The trusted browser click mark and the API gate used monotonic clocks calibrated with five request/response bounds before and after each trial. The largest offset half-width was 0.197 ms. `CONNECTED` was observed from the Wails response, usable list meant the fixture Pod link was present, and detail required a live scoped Pod read and loaded container content.

| Phase | Inventory off, median [range] ms | Inventory on, median [range] ms | Paired on-minus-off, ms |
| --- | ---: | ---: | --- |
| Driver dispatch → DOM click | 23.5 [21, 35] | 23 [21, 35] | +14, +2, −13, −7, −4, 0, 0, −1 |
| DOM click → StartConnection request | 3 [3, 4] | 3 [3, 4] | 0, 0, −1, 0, 0, +1, 0, −1 |
| StartConnection request → connected | 40 [30, 42] | 39 [33, 44] | −1, 0, +9, −1, +4, −2, +3, −8 |
| DOM click → connected | 43 [33, 46] | 42 [36, 47] | −2, 0, +8, −1, +4, −1, +3, −9 |
| DOM click → usable Pods list | 412.5 [332, 418] | 419 [408, 431] | −5, +4, +17, +10, +12, −6, +97, +66 |
| DOM click → loaded native Pod detail | 795 [726, 811] | 803 [779, 812] | 0, −8, +15, 0, +6, +4, +86, +36 |

Every on trial started two background ConfigMap Lists before the loaded Pod detail, including one populated partition. Peak finite proxy requests were 12–14 off and 13–15 on. Peaks waiting for actual Kind response headers were 3–5 off and 4–5 on. A separate run parked the populated background List response without releasing it. From the trusted click, connection succeeded at 40 ms; the List started at 204 ms and parked at 207 ms. The Pods list was usable at 325 ms. The scoped Pod snapshot ran at 384–387 ms, and its loaded detail appeared at 536 ms. The parked List had neither completed nor closed at that point. The hold overlapped foreground use, not StartConnection.

The held-response test passed. The eight pairs do not demonstrate equivalence or a speedup. Median paired deltas were −0.5 ms for connected, +11 ms for usable list, and +5 ms for loaded detail. Pairs 7 and 8 had +94 and +75 ms between connected and usable list. Their scoped Pod fetches changed from 180 to 183 ms and from 180 to 180 ms; time from those responses to loaded detail changed from 144 to 144 ms and from 140 to 142 ms. The excess reached detail from the earlier list phase, not from waiting for the detail fetch. Both on lists appeared before the background ConfigMap response finished. This does not rule out contention with the first foreground List. No prior-main timing, native WKWebView timing, or full legacy profile run was taken.

Four diagnostic pairs on the same binary added trusted Pods clicks and gate traces. They were not pooled with the eight-pair dataset. The initial 256-row Pod List reached the gate at 105–132 ms and finished at 286–314 ms in these trials, before any background ConfigMap List started (368–389 ms). Kind header wait was 3–7 ms off and 5–6 ms on. Connected-to-Pods-click deltas were `[+25, +23, +26, +21]`; Pods-click-to-usable-list deltas were `[−8, −5, −96, −97]`. Two fast list observations moved to the on trials.

Two additional pairs captured the Wails target, collection, and enumeration RPCs. The Pod collection RPC began before the actual Pods click. Its successful enumeration finished at 333–336 ms, before the first 128-row background List at 368–372 ms. The 256-row Pod List took 4 ms to Kind headers in all four trials. Connected-to-Pods-click differences fell to +3 and +2 ms; usable-list differences were −4 and +2 ms. These observations did not reproduce first-List interference. They do not establish what caused the original two tails or rule out smaller startup interference.

Intermediate checkpoint `f017beda` (host SHA-256 `880480926cd5c6002f72efd2a304eedeab38ca2b2785f264e82af13a42b9f051`) also passed discovery and the held-List check. Eight additional paired deltas were connected `[−1, −2, +2, +2, +3, −6, +3, −2]`, usable list `[−8, +4, +21, −75, +16, +61, −1, +7]`, loaded detail `[−17, +6, +52, −47, +32, +48, 0, +13]` ms. In the +61 ms list pair, Wails enumeration completed at 333 ms off and 334 ms on. The first background page on started at 385 ms. The scoped detail fetch took 181 ms off and 179 ms on. The variance occurred in observed list readiness after the foreground enumeration, not in that enumeration or the scoped detail fetch.

Earlier four-pair runs timed from the Playwright action's dispatch, before the trusted DOM click. Before migration, the connected deltas were `[+19, −14, −3, +4]` ms; usable list `[−66, −98, +73, −1]`; loaded detail `[−44, −97, +63, −14]`. The first migrated candidate showed connected `[+28, +1, +18, +11]`, usable list `[+28, +1, +18, +10]`, and loaded detail `[+5, 0, +11, −11]`. Its request-to-connected deltas were `[0, 0, −2, −4]` and connected-to-list deltas were `[0, 0, 0, −1]`. The dispatch-based differences mostly preceded the request, so the release run separates input automation, the observed Wails round trip, and actual click-to-foreground time.

## Synthetic breadth and checks

On the frozen source, scoped `-race` checks passed for continuation, explicit rotation, passive search, blocked-page isolation, window attachment, app startup, catalog refresh, route-authority persistence isolation, and the concurrent retirement cap. The catalog-shaped fixture reached the final namespace out of 136 before normal refresh, preserved earlier results, skipped a denied partition, and did not repeat the cold scan. The 96-type fixture searched every registered type without per-type policy or provider calls during queries.

The cache-off width microbenchmark on the migration candidate used one resource per type on one route, 96 queries per case, and default acquisition pace. This is a Go test provider, not Kind, and B/op is cumulative allocated memory per query, not retained memory.

| Catalog types | Cold scan | Search | Allocated per search |
| ---: | ---: | ---: | ---: |
| 16 | 182.4 ms | 77.9 µs | 97,866 B |
| 96 | 1,131 ms | 554.0 µs | 550,185 B |

## Dev tools

Install workspace dependencies, Chromium, and the shared packages before building the host. Set `PLUGIN_CHECKOUT` to the Kubernetes checkout at the exact workflow pin. Build its archive there with `hack/package.sh 0.21.2 darwin_arm64` (use the local platform). Set `ARCHIVE` and `HOST` to paths outside the worktree. The live gates also require `kind`, `kubectl`, and local Docker.

```sh
node scripts/ui-next-pods/pin.mjs "$PLUGIN_CHECKOUT" HEAD
HOST_MODFILE="$(GOWORK=off task --silent host:prepare)"
OMNIVIEW_UI=next PRODUCTION=true pnpm exec vite build
for file in backend/pkg/plugin/resource/*.go; do
  case "$file" in *_test.go) continue ;; esac
  shasum -a 256 "$file"
done | shasum -a 256
GOWORK=off GOTOOLCHAIN=local go build -tags production,server,ui_next -modfile="$HOST_MODFILE" -o "$HOST" .
shasum -a 256 "$HOST" "$ARCHIVE"
node scripts/ui-next-pods/estate-inventory.check.mjs "$HOST" "$ARCHIVE" --catalog-only
node scripts/ui-next-pods/estate-inventory.check.mjs "$HOST" "$ARCHIVE" --control-native-detail-unavailable
OMNIVIEW_ESTATE_CONNECT_PAIRS=8 node scripts/ui-next-pods/estate-inventory.check.mjs "$HOST" "$ARCHIVE" --connect-gate
OMNIVIEW_ESTATE_SCREENSHOT_DIR="$ARTIFACT_DIR" node scripts/ui-next-pods/estate-inventory.check.mjs "$HOST" "$CANDIDATE_ARCHIVE" --native-detail
node --test scripts/ui-next-pods/estate-inventory.test.mjs scripts/ui-next-pods/pin.test.mjs
GOWORK=off GOTOOLCHAIN=local go test -race -tags server,ui_next -modfile="$HOST_MODFILE" . ./internal/estatepolicy ./backend/pkg/plugin/resource \
  -run 'TestInventorySetupNeverWaitsOnForeground|TestResourceInventoryHostSession|TestDefaultPolicy|TestExplicitPolicy|TestDisabledOrMalformed|TestInventoryTuning|TestEstateInventoryBinding|TestAutomaticEstateInventoryReachesLatePartitions|TestEstateInventoryRotatesBoundedScopes|TestHostEstateInventoryPageDoesNotBlock|TestHostEstateInventoryColdCoverageAcrossCatalogTypes|TestHostEstateInventoryOffKeepsSearchPassive|TestEstateInventoryCatalogPersistenceIsolation|TestEstateInventoryCatalogRefresh|TestEstateInventoryReplansAfterNativeBindingChange|TestCatalogBindingRetiredProofLimit|TestCatalogBindingReservesCapacity|TestAuthorityRouteStore|TestAuthorityRouteDoesNotPublish'
GOWORK=off GOTOOLCHAIN=local go test -tags server -modfile="$HOST_MODFILE" ./backend/pkg/plugin/resource -run 'TestHostEstateInventoryColdCoverageAcrossCatalogTypes' -bench '^BenchmarkHostEstateInventoryCatalogWidth$' -benchtime=96x -benchmem
```

`--catalog-only` proves discovery, removal and revocation without claiming detail navigation. `--control-native-detail-unavailable` checks refusal with the immutable archive. Use `--native-detail` with the matching host and a provider archive with detail routes. The no-flag legacy browser check also needs working palette detail routes for ServiceAccounts and ClusterRoles; it is not the immutable-pin refusal control. Set `ARTIFACT_DIR` outside the worktree to keep fixture-only screenshots. `--connect-gate` accepts `OMNIVIEW_ESTATE_CONNECT_PAIRS`, `OMNIVIEW_ESTATE_CONNECT_LIST_DELAY_MS`, and `OMNIVIEW_ESTATE_CONNECT_CONFIGMAPS` for fixture scaling.
