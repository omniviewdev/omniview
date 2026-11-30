# LH2 · A plugin's own saved data

Goal: a new-UI bundle reads and writes its own JSON keys with compare-and-swap, and a second window follows. Plan: `~/Notes/omniview/landing-held-plan.md` §3 (LH2 row), §4.4, §5, §6; ruling R10 noted in `decisions.md`. Host only (runtime entry, Go data controller, the extension runtime copy, the fixture and the seam); no Kubernetes word anywhere.

Worktree `~/Repos/omniviewdev/worktrees/lh2-plugin-data`, branch `landing/lh2-plugin-data`, on `origin/main` `f20cab13c` (EX11 tests). Not pushed.

## What was built

- **`pluginData({ pluginID, key })`** in `@omniviewdev/runtime/ui/v1` (`packages/omniviewdev-runtime/src/ui/pluginData.ts`): `{ subscribe, getSnapshot(): { phase, value, revision }, swap(expectedRevision, value), refresh() }` over the existing `GetSnapshot` and `CompareAndSwap` of the data service. **No new Wails method**: `task bindings` is not needed and the audit policy is untouched (the event is not registered, as `settings/changed` and the activity topics are not, so no generated type changes).
  - One store per plugin and key per window. The first subscriber makes the first read; the last one lets go of the events. Reads are one at a time and what is told while one is out costs one more read, so an old answer never replaces a newer one. Equal revisions change nothing and tell nobody.
  - `phase` is `loading`, `ready` or `error` (a failed read keeps the last value and revision). An absent key is `value: undefined, revision: ''`; a stored JSON `null` has a revision.
  - `swap` never rejects. It answers `{ kind: 'swapped' | 'conflict' }`, `{ kind: 'refused', reason: 'not-json' | 'too-large' }` (before the host is asked: no JSON text, or over 512 KiB of UTF-8) or `{ kind: 'failed', error }`, and **after every answer of the host it reads the key again before it resolves**, so a conflict's retry is made on what another window wrote and a write that failed half way is seen. The plan did not give the result's shape; this is it.
  - Reads again on `plugin/data/changed` for its plugin and key, and on `onEventsReconnect` (listened to before the first read goes out).
- **Go** (`backend/pkg/plugin/data/controller.go`, `main.go`): `NewController(logger, state, changed func(Changed))`; the controller tells `{ pluginID, key }` (`ChangedEvent = "plugin/data/changed"`) after a successful `Set`, a swap that wrote and a `Delete` that removed a file, after the write is committed and the lock is released. A refused swap, **a delete of a key that was not there** (refinement of "after a write") and a failed write tell nothing. `main` emits it with `app.Event.Emit`.
- **Withheld** from a contributor's copy (`extensionRuntime.ts`: `Withheld = 'extensionRootOf' | 'pluginData'`, and the fail-closed export test). Not added: the packager's refusal by name (`extensionRootOf` has one); a contributor that imports `pluginData` fails at its call, inside its boundary. Said in `extension-api-v1.md`.
- R10 noted in `decisions.md`; the paragraph at the head of `contract/v1.ts` (it is a new name of the curated entry and not a contribution member: feature-tested, `typeof pluginData === 'function'`); API report, changeset, `extension-*-v1.md`.
- **Fixture and seam**: the extension owner's lobby has a "Press" button and a `Presses: N` status (`LobbyPresses`, feature-tested) saved in key `lobby-presses`; seam phase `extensions`, step 9, three controls (`presses-saved`, `presses-kept`, `presses-follow`).

## Exit test (a person's view, real host, server mode)

On the owner fixture's lobby: "Presses: 0", press, "Presses: 1"; the page is loaded again (a new document), "Presses: 1"; a second window (a second page of the host, never loaded again) opens the lobby and says 1, a press in the first makes it say "Presses: 2" with no reload. Phase `extensions` passed in WebKit (25.1 s) and Chromium (20.4 s) on the rebased tree; all 152 controls of the group are detected, the three above with their own words, in both engines. Native window not run.

## Tests and mutants

- Accessor (`pluginData.test.ts`, 8): first read and one store; absent and `null`; swap and a half-written failure; conflict re-read; refusals and the exact 512 KiB; event, reconnect, ordering and letting go; read failure; one at a time. **26 of 26 mutants killed** (no re-read after swap, conflict or failure; eager read; event for any key or plugin; wrong event name; no reconnect; no unsubscribe; listen after read; limit by characters, off by one, absent; JSON throws; undefined sent; swap rejects; error drops value; no single flight; no trailing read; always publish; absent as null; store per call; `reading` never cleared; revision ignored; error phase not set).
- Go (`changed_test.go`, 3): successful writes tell once each with the wire payload; refused swap, delete of nothing and failed writes tell nothing; told after the commit and outside the lock. **14 of 14 mutants killed.**
- `extensionRuntime.test.ts`: the copy with `pluginData` added is killed by two tests; leaving the name unclassified fails the type check (TS2741) before any test.
- Seam, on the real host (Chromium): never telling (Go), ignoring the event (accessor) and a swap that writes nothing (Go) each fail step 9 by timeout waiting for "Presses: 2" or "Presses: 1".

## Gates (rebased tree)

Root `pnpm lint` 0 errors, 8 warnings; both `tsc` projects; `lint:ui-policy`, `lint:css`; kit `verify`; runtime tests 1,126 passed (with `CI` unset: `resourceErrorTransport.test.ts` needs `C02_ERROR_CORPUS` when `CI=true`, which CI's own job generates) and `api:check`; root `pnpm test` on a cold transform cache 12,570 passed; `react-compiler.test.mjs` 13; `seam-shards.mjs check` ok and the CI script tests 283; Go build, vet, Windows vet, `-race` tests of the package, changed-lines golangci-lint v2.15.0 (0 issues); `task packages` and `OMNIVIEW_UI=next task build:server` after the last edit. `uptime` before the final seam: load average 36.

## Dev tools

Throwaway harnesses in `/tmp/lh2-mutants` (not committed): `js.mjs`, `go.mjs`, `host.mjs` apply one mutant at a time and restore; `seam-mutant.mjs` rebuilds the server and runs the seam in Chromium.

## Not verified

The native window (WKWebView), Windows and Linux runs; the other seam phases; the kit probes; the Pods check; a second host process or a restart of the host with the count in place (the reload is of the page, not of the host); CI itself. The events connection's loss and return is unit-tested (a mocked `onEventsReconnect`), not cut on the real host.

## Log

- 2026-11-30 plan read; worktree cut from `c594aabcd`; baseline host built; red seam step on the real host (the host had no `pluginData`: "timed out waiting for Presses: 0"), committed with the red tests.
- 2026-11-30 accessor, Go event, withheld name and docs; seam green in both engines; controls and 26 + 14 + 1 + 3 mutants; Go lint reproduced and the controller restructured (no named results).
- 2026-11-30 rebased onto `f20cab13c` (the new control harness: pass before, fail under, pass after); no conflict; phase and all controls re-run green in both engines; gates above.
