# EX2 · Every installed plugin is a source; fence by generation, not pins

PR #848, merge `a16ea0c85`. What it does: [host reference, "Sources and generations"](../slices/extension-runtime-v1.md#sources-and-generations). Rule 36 stage (locking, file handles, uninstall and update).

Worktree `~/Repos/omniviewdev/worktrees/ex2-generation`, branch `ext/ex2-generation`, cut from `origin/main` `5558b962b` (EX1) and rebased onto `9594a0119`. PR: <https://github.com/omniviewdev/omniview/pull/848>.

A generation is `rand.Text()` issued in `setExtensionLocked` on every load (and when an archive rollback resumes the original runtime). `replaceExtensionLocked` cancels the previous load's `life` under `recordsMu`; unload, stop, crash, disable and the next load all go through it. A load is *current* only while it is the slot's install, its state machine is Running, no archive publication is pending and its process is up (`extensionCurrentLocked`). Net change about −1,500 lines: the receipt, the archive observer, the Go JS parser, the second and third manifest decoders, the read fingerprints and the pinned page route are gone; `ownerPin` and `contributorPin` no longer exist anywhere.

## What prevents a stale answer, stale code, a foreign asset and a half-rebuilt view

| Threat | Fence | Test |
|---|---|---|
| A response for a retired generation is accepted | The broker re-resolves the binding before dispatch, after the provider returns and at disclosure; the old load's `life` is cancelled at retirement; the renderer publishes only while `authority.readScope(demand)` holds | `TestExtensionReadNativeDispatch…/an answer whose generation retired while the owner was reading is never delivered`; `TestResolveExtensionReadRefusesRetiredGenerations`; `extensionRelated.test.tsx` "drops the answer of a retired generation" |
| Code from a replaced load runs for a new binding | `ReadExtensionAsset` answers only the load that issued the generation, before and after the read; loaded code is cached by the frozen export array of one prepared source, never shared across generations | `TestExtensionSourceFromRegistryAndArchiveInstalls`; `TestExtensionAssetReadIsBoundedAndContained/a read that spans a reload`; `ExtensionView.test.tsx` "never runs the code of a replaced load for the new binding" |
| An asset of plugin A is served as plugin B's | A generation is looked up by plugin ID; `assetsRoot` descends one directory at a time and refuses a link at the plugin directory, `assets` and the member, with a same-file check between inspection and open | `TestExtensionAssetIsNeverAnotherPluginsAsset`; `TestADirectoryReplacedAfterItWasInspectedIsNotOpened`; `TestAFileReplacedAfterItWasInspectedIsNotRead` |
| A rebuild mid-read leaves a mounted view bound to old code | A read that spans a reload gets nothing; a source with a new generation is withdrawn before anything is awaited, and module text that arrives later is not linked or executed | `ExtensionView.test.tsx` "retires a mounted view whose source was rebuilt while its code was being read"; `TestExtensionSourceFollowsAnArchiveUpdate`; `TestARefusedUnloadResumesTheOriginalUnderANewGeneration` |

Each guard has a test that fails without it (`extension_guards_test.go` and the tests above were run against a one-string mutant of the guard they are named for).

## Decisions

- **A rollback announces an inventory change only when the restored plugin publishes a source.** Six existing archive tests assert that a rejected replacement announces nothing; a window needs the event only when a source's generation changed.
- **`hasPage` is computed from the files** for every non-builtin UI plugin that ships a manifest, current or not, so a stopped route-less contributor is not turned into a page load that 404s.
- **The directory descent keeps `Lstat`, `OpenRoot` and the same-file check** instead of a bare `OpenRoot(id)`: `os.Root` follows a link that stays inside the plugins directory, which would pass A's files off as B's.
- **`extensionOwnerID` refuses `host`, `visuals` and `navigation`**, as the read endpoints did; the decoder refuses them too.
- **A development record published nothing in this stage** (a link has no assets of its own and an earlier archive install's files would otherwise be published under a fresh generation); EX2b serves a link's source from its dev server.
- **`ListPlugins` from a state-machine observer self-deadlocks** (the machine runs observers under its own lock); no production caller does it, and `registerStateObserver` and `ListPlugins` say so.
- "receipt" still appears in code with other meanings (resource source-view receipts, `metric/finite_*.go`, the dev workspace's link receipts, test receipts, the terminal probes' `ack-on-receipt`); none is an extension pin or install receipt.

## Limits (accepted under A28)

- Without a digest nothing stops an in-place edit of `assets/entry.js` or a role module between two reads of one load; a rebuild is a reload and gets a new generation. A manifest edited in place keeps its first decoded reads natively, and the window refuses that source until the next reload.
- A hard link is accepted: `beta/assets/views.js` hard-linked to `alpha/assets/views.js` reads as beta's. Making the link needs write access to beta's own directory, which holds beta's code.
- The commit-uncertain archive path announces nothing: `archivePublicationFailure` (`backend/pkg/plugin/archive_transaction.go:409`) ends with the candidate running and its publication pending, so its source and page are hidden and no inventory event tells the window.

## Not verified

A real host with an owner and a contributor (EX3's seam phase is that proof); Windows and Linux (only `GOOS=windows go vet`; FIFO and symlink subtests skip where the platform cannot create them; reserved names and junctions were not run).

## Log

- 2026-11-29 done (Go): `extension_inventory.go` rewritten (one `extensionInstall` per load: generation, life context, declared reads decoded once); new `extension_reads.go`; the receipt, archive observer, Go JS parser, extra manifest decoders, read fingerprints and pinned page route deleted.
- 2026-11-29 done (TS, docs): pins and artifacts replaced by generations in the window's inventory, page store, loader, authority and role loader; the reference's admission section rewritten.
- 2026-11-29 review (rule 36, an independent reviewer): a dev link no longer publishes the stale assets of an earlier archive install; guards that no test failed without got tests (`extension_guards_test.go`); three renderer tests were rewritten to fail for their own guard.
- 2026-11-29 finished: PR #848 merged `a16ea0c85`. Exit test: Go build, vet and `GOOS=windows go vet`; full `-race` tests and `-race -count=5` stress of the touched packages; `pnpm test` 514 files, 11,928 tests; kit `verify`: all ok. No real host was started (EX3 is that proof). Next: EX3; EX2b before any claim that dev mode has no friction.
