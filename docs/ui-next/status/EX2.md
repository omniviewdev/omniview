# EX2 · Every installed plugin is a source; fence by generation, not pins (rule 36)

- Goal: registry, local-archive and development-workspace installs all publish extension points and offers; the fence is a per-load **generation** the host mints natively, not a receipt, an artifact digest, a contract fingerprint or a pin. A reload, an update, a reinstall or a rebuild retires everything bound to the old generation. Decision A28 (the owner, 2026-11-29): "In dev mode especially there should be no friction."
- Worktree: `~/Repos/omniviewdev/worktrees/ex2-generation`. Branch: `ext/ex2-generation`, cut from `origin/main` 5558b962b (the EX1 squash, #845) and rebased onto 9594a0119 (#846, a terminal tab fix in `SessionTabs`; no conflicts, no Go file in common). The first draft was stacked on `ext/ex1-remove-policy` and moved onto main when EX1 merged (the trees were identical).
- Plan: EX2 of the extension fix plan (`~/Notes/omniview/ext-fix-plan.md`, not in the repo). Track file: `status/EX.md`.
- Repos: host only. No SDK tag. The `PluginInfo` binding changed (`extension` is `{ generation, manifest?, error? }`, `extensionRefused` and `hasPage` semantics): the Kubernetes plugin re-vendors before building against EX2 (K1b).

## Log

- 2026-11-29 Go: `extension_inventory.go` rewritten (one `extensionInstall` per load: generation, life context, declared reads decoded once); new `extension_reads.go`; receipt, archive observer, JS parser, second and third manifest decoders, stamp files, pinned page route deleted; `archive_transaction.go`, `installer.go`, `loader.go`, `uninstall_cleanup.go`, `utils.go`, `manager.go`, `service_wrapper.go`, `types/plugin_record.go`, `extensionread/contract.go`, `plugin_asset_handler.go`, `main.go`, `internal/auditgate/policy.json` edited; `go mod tidy` drops `tdewolff/parse`; bindings regenerated with `task bindings` (two files).
- 2026-11-29 TS: pins and artifacts replaced by generations in `inventory`, `pluginStore`, `importBundle`, `extensionWindow`, `extensionContract`, `extensionAuthority`, `extensionRoleLoader`, `extensionRelated`, `extensionMenuNavigation`, `detailPlacements`, `detailScope`, `sidebarMount`, `terminalExtensionMenu`, `PluginHost`; ten test files converted (three sub-agents for eight of them; the new renderer tests were read line by line).
- 2026-11-29 Docs: RT "Admit declarations, not code" says any installed, enabled, running plugin, bounded reads and generation fencing; API reference no longer says "verified installed owner" or "artifact pin".
- 2026-11-29 Checks: results under Verification.

## What was deleted

Counts are lines, `git diff -M --numstat origin/main`, not counting this file: **+1,334 / −2,985 in 59 files; excluding the two generated binding files +1,311 / −2,938 (net −1,627).**

| Part | Added | Deleted |
|---|--:|--:|
| Go production (`extension_inventory.go` 499 → 310, `extension_reads.go` +124, `extension_archive.go` −353, `extension_module.go` −425, `extension_read_manifest.go` −511, `extension_read_resolve.go` −168, three stamp files −68, archive/loader/installer/utils/manager/handler edits, `go.mod`, `go.sum`, audit reason) | 327 | 2,022 |
| Go tests (`extension_inventory_test.go` 475 → 570, `extension_reads_test.go` +204, `extension_read_resolve_test.go` −252, two FIFO helpers, handler test, broker test +15) | 689 | 625 |
| TS production | 85 | 150 |
| TS tests (ten files) | 185 | 122 |
| Docs (RT admission section, API reference) | 25 | 19 |
| Generated bindings (`servicewrapper.ts`, `types/models.ts`) | 23 | 47 |

Removed with them: `extensionReceipt`, `extensionFile`, `archiveExtensionInventory`, `extensionReadCache`, `manifestVerifier`, `admittedReadManifest` and its fingerprints (`sealRead`, `readFingerprint`), `pinnedInstall`, `ReadPinnedPageFile`, `finishExtensionRead`, `ExtensionRefused`, `ExtensionSource.{Pin,PageDigest,Features,Views}`, `Binding.{OwnerPin,ContributorPin}`, the `verified/<pin>/<generation>/` URL and its resolve guard, `sha256`/`digest` in `extensionContract.ts`, `sameNames`, `ExtensionBinding.{ownerPin,contributorPin}`, `DeclaredExtensionPoint.{ownerPin,contract}`.

## What replaces the fence (rule 36)

A generation is `rand.Text()` issued in `setExtensionLocked`, called from every load (`loadPluginLocked`, twice) and from the archive rollback that resumes the original runtime. `replaceExtensionLocked` cancels the previous load's `life` under `recordsMu`; unload, stop, shutdown, crash, disable and the next load all go through it. A load is *current* only while it is the slot's install, its state machine is Running, no archive publication is pending and its process is up (`extensionCurrentLocked`).

| Where a pin was compared | Was | Now |
|---|---|---|
| `ResolveExtensionRead` (broker input) | `pinnedInstall(id, pin, generation)` for owner and peer, fingerprints of the read and the contract | `currentInstall(id, generation)` for both, the owner's declared read ID equal to `key.Read` (manifest decoded once per generation), both re-checked under `RLock` after the I/O |
| `ReadExtensionAsset` | pin, generation, digest of every member | `readCurrentAsset`: current before **and** after a containment-checked read |
| `ReadPinnedPageFile`, `/_/plugins/<id>/verified/…` | pin, generation, indexed page members | deleted; the owner page is the ordinary route and the store loads it again when its generation changes |
| `extensionread.Binding` | `OwnerPin`, `ContributorPin` | `OwnerGeneration`, `ContributorGeneration`, `Read` (the read ID) |
| `replaceSources` | pin regex, `next.pin !== source.pin`, then generation | `next.generation !== source.generation` withdraws and re-prepares; the same generation with other bytes is withdrawn and stays refused |
| `#resolve` (binding) | `ownerPin`, `contributorPin` | `ownerGeneration`, `contributorGeneration`; the role export arrays come from the prepared source |
| `extensionContract` | `ownerPin`, digests | `sourceGeneration` |
| `detailPlacements`, `sidebarMount`, `terminalExtensionMenu` (three sites), `detailScope` | `info.ownerPin === artifact.pin && info.sourceGeneration === artifact.generation` | `info.sourceGeneration === entry.generation`: a page loaded for one generation places only that generation's points |
| `extensionMenuNavigation.menuDestination` | both pins and both generations equal | both generations equal |
| `extensionRelated` (request body) | pins, generations, read digest | generations and the read ID |
| `extensionRoleLoader` | `ReadExtensionAsset(peer, pin, generation, role)` | `(peer, generation, role)` |
| `pluginStore.load` | `artifact.pin` and generation | `generation` (reload when it differs) |
| `importBundle` | `verified/` URL, `redirect: 'error'`, resolve guard | the plain entry URL, as before #805 |

What now prevents each of the four, and its test:

- **(a) A response for a retired generation is accepted.** Native: the broker re-resolves the binding before dispatch, after the provider returns and at disclosure (`relatedReadAdmission.current`, `readPage`, `disclose`), and `ResolveExtensionRead` is false for any generation that is not the running load's; the old load's `OwnerLife`/`ContributorLife` are cancelled at retirement. Renderer: `useExtensionRelated` publishes only while `authority.readScope(demand)` holds, and a replaced source swaps the row, so the demand is gone. Tests: `resource` `TestExtensionReadNativeDispatch…/an answer whose generation retired while the owner was reading is never delivered` (a complete page is dropped, with a positive control on the same provider), `TestResolveExtensionReadRefusesRetiredGenerations` (13 forged bindings, then a contributor and an owner reload, with the cancelled lives), `extensionRelated.test.tsx` `drops the answer of a retired generation`.
- **(b) Code from a replaced load runs for a new binding.** Native: `ReadExtensionAsset` answers only the load that issued the generation, before and after the read. Renderer: loaded code is cached by the frozen export array of one prepared source (`bySource`), and `prepareExtensionSource` builds new arrays for every prepared source, so a new generation never shares code with the old. Tests: `TestExtensionSourceForEveryOrigin` (after a reload the old generation reads nothing, the new one reads), `TestExtensionAssetReadIsBoundedAndContained/a read that spans a reload` (through the `readCurrentAsset` seam: bytes read across the reload do not escape), `ExtensionView.test.tsx` `never runs the code of a replaced load for the new binding` (the two loads return different text).
- **(c) An asset of plugin A is served as plugin B's.** A generation is looked up by plugin ID (`extensionInstalls[id]`, `generation` equal), so A's generation opens nothing of B; `assetsRoot` opens `plugins/<id>/assets` one directory at a time and refuses a link at the plugin directory, at `assets` and at the member, so an in-tree redirect to A's files is refused; the renderer's decoder refuses a manifest whose `id` is not the installed ID (`wire.ts:295`). Test: `TestExtensionAssetIsNeverAnotherPluginsAsset` (a generation names one plugin; three redirects, each with a control that a plain read of B's module returns A's, and a positive control that B reads its own first).
- **(d) A rebuild mid-read leaves a mounted view bound to old code.** Native: a read that spans a reload, update or retirement gets nothing; the old load's life is cancelled when the new one replaces it, so blocked related reads end. Renderer: a source with a new generation is withdrawn before anything is awaited, which aborts every demand bound to it; a module text that arrives afterwards is not linked or executed. The owner's own page is loaded again when its generation changes, and until then places nothing for the new generation. Tests: `ExtensionView.test.tsx` `retires a mounted view whose source was rebuilt while its code was being read` (the `execute` spy is never called, the signal is aborted, the read is cancelled), `TestExtensionSourceFollowsAnArchiveUpdate` (a candidate that is Running before its commit is not current; the committed one is announced under a new generation), `TestExtensionSourceFollowsAnArchiveRollback`, `pluginStore.test.ts` `a new generation reloads the page`.

## Resources added or removed (rule 36)

| Resource | Where | Released by | After EX2 |
|---|---|---|---|
| Receipt file `<state>/.ui-archive-<id>.json` (create 0600, write, fsync, rename, directory fsync, remove on dev install and uninstall) | `extension_inventory.go` | n/a | never written or read again. An existing file is inert. |
| `extensionReadCache`: a mutex, a hash verifier with scratch buffers, a cached `FileInfo` and change stamp, a per-source cancel | `extension_read_resolve.go` | `replaceExtensionLocked` | gone. The per-load `context.WithCancel` (one per install, stored in `extensionInstall.life`) replaces its cancel and is cancelled in the same place. |
| `sync.Once` per install and its decoded read index | `extension_reads.go` | with the install | added. The first related read of a load reads and decodes the owner's manifest (≤256 KiB); later reads take no lock but the `Once`. |
| `recordsMu` | `extension_inventory.go` | n/a | no new acquisition order: `currentInstall` and `extensionCurrent` take `RLock`; `setExtensionLocked`, `replaceExtensionLocked`, `retireExtension*` run under `Lock` as before. No manifest I/O under the lock. `ReadExtensionAsset` and the listing do their I/O after releasing it and re-check. |
| `os.Root` handles | `assetsRoot` | `defer Close` | three per read or listing row (plugins root, plugin, assets), closed before return; the member file is closed by `readRegularFile`. Before: the same three plus the verified member. A FIFO is `Lstat`-ed first and opened `O_NONBLOCK` only when regular. |
| Goroutines | | | none added or removed. The broker lanes and `context.AfterFunc` hooks are unchanged. |

The listing does more reads than before for a non-extension plugin: a UI plugin costs one `Lstat` of `assets/extensions.v1.json` (plus the three directory opens). A current source also reads the manifest, as the receipt path did, bounded to 256 KiB.

## Differences from the plan, and why

1. **The rollback emit is conditional on the restored plugin publishing a source, not unconditional.** The plan says to emit `EventInventoryChanged` whenever the original runtime is restored. Six existing tests (`archive_commit_boundary_test.go`, `archive_dead_runtime_test.go`, `installed_native_upgrade_test.go`, `installer_test.go` ×3) assert that a rejected replacement announces no inventory change, which is the invariant "an existing inventory consumer must not observe a successful replacement"; an unconditional emit fails seven subtests. A window only needs the event when a source's generation changed, so `rollbackArchive` emits when `GetPlugin` of the restored plugin carries an `Extension`. The plan's review focus (the archive tests pass) holds without touching those tests.
2. **`hasPage` is computed from the files for every non-builtin UI plugin that ships a manifest**, whether or not its load is current, and stays unset for one that ships none. The plan sets it only while a load is current, which would turn a stopped, crashed or startup-disabled route-less contributor into a page load that 404s and shows as a failed plugin. A pending archive publication still answers `false`.
3. **`readCurrentAsset` takes the byte reader as a parameter.** It is the seam that lets a test land a reload between the read and the second check; `ReadExtensionAsset` passes `pm.readAsset`.
4. **The directory descent of today's `openDirectDirectory` is kept** (`Lstat`, `OpenRoot`, same-file check) instead of a bare `OpenRoot(id)`, because `os.Root` follows a link that stays inside the plugins directory and that would pass A's files off as B's (c).
5. **`prepareExtensionSource` is still `async`** with nothing to await; making it synchronous changes when points appear and leaves `source.pending` set (the caller assigns it after the function has cleared it). `replaceSources`'s contract is unchanged.
6. **RT:171-201 keeps items 2 and 4** (the closed decoder, the explicit edges and exact protocol match), which stay true, and replaces items 1 and 3 and the three paragraphs with the three sentences of the plan. EX11 consolidates the rest.
7. **`.mjs` is gone from `forceMimeType`** (only the pinned route served it) and the pinned-route test became `TestPluginAssetIsServedAsItsDeclaredType`, which keeps the content-type and `nosniff` coverage of the ordinary route that #805 added.
8. **`extensionOwnerID` also refuses `host`, `visuals` and `navigation`**, as the read endpoints did; the renderer's decoder refuses them too.
9. **`ListPlugins` no longer re-validates every row after the last read** ("a prior row may have retired"). Each row is checked right after its own read, and every consumer fences by generation; the window's `epoch` already rejects a list that started before an invalidating event.
10. **Size.** The plan estimated −2,650 / +600 (net −2,050). This stage is +1,311 / −2,938 without the generated files (net −1,627). The deletions are larger than estimated; the additions are larger because of tests: fifteen Go test functions with their subtests and a broker subtest (the plan names three), a registry-signed install helper, the FIFO helpers, six renderer tests added or rewritten and the conversions. `extension_inventory.go` is 310 lines (plan: about 220) because it keeps the listing's `hasPage` rule and the three-step descent; `extension_reads.go` is 124 (about 120).

## Other meanings of "receipt" that remain

`git grep -nE "ownerPin|contributorPin|OwnerPin|ContributorPin" -- backend ui-next packages` returns nothing. "receipt" remains in code with other meanings: the native member and view receipts of resource source views (`resource/source_*.go`, `resource/extension_root.go` "view receipt", `packages/omniviewdev-runtime/src/resource/v2/{host,sourceView}.ts`, `extensionRoot.test.ts`); "receipt time" in `metric/finite_*.go` and a generated SDK comment; the dev workspace's "completed receipt" of its links (`devserver/composition_test.go`, `workspace_selection_test.go`); test receipts of native child processes (`installed_native_upgrade_test.go`, `resource/native_child_integration_test.go`, `source_child_integration_test.go`); `ack-on-receipt` in the terminal probes (`ui-next/shell/probes/terminal-*`). None refers to an extension pin or an install receipt.

## Open items (recorded, not fixed in EX2)

- **A link-runtime dev plugin publishes no source.** `plugin.dev.link` installs `plugin.yaml` only (`ExcludeUI`) and serves the UI from Vite, so `plugins/<id>/assets/extensions.v1.json` does not exist and nothing is published. The archive runtime of `omniview-dev workspace` and any local archive do. Reading a manifest from the linked source tree is a separate decision (EX3 proves the real host).
- **Page files can change within a generation.** Without a digest nothing stops an in-place edit of `assets/entry.js` or a role module between two reads of one load, by design (A28); a rebuild is a reload and gets a new generation. A manifest edited in place keeps its first decoded reads natively and is refused by the renderer.
- **Documents.** RT still names pins and consent at lines 151, 371, 409, 552 and 569, and the scenarios document at its read steps; EX5b and EX11 replace them.
- **The per-source cap per point** (EX1's open item) is untouched.

## Verification (2026-11-29, macOS arm64, worktree root, `GOWORK=off GOTOOLCHAIN=local`)

Go:

- `go build` of the touched packages and `.` ok; `go vet` of `./backend/pkg/plugin ./backend/pkg/plugin/resource ./internal/auditgate .` clean; `GOOS=windows go vet` of `./backend/pkg/plugin ./backend/pkg/plugin/extensionread ./backend/pkg/plugin/types` clean; `gofmt -l` clean.
- `go test -race -count=1` without `-short`: `./backend/pkg/plugin` 107.7 s, `./backend/pkg/plugin/resource` 89.4 s, `extensionread`, `./internal/auditgate`, `.` all ok.
- Stress: `go test -race -count=5 -run 'Extension|DeclaredReads|ResolveExtensionRead|PublishesExtensions|UnpackPluginArchive|Archive|Install' ./backend/pkg/plugin` ok (97.5 s); `go test -race -count=5 -run 'ExtensionRead|RelatedRead|ExtensionRoot' ./backend/pkg/plugin/resource` ok.
- Full packages, `go test -race -count=5` (the plan's rule 36 stress): `./backend/pkg/plugin` ok (485.4 s), `./backend/pkg/plugin/resource` ok (385.4 s), `extensionread`, `./internal/auditgate` and `.` ok.
- The review's stress, run as a throwaway test (`TestThrowawayExtensionStress`, not committed, see Dev tools), `go test -race -count=1`: 25 reinstalls of the same local archive while eight goroutines spin `ListPlugins` and `ReadExtensionAsset`: passed in 1.5 s with 881,095 listings, 3,126 answered reads (each exactly the module of the archive) and 55 refusals, no data race, no other answer and 25 distinct generations.
- The first run found one deadlock in my own test (a state-change callback that listed the plugin while the state machine held its lock) and the six archive tests of difference 1; both fixed.
- `go mod tidy` leaves `tdewolff/parse` out and a clean diff; `task bindings` regenerated two files only.
- Changed-lines lint, the N24-L2 recipe with golangci-lint v2.15.0, committed branch against `origin/main` (60 files): the first run found two `govet` shadow findings in `extension_reads_test.go`, fixed; the run after the fix: `0 issues.`

UI:

- `task packages` first (the runtime's `dist` carries the new `ReadExtensionAsset` signature); the tracked shim and `dist/.gitkeep` were restored afterwards.
- `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json` and the kit's `typecheck`: no errors. `eslint ui-next packages/kit --report-unused-disable-directives` and `pnpm lint:ui-policy`: clean. `pnpm --filter @omniviewdev/kit run verify` ok. `node --test scripts/react-compiler.test.mjs` 13 of 13.
- `pnpm test` (root), on the tree rebased onto 9594a0119: 514 files passed, 1 skipped; 11,928 tests passed, 3 skipped. Two earlier runs failed tests that are not extension tests, both while other agents held the machine (load average 55 to 63): `xtermEngine.test.ts` (file links under a resting pointer) before the rebase and two `App.test.tsx` tests after it; each file passes alone and the full suite passed on the rerun. `tsc` (both projects), `eslint ui-next packages/kit`, `lint:ui-policy` and `go vet` were run again on the rebased tree: clean. The Go `-race` runs and the lint above are of the tree before the rebase, which brought no Go change.
- Renderer tests added or rewritten for this stage: `pluginStore.test.ts` (`a new generation reloads the page`, a load in flight when the generation changes is dropped), `extensionWindow.test.ts` (a row with `extension.error` publishes no source), `extensionRelated.test.tsx` (`drops the answer of a retired generation`), `ExtensionView.test.tsx` (`never runs the code of a replaced load for the new binding`, `retires a mounted view whose source was rebuilt while its code was being read`).
- Rule 28: the renderer tests were not mutated against the production code; the Go tests for (c) carry their own controls (a plain read through each redirect returns A's bytes, and B's own read succeeds before the tamper), and the broker test for (a) has a positive control on the same provider.

## Not verified

- **A real host with an owner and a contributor.** EX3's seam phase is the proof; nothing here started the host. Plugins without extensions: covered by `TestExtensionHasPageFollowsTheManifest` (`plain` keeps `hasPage` and `extension` unset) and the unchanged archive tests.
- **Windows and Linux runtime.** Only the Windows `go vet`. The FIFO and symlink subtests skip where the platform cannot create them.

## Dev tools

- golangci-lint v2.15.0 for the changed-lines lint: `GOBIN=/tmp/gcl-ex2 go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0`, then the command of `status/N24-L2.md`.
- Throwaway stress (rule 36 review focus), deleted after the run: a test in `backend/pkg/plugin` that installs one local archive 25 times with `InstallPluginFromPath` while four goroutines call `ListPlugins` in a loop and four more call `ReadExtensionAsset("flux", <generation of the listed row>, "views")`, counting answers and refusals and failing on any answer that is not that archive's module; run with `go test -race -run TestThrowawayExtensionStress -v ./backend/pkg/plugin`.
