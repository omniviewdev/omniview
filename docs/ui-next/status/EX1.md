# EX1 · Remove consent (rule 36)

- Goal: an installed, enabled, compatible owner and contributor pair is active with no policy file, no grant and no continuity token. Nothing reads or writes `<state>/ui-extensions/`. Decision A28 (the owner, 2026-11-29): "Do not require them to approve extension point contributions."
- Worktree: `~/Repos/omniviewdev/worktrees/ex1-remove-policy`. Branch: `ext/ex1-remove-policy`, cut from `origin/main` 2d3f05030 and rebased onto a7c30bf12 (EX0, docs only).
- Plan: EX1 of the extension fix plan (`~/Notes/omniview/ext-fix-plan.md`, not in the repo). Track file: `status/EX.md`.
- Repos: host only. No SDK tag. The plugin contract is unchanged: plugins need not re-vendor.

## Log

- 2026-11-29 Go: `backend/extensionpolicy` deleted; `main.go`, `events.go`, `manager.go`, `extension_read_resolve.go`, `extensionread/contract.go`, `resource/extension_read.go`, `internal/auditgate/policy.json` edited; bindings regenerated with `task bindings`.
- 2026-11-29 TS: grants, policy, continuity and the policy read removed from `extensionAuthority.ts`, `extensionWindow.ts`, `useInstalledPlugins.ts`, `extensionRelated.ts`; eight host test files converted (four by sub-agents, reviewed line by line).
- 2026-11-29 Docs: RT consent bullet and the two policy sections, API read step 2 and the grant examples deleted.
- 2026-11-29 Checks: Go build, vet, `-short` and full `-race` tests of the touched packages, `-race -count=20` stress, changed-lines lint (golangci-lint v2.15.0); both tsc projects and the kit's, eslint on `ui-next` and `packages/kit`, `lint:ui-policy`, kit `verify`, `pnpm test`, `react-compiler.test.mjs`. Results below.
- 2026-11-29 Review fixes: the independent review (rule 36) found no production defect and problems in the documents, tests and comments. The events-transport paragraph was wrong and is rewritten (the behaviour is unchanged) with one test for it, and the second `extensionWindow` test's vacuous assertions are real now; stale consent wording was fixed in the runtime and API documents, in comments and test titles (`ExtensionView.test.tsx`, `extensionProjection.test.ts`, `resourceShells.ts`), in the tabs README and in one Go comment (`extension_archive.go`); `#resolve` reuses a row on owner and peer identity alone, and `ExtensionPair` is no longer exported; two open items and a documents note are recorded below. Checks of this round are under Verification.

## What was deleted

Counts are lines, `git diff -M --numstat origin/main` (a7c30bf12), not counting the two status files: **+397 / −3,132 in 55 files; excluding the generated bindings +384 / −2,841 (net −2,457).**

| Part | Files | Added | Deleted |
|---|--:|--:|--:|
| `backend/extensionpolicy/`: store, watcher, per-OS file and volume checks, policy, read, tests, README | 13 | 0 | 1,937 |
| Generated bindings: the `extensionpolicy` service, models and index (264 lines), the event constant, `eventcreate.ts`, `eventdata.d.ts` | 6 | 13 | 291 |
| Go production: `main.go` (−17), `events.go`, `manager.go`, `extensionread/contract.go`, `resource/extension_read.go` (−40), `extension_read_resolve.go` (renamed from `_consent`), `extension_read_manifest.go`, `extension_archive.go` (a comment), `auditgate/policy.json` | 9 | 25 | 89 |
| Go tests: `extension_read_resolve_test.go` (renamed from `_consent_test`), `resource/extension_read_test.go`, `resource/extension_read_native_test.go` | 3 | 43 | 49 |
| TS production: `extensionAuthority.ts` (−229), `extensionWindow.ts` (−64), `DetailOutlets.tsx`, `useInstalledPlugins.ts`, `extensionRelated.ts`, and seven files with comment-only edits | 12 | 37 | 309 |
| TS tests (nine files) | 9 | 259 | 414 |
| Docs: RT consent bullet and "Change policy…" and "Operator control" sections, stale grant wording in RT and API, API read step 2, the grant examples, a dangling "policy storage" reference, and one line of the tabs README | 3 | 20 | 43 |

