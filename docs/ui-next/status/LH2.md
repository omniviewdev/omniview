# LH2 · A plugin's own saved data

Goal: a new-UI bundle reads and writes its own JSON keys with compare-and-swap, and a second window follows. Plan: `~/Notes/omniview/landing-held-plan.md` §3 (LH2 row), §4.4, §5, §6; ruling R10 noted in `decisions.md`. Host only (runtime entry, Go data controller, the extension runtime copy, the packager, the fixture and the seam); no Kubernetes word anywhere.

Worktree `~/Repos/omniviewdev/worktrees/lh2-plugin-data`, branch `landing/lh2-plugin-data`, rebased on `origin/main` `9b47c3d18` (LH4a) after the review.

## What was built

- **`pluginData({ pluginID, key })`** in `@omniviewdev/runtime/ui/v1` (`packages/omniviewdev-runtime/src/ui/pluginData.ts`): `{ subscribe, getSnapshot(): { phase, value, revision }, swap(expectedRevision, value), refresh() }` over the existing `GetSnapshot` and `CompareAndSwap` of the data service. **No new Wails method**: `task bindings` is not needed and the audit policy is untouched.
  - One store per plugin and key per window. The first subscriber makes the first read; the last one lets go of the events. Equal revisions change nothing and tell nobody. `phase` is `loading`, `ready` or `error` (a failed read keeps the last value and revision). An absent key is `value: undefined, revision: ''`; a stored JSON `null` has a revision.
  - **Reads**: one at a time. `refresh` and `swap` are answered by **the first read that starts after the call**, so what is asked while a read is out shares the one read that follows it and a stream of events never holds an answer. A read or a swap that the host does not answer within **10 s** is given up (the `error` phase, `failed`) and its late answer is dropped.
  - `swap` never rejects. It answers `swapped`, `conflict`, `refused` (`not-json`, `too-large`: before the host is asked) or `failed`, and reads the key again after every host answer, before it resolves. The plan did not give the answer's shape; this is it.
  - **A subscriber that throws** costs the others, and the caller of `swap` or `refresh`, nothing: each listener runs in its own `try` and the error is rethrown from a microtask.
  - Reads again on `plugin/data/changed` for its plugin and key and on `onEventsReconnect` (listened to before the first read goes out).
- **Go** (`backend/pkg/plugin/data/controller.go`, `main.go`): `NewController(logger, state, changed func(Changed))`; the controller tells `{ pluginID, key }` (`ChangedEvent = "plugin/data/changed"`) after a successful `Set`, a swap that wrote and a `Delete` that removed a file, after the write is committed and the lock is released. A refused swap, a delete of a key that was not there and a failed write tell nothing. `main` emits it with `app.Event.Emit`. **`CompareAndSwap` refuses a value over 8 MiB of compact JSON** (`ErrValueTooLarge`, counted as the page's `JSON.stringify` does): a host-safety limit far above the accessor's own 512 KiB, which stays client-side for new-UI callers, because the previous UI's functional updates write through it; `Set` is not bounded.
- **Withheld** from a contributor's copy (`extensionRuntime.ts`: `Withheld = 'extensionRootOf' | 'pluginData'`, and the fail-closed export test), and **the packager refuses an import of `pluginData` by name** in a contributor's module, as it does `extensionRootOf` (`packages/omniviewdev-vite-plugin/src/extensions/module.ts`; a type-only import of `PluginData` goes through; a changeset for `@omniviewdev/vite-plugin`).
- R10 and the broadcast noted in `decisions.md`; the paragraph at the head of `contract/v1.ts` (a new name of the curated entry and not a contribution member: feature-tested, `typeof pluginData === 'function'`); API report, changesets, `extension-*-v1.md`.
- **Fixture and seam**: the extension owner's lobby has a "Press" button and a `Presses: N` status (`LobbyPresses`, feature-tested) saved in key `lobby-presses`; seam phase `extensions`, step 9, three controls (`presses-saved`, `presses-kept`, `presses-follow`).

## Review of 2026-11-30 (Main)

1. **Three mutants survived**: swap sending the store's revision, `refresh` not waiting for a read that is out, the first of two subscribers leaving stopping the events. Three tests: a caller that is behind gets a conflict and the key is not replaced; a swap made while a read is out is answered only after a read that started once the host had answered; two subscribers.
2. **Throwing subscriber**: contained as above; a test (the others are told, `swap` and `refresh` resolve, the error is reported from a microtask).
3. **Answers and a hung host**: the first-read-after-the-call rule and the 10 s bound above; tests (a refresh is not held behind events that go on arriving; a hung read is the error phase, a hung swap is `failed`, and a late answer is dropped, on fake timers).
4. **Packager**: the import is refused at build time; test rows for both names (`extensions-v1.test.ts`), the run-time withholding stays.
5. **Server-side size bound** (the lead's decision, not to break the previous UI): `CompareAndSwap` refuses a value over 8 MiB of compact JSON, a limit of the host's own that is far above the accessor's 512 KiB; `Set` is unbounded. Go test: a value just over 8 MiB (by one byte, and by bytes with fewer characters) is refused with nothing written and nothing told, 600 KiB is accepted, the count is exact at the limit, HTML is not counted escaped, `Set` is not bounded, and the limit is 8 MiB.
6. **Docs**: `plugin/data/changed` is a broadcast to every window and session; any code can see THAT plugin X wrote key K, and when, never the value (R10 note, contract head, `extension-api-v1.md`).

## Open items

- **Legacy callers may write up to 8 MiB through `CompareAndSwap` and without bound through `Set`; tighten when the old UI is removed.** The previous UI's `usePluginData` writes plain updates through `Set` and functional updates through `CompareAndSwap`. The previous Kubernetes plugin UI stores folder images in `cluster_icon_assets` (each at most 140,000 characters of data URL, no cap on the array) and adds one with `setIconAssets((current) => [...current, entry])`, a functional update, so a 512 KiB bound on `CompareAndSwap` would have broken it. Bounding `Set` needs the owner's ruling (the plan lists "limits on legacy `Set`" under must-not-include).
- **The remote gateway** (`internal/auditgate/policy.json`, lines 59 to 64; not built) denies `GetSnapshot` and `CompareAndSwap` and drops this event: a remote view-only browser would show the `error` phase of every `pluginData` store.
- **`write` has no fsync** (pre-existing): the replace is atomic by rename and not durable across a power loss.
- **The seam's three controls perturb only the readout half** (each hides the readout of the window it reads). The product-side faults were run as mutants on the real host instead (the host never tells, the accessor ignores the event, a swap that writes nothing: each fails step 9), not as controls of the phase.
- **Reconnect is unit-tested only** (a mocked `onEventsReconnect`). A real-host step would follow `settingsReconnect` (`routeWebSocket` on the window's events socket, then `ws.close`); a deterministic version needs a deaf proxy while the press is made and a control that perturbs the reconnect itself, which was not small.
- The 10 s bound (`ANSWER_MS`) is a judgement, not a measurement.

## Exit test (a person's view, real host, server mode)

On the owner fixture's lobby: "Presses: 0", press, "Presses: 1"; the page is loaded again (a new document), "Presses: 1"; a second window (a second page of the host, never loaded again) opens the lobby and says 1, a press in the first makes it say "Presses: 2" with no reload. Native window not run.

## Tests and mutants

- Accessor (`pluginData.test.ts`, 14): first read and one store; absent and `null`; swap and a half-written failure; conflict re-read; refusals and the exact 512 KiB; event, reconnect, ordering and letting go; read failure; one at a time; and the six of the review. **29 of 29 mutants killed**, among them the reviewer's three, a listener that throws (uncontained, swallowed), an answer at the end of the loop, no timeout on a read or a swap, and the timeout at 5 s and 20 s.
- Go (`changed_test.go`, `limit_test.go`): the event after each write and none after a write that changed nothing, told after the commit and outside the lock; the size bound. **21 of 21 mutants killed** (14 of the event, 7 of the bound: the check removed, an off-by-one, the newline counted, HTML escaped, the limit changed to 4 MiB and to 16 MiB, `Set` bounded).
- `extensionRuntime.test.ts`: the copy with `pluginData` added is killed by two tests; leaving the name unclassified fails the type check. Packager: removing `pluginData` from the withheld names fails the new rows.
- Seam, on the real host (Chromium): never telling (Go), ignoring the event (accessor) and a swap that writes nothing (Go) each fail step 9.

## Gates

On the rebased tree (`9b47c3d18` plus the branch), 2026-11-30, machine load average 10 to 18 (`uptime`, rule 27):

- Root `pnpm lint` 0 errors and the 8 baseline warnings (a first run found two `@stylistic/quotes` errors in the packager's new table; fixed and run again); `tsc -p tsconfig.app.json` and `tsconfig.test.json`; `pnpm lint:ui-policy`; `pnpm lint:css`; kit `verify`.
- Runtime tests 1,131 passed (with `CI` unset: `resourceErrorTransport.test.ts` needs `C02_ERROR_CORPUS` when `CI=true`, which CI's own job generates) and `api:check` (the report did not change); packager tests 82 (81 passed, 1 skipped: the real supervisor needs its built CLI).
- Root `pnpm test` on a cold transform cache 12,562 passed; `react-compiler.test.mjs` 13; `seam-shards.mjs check` ok (341 controls in 27 units) and the CI script tests 283.
- Go: build, vet, Windows vet, `-race` tests of `backend/pkg/plugin/data`, changed-lines golangci-lint v2.15.0 (0 issues).
- `task packages` and `OMNIVIEW_UI=next task build:server` after the last edit; seam phase `extensions` passed in WebKit (21.8 s) and Chromium (19.7 s), and all 158 control runs of the group (79 in each engine) are detected with their own words, `presses-saved`, `presses-kept` and `presses-follow` among them.

## Dev tools

Throwaway harnesses in `/tmp/lh2-mutants` and `/tmp/lh2-gates.sh` (not committed): `js2.mjs`, `go.mjs`, `host.mjs` apply one mutant at a time and restore; `seam-mutant.mjs` rebuilds the server and runs the seam in Chromium; the review's probe is in `/tmp/lh2rev`.

## Not verified

The native window (WKWebView), Windows and Linux runs; the other seam phases; the kit probes; the Pods check; a host restart with the count in place (the reload is of the page, not of the host); the events connection cut on the real host; CI itself.

## Log

- 2026-11-30 plan read; worktree cut from `c594aabcd`; baseline host built; red seam step on the real host (the host had no `pluginData`: "timed out waiting for Presses: 0"), committed with the red tests.
- 2026-11-30 accessor, Go event, withheld name and docs; seam green in both engines; controls and mutants; Go lint reproduced and the controller restructured.
- 2026-11-30 review fixes (Main): the six items above; rebased onto `9b47c3d18` (two textual conflicts with LH1, in the fixture's imports and the contract's head, both kept).