Also removed with the package: `Store.Replace`, `Service.Read`, the `Change`/`AffectedBinding`/`Grant` types, `PolicyImpact`, `ExtensionGrant`, `ExtensionPolicy`, `sameConsent`, `sameFieldEdit`, `unrequestedEdit`, `replacePolicy`, `retireGrants`, `clearPolicy`, `Row.continuity`, `Binding.Continuity`, `lane.invalidate`, `invalidatePolicy`, `signedReadEdge.conditions` (and `conditionFields`, which only fed the grant check), and `ExtensionBinding.selectionGeneration` (see "Differences").

## What stays (integrity, not consent)

Closed kinds and typed points; exact protocol compatibility (`peer.edge.protocol.key !== protocol.key` in `#resolve`); per-contribution boundaries; lazy role loading with its limits; generation fencing and the retire hooks (`catalog.go:297`, `manager.go:307`, `loader.go:249,777,955,989`); the owner-declared read through the native broker (root witness, evidence checks, 128 rows / 64 KiB / 5 s, per-window lanes); `OMNIVIEW_DISABLE_UI_EXTENSIONS=1` (`extension_inventory.go:40`); the registry signature and the extracted-archive digest check (`utils.go:101-126`). The pin and contract checks in `ResolveExtensionRead` stay until EX2 replaces them.

## Resources the policy store started or held, and what references them now (rule 36)

| Resource | Where | Released by | After EX1 |
|---|---|---|---|
| Goroutine `Store.observe` (one per `attachLocked`, restarted by `Snapshot` after a lost watch) | `store.go` | watch error, or `Close` (`workers.Wait`) | gone with the package |
| `fsnotify.Watcher` on the state root and `ui-extensions` (inotify or kqueue fd and its reader goroutine); on Windows three `FindFirstChangeNotification` handles and a stop event, waited on with `WaitForMultipleObjects(INFINITE)` | `file_unix.go`, `file_windows.go` | `interrupt`/`close` | gone. The state root is no longer watched by the host. `fsnotify` stays in `go.mod` (`devserver/gowatch.go`) |
| `os.Root` handle on `<state>/ui-extensions` (`Store.handle`) and the policy file held open on POSIX (`Store.held`, against inode recycling) | `store.go` | `Close`, lost watch, layout change | gone |
| `Store.mu`, `workers`, `liveWatch.lost` | `store.go` | n/a | gone. `AllowsRead` took `Store.mu` and re-read the directory and file identity (`checkLayout`, `openFileLocked`) on every broker `current()` check, several per related read. That I/O is off the read path |
| `invalidate` callback: `invalidateReads(change)` (took `ExtensionReadService.mu`) and `app.Event.Emit("ui-extensions:policy-invalidated")`, run outside `Store.mu` on whichever goroutine saw the change | `main.go` | n/a | gone. The lock order `Store.mu` → release → `ExtensionReadService.mu` no longer exists. `ExtensionReadService.mu` is taken only by `reserveLane`, `awaitLane`, `retireWindow` and the lane's settle step |
| `defer policy.Close()` | `main.go` | process exit | gone. Exit no longer waits on `workers.Wait()` |
| Wails service `extensionpolicy.Service`, event registration, the audit allowlist entries, the generated TS binding and event constant | `main.go`, `events.go`, `auditgate/policy.json`, bindings | n/a | gone; `boundServiceTypes` has one entry fewer and the audit drift tests pass |
| On disk: `<state>/ui-extensions/` (0700), `policy.v1.json`, `.policy-<rand>` stage files | `devsession.CreatePrivateDirectoryAt`, `WritePrivateFile` | n/a | never created again. An existing directory and file are inert; nothing migrates or deletes them (ui-next is unreleased). `devsession` helpers keep other callers (`internal/devoutputs`, `internal/devsession`) |

What still cancels a read, unchanged and now covered by the tests below:

- Window retirement: `realm.OnScopeRetire(s.retireWindow)` cancels the lane's active and waiting tasks.
- Owner or contributor retirement: `OwnerLife` and `ContributorLife` (`reads.cancel()` in `replaceExtensionLocked`) cancel the in-flight read through `context.AfterFunc`.
- Caller cancellation and the 5 s deadline.

No new goroutine, lock or file handle was added. `git grep` finds no reference to the deleted package, its event or its service.

## Differences from the plan, and why

1. **Net size.** The plan estimated −3,300 / +200. This stage is +384 / −2,841 without the generated files (net −2,457). The difference is mostly one decision: `extension_read_consent_test.go` held five tests, and the plan deletes the file. Two of them (`TestReadManifest*`) test the read-manifest decoder, one the definition-mismatch refusal, one the startup override and the disable fence, and the fifth mixed consent with forged-binding, reload and altered-bytes fencing. All of that behaviour stays until EX2, so I renamed the file with `extension_read_resolve.go`, removed only its policy-store, grant and continuity steps (the mixed test is now `TestResolveExtensionReadFencesStaleAndForgedBindings`) and added `TestResolveExtensionReadNeedsNoPolicy` as the plan says: −7 lines net instead of −259. The host tests are also rewritten rather than deleted (+259 added lines in nine files, against the plan's +200 for the whole stage). **EX2: delete or rewrite `extension_read_resolve_test.go` together with `extension_read_manifest.go`** (it installs through `installSignedExtensionAs` and depends on the pins and digests).
2. **`ownerPin` and `contributorPin` stay.** The plan says "keep the pin, generation, edge and contract checks; EX2 replaces them", so `git grep -nE "ownerPin|contributorPin"` still lists the EX2 lines below. `extensionpolicy`, `ui-extensions` and `disabledBindings` return nothing outside the status files (`EX.md` and this one name them).
3. **`ExtensionBinding.selectionGeneration` is deleted** (not in the plan). It existed to survive a read-only grant edit while `generation` changed; with no grants a row is reused whole or rebuilt whole, so the two were always equal. `DetailOutlets.tsx` selects by `generation`.
4. **`signedReadEdge.conditions` and `conditionFields()` are deleted.** The grant check was their only reader.
5. **API read list.** The plan says delete API:337-338. Line 337 is the "Authorize separately" step; 338 is "Dispatch on selection", which is still true. I deleted 337, removed "and both grants" from 338, renumbered the list and changed "No read grant" to "No declared read".
6. **Tests the plan lists for deletion but whose non-consent half still runs.** Kept in a rewritten form: the context-free sidebar test (`never reads the outlet context of a context-free sidebar…`), the equal-scalars and late-result fence test (now across a source reload), and the first `extensionWindow` test (now `makes a route-less peer eligible only after its owner page is ready…`, which exercises the window's page-readiness wiring). Added one small test for what the deleted grant-stability test also covered (`keeps bindings, notifications and a live demand stable when an unrelated source arrives…`), and, after the review, one for the events transport (`withdraws every contribution when the events transport is lost…`, see "Events transport"). The plan misses the `it.each` at `extensionAuthority.test.ts:242` (field-edit continuity); it is deleted with the others. `PluginHost.detailOutlets.test.tsx:280` is deleted as listed.
7. **Test fixtures that relied on a grant narrower than the offer's requests** now make the offer request what the test needs (the contribution receives owner-declared ∩ offer-requested fields, so `describe` in `extensionFeature.test.ts` requests `fact` only, not `hidden`).

## Left for EX2 (the pins), exactly

`ownerPin`/`contributorPin` in production code: `extensionread/contract.go:10,12` (`Binding`); `extensionAuthority.ts` (`ExtensionBinding` and `#resolve`); `extensionContract.ts:21,124`; `detailPlacements.ts:163`; `sidebarMount.ts:77`; `terminalExtensionMenu.ts:337`; `extensionMenuNavigation.ts:36-37`; `extensionRelated.ts:157-158`; `extensionRoleLoader.ts:123`. In tests: `extension_read_resolve_test.go`, `extensionRelated.test.tsx`. EX2 also still owns the receipt, the pinned page route and the read fingerprints, as planned.

## Events transport (unchanged)

Losing the events transport still withdraws every contribution at once. `ExtensionWindow.listen` calls `invalidate()` on every transport change after the first (`extensionWindow.ts:116-117`): it bumps the epoch, clears every source (`clearSources`, which withdraws more than the old `clearPolicy`, which dropped only the grants) and schedules an inventory refresh. A read that finishes while the transport is down, whether it started before or after the loss, still lists the plugins but is not admitted (`live` is false); on reconnect the sources are cleared again and the inventory is read afresh. EX1 removed only the policy half of that handler (`policy()`, `clearPolicy()` and the policy read). A native window never reports a loss (`useInstalledPlugins` calls `notify(true)` once); a browser window does, through `observeEventsTransport`. `extensionWindow.test.ts` pins the behaviour (`withdraws every contribution when the events transport is lost…`), and the runtime document's sentence about it is restored without its policy wording.

## Open items (recorded, not fixed in EX1)

- **A per-source cap per point (EX4 or EX7).** Under A28 nobody approves bindings, so the 32-binding window of `#resolve` now spans every installed edge at a point, in ASCII order of the qualified offer ID. One plugin with an early-sorting ID and 32 offers whose conditions never match fills the window and hides every later plugin's contribution at that point: the review's probe put 32 never-matching offers under `aaa` and `zzz`'s tab disappeared (`eligible` was empty). The fix is a cap per contributing source per point, with a refusal sentence the Extensions page can show, not a larger global cap.
- **No kill switch between EX1 and EX5a.** The policy's `disabled`, `disabledOffers` and `disabledBindings` are gone and EX5a's `extensions` settings are not built, so the only way to turn contributions off is `OMNIVIEW_DISABLE_UI_EXTENSIONS=1` at startup. Do not tag a release between EX1 and EX5a.
- **Documents (EX2, EX5b, EX11).** The runtime, API and scenarios documents still mention grants and consent outside the lines fixed here (`grep -c -i -E 'grant|consent|operator|policy'`: 32, 14 and 15, which include EX0's status lines). EX11 replaces those documents; the lines the plan gives to EX2 and EX5b are otherwise untouched (RT 199 and 201 lost only their words about grants and consent).

## Verification (2026-11-29, macOS arm64, worktree root, `GOWORK=off GOTOOLCHAIN=local`)

Go:

- `go build ./...` ok; `go vet` of `./backend/pkg/plugin/... ./internal/auditgate/... .` clean; `GOOS=windows go vet` of the four touched packages clean (the linux cross-vet stops on Wails' CGO guard, which is not ours).
- `go test -short ./backend/pkg/plugin/... ./internal/auditgate/... .` ok (every package).
- Without `-short`, with `-race`: `./backend/pkg/plugin` 96 s, `./backend/pkg/plugin/resource` 78 s, `extensionread`, `./internal/auditgate`, `.` all ok.
- Stress: `go test -race -count=20 ./backend/pkg/plugin/resource -run 'ExtensionRead|RelatedRead|ExtensionRoot'` ok; `go test -race -count=20 ./backend/pkg/plugin -run 'ResolveExtensionRead|ReadManifest'` ok; `go test -race -count=5 ./backend/pkg/plugin -run Extension` ok.
- Changed-lines lint, the N24-L2 recipe with golangci-lint v2.15.0 (installed to `/tmp/gcl`): `0 issues.` on the 5,020-line patch.
- `task bindings` regenerated; the diff is the deletion of the policy bindings and the event entries only. `go.mod` and `go.sum` are unchanged.

UI:

- `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json` and the kit's `typecheck`: no errors.
- `eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`: clean.
- `pnpm --filter @omniviewdev/kit run verify` ok; `node --test scripts/react-compiler.test.mjs` 13 of 13.
- `pnpm test` (root, 515 files): 514 passed, 1 skipped; 11,922 tests passed, 3 skipped, in four consecutive runs. One earlier run, the first after the rewrite, passed every test but printed 65 "Vite module runner has been closed" unhandled rejections raised from `PluginHost.test.tsx` at teardown. It is not caused by this change: the import is the fire-and-forget `void import('../../settings/runtime')` in `appShellList().onChanged` (`ui-next/shell/panel/terminal/profiles.ts:155`), reached through `createTerminals` (`terminals.ts:184`), which a test can outlive on a cold transform cache. Left as is; it did not reproduce in any later run.
- Test files converted: `extensionAuthority` (16 tests), `extensionWindow` (3), `extensionFeature` (14 cases), `extensionRelated` (6), `ExtensionView` (27 cases), `PluginHost.detailOutlets` (12), `PluginHost.sidebarMount` (15), `terminalExtensionMenu` (15).

Review-fix round:

- `tsc -p tsconfig.app.json` and `-p tsconfig.test.json`: no errors; `eslint` on the five changed TypeScript files: clean; `vitest run ui-next/plugins ui-next/shell/core/tabs`: 107 files, 2,735 tests passed; `pnpm test`: 514 files passed, 1 skipped; 11,923 tests passed, 3 skipped.
- `go vet` of `./backend/pkg/plugin ./backend/pkg/plugin/resource ./backend/pkg/plugin/extensionread ./internal/auditgate`: exit 0; `gofmt` clean; changed-lines golangci-lint v2.15.0 on the branch's Go patch (2,558 lines): `0 issues.`
- Negative controls for the new transport test (rule 28; temporary edits to `extensionWindow.ts`, reverted): no `invalidate()` on a lost transport fails at `declaredPoint` still being declared; an inventory guard without `!this.live` fails at the in-flight read rejecting instead of listing the plugins; no `invalidate()` on reconnect fails at the wait for `refresh`. Each failed alone, the other two tests green.

Review focus of the plan, answered:

- No reader or writer of the policy directory is left: `git grep -nE "extensionpolicy|ui-extensions|disabledBindings"` finds only the two status files, and the plan's own `rg -n "extensionpolicy|ui-extensions|policy-invalidated|AllowsRead|retireGrants|replacePolicy" backend ui-next main.go internal packages/omniviewdev-runtime/src` returns nothing. `docs/ui-next/slices/extension-runtime-v1.md:564,567` still say "private policy file" and "watched grant file" inside the lab-evidence paragraph that EX11 deletes.
- Lanes still cancel on window retirement and on owner or peer retirement: code unchanged; `TestExtensionReadReusedWindowDoesNotInheritRetirementOrSupersession`, `TestExtensionReadLaneAbortsLateSuccessAndFailure` (its queued caller now goes away by cancelling its context, where it used to be a policy invalidation) and `TestResolveExtensionReadNeedsNoPolicy` (the retired owner's `OwnerLife` is cancelled and the binding no longer resolves) pass.
- `#resolve` keeps ASCII order and the 32 cap: the cap test builds 33 candidates over three sources and takes two earlier siblings away and back.
- The auditgate tests pass.

## Not verified

- **Real host with an owner and a contributor.** #805 admits only signed registry installs, so a registry-less host cannot run the pair; EX3's seam phase is the proof. What I did run: `OMNIVIEW_UI=next task build:server`, then `env -i PATH="$PATH" HOME="$HOME" ENGINES=chromium SEAM_PHASES=healthy,process node ui-next/plugins/e2e/seam.check.mjs` (the check's own private home and port; load average 48 at the start, rule 27): PASS for `healthy` (6.3 s) and `process` (52.3 s, which loads a plugin page, kills and reloads its process, and covers the empty window, the palette and the Plugins page). So the host starts without the policy service and event, and plugins without extensions load and reload as before. WebKit, the other phases, the kit probes and the cluster check were not run.
- Windows and Linux runtime: only the Windows `go vet` above. The deleted Windows code (`file_windows.go`, DACL checks, change notifications) had no replacement to check.
- An existing profile's `ui-extensions/policy.v1.json` is not removed or migrated; it is inert.
- The first-run teardown noise in `pnpm test` (65 "Vite module runner has been closed" errors, once): not caused by this change; the cause is read from the code (above), and it was not run against `main`.

## Dev tools

- golangci-lint v2.15.0 for the changed-lines lint: `GOBIN=/tmp/gcl go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0` (the machine's own binary is v2.11.2), then the command of `status/N24-L2.md`.
