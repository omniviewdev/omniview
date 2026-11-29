# EX4 · Attribute failures, keep refusal sentences, record timings, feed Problems

- Goal: every refusal, failure and slow record of an extension is attributed to `<plugin>/<offer>` at `<owner>/<point>`, kept in one catalogue that the later Extensions page (EX5b) reads, and listed in Problems. Two items earlier reviews gave this stage: a per-contributor limit at a point, so that one plugin's offers cannot hide another's (EX1 review, finding 2), and a sentence on screen for the refusal and for a thrown view (EX3 notes). Decision A28 (the owner, 2026-11-29): "using bad extensions is on them for now", so the host says whose fault it is.
- Worktree: `~/Repos/omniviewdev/worktrees/ex4-attribution`. Branch: `ext/ex4-attribution`, cut from `origin/main` a16ea0c85 and rebased onto cf711dd02 (EX3, #850).
- Plan: EX4 of the extension fix plan (`~/Notes/omniview/ext-fix-plan.md`, not in the repo). Track file: `status/EX.md`.
- Repos: host only (TypeScript). No Go change, no SDK tag, no contract change: plugins need not re-vendor.

## Log

- 2026-11-29 Diagnostics: `extensionDiagnostics.ts` (records per binding: latest failure, slow flag, latest time of each step; bounded at 128; `messageOf` reads only an Error's own `message` data property, one line, at most 200 characters).
- 2026-11-29 Authority: owns the diagnostics; `catalogue()` and `subscribeCatalogue()`; refusal sentences for a manifest that does not decode, a manifest that changed under one generation and a native `extension.error`; incompatible-offer sentences; the per-contributor limit in `eligible`, `#project` and `#resolve`; `forget` of the records of a binding that is withdrawn or replaced.
- 2026-11-29 Attribution: `ExtensionView` (render failure, render time, the 5 s suspended-render deadline, the boundary names the contributor), `extensionRoleLoader` (load time, failures: not read, not valid, threw while loading, does not export, deadline), `extensionFeature` (evaluate time and failures), `extensionRelated` (read time and failures).
- 2026-11-29 Problems: `extensionConditions` in `conditions.ts`, one producer (`extensions`) in `panelTools.ts`, handed the authority by `PluginHost`.
- 2026-11-29 Seam: phase `extensions` gains one assertion (the boundary's sentence, and Problems lists the view that threw as an error and `stale` as a warning) and its control `problems-listed`.
- 2026-11-29 Checks and the real host: results below.

## What was added

| Part | Files |
|---|---|
| Diagnostics | `extensionDiagnostics.ts` (+ test) |
| Catalogue and limit | `extensionAuthority.ts` (types `ExtensionState`, `CatalogueEntry`, `CataloguePoint`, `ExtensionCatalogue`; `SOURCE_LIMIT`; `diagnostics`; `catalogue`, `subscribeCatalogue`), `extensionCatalogue.test.ts` |
| Sources | `extensionContract.ts` (`ExtensionSource` gains optional `name`, `version`, `error`), `extensionWindow.ts`, `inventory.ts` (`metadata.version`) |
| Attribution | `ExtensionView.tsx`, `extensionRoleLoader.ts`, `extensionFeature.ts`, `extensionRelated.ts` |
| Problems | `conditions.ts` (`extensionConditions`), `panelTools.ts`, `PluginHost.tsx` (one line) |
| Sidebar | `sidebarMount.ts`: leaves obey the same per-contributor limit (they are listed without a placement, so `eligible` cannot do it) |
| Docs | `slices/extension-runtime-v1.md`: the thrown-value rule, "Visible fan-out", the diagnostics line and one test row now say what the code does |

## The limit (item a), as built

- `SOURCE_LIMIT = 3` (one constant, exported, documented at its definition): a placement shows at most three offers of one contributor at one point, for every placement (tab, card, menu item, sidebar leaf). The limit comes **after** the conditions and after a menu's destination screen: `eligible` walks the rows in host order, evaluates the declarative condition of each (no contributor code), and counts only the ones that apply and are allowed, so a contributor with ten conditional offers shows the ones that apply to the object in front of the person.
- `EDGE_WINDOW = 32` (the old global 32, now per contributor): a contributor's first 32 bindings at a point, in ASCII order of the qualified offer ID, are in the point's rows; the rest are never considered. This replaces one window of 32 for the whole point, which was the starvation: 32 offers of `aaa` that never matched left no room for `zzz`.
- Order: the plan's ASCII order of the qualified offer ID (`<plugin>/<offer>`) is kept, which is plugin ID and then offer ID for every ID the segment rules allow. The contract has no declared priority, so none is used.
- Recorded, not silent: an offer beyond the window, and an offer that a placement dropped because its contributor already shows three, are `over` in the catalogue, with the sentence "<C> › <offer> is over the limit for <Owner> › <point>: a plugin shows at most 3 of its offers there at a time, taken in order from the first 32 it binds to it." The second kind is held on the placement (`Lease.over`, set by `eligible`) and leaves the catalogue when the placement ends or the context changes.
- The refresh path of `#refresh` needed no change: a contributor's rows never change inside one source's lifetime, so only another contributor's arrival can push a live selection past the surface cap, which the existing check already handles. `#project` (the check at `beginDemand` and `current`) gained the per-contributor case.
- Test of the starvation case: `extensionAuthority.test.ts`, "does not let one contributor's offers that never apply hide another's" (`aaa` binds 32 offers that never apply, `zzz` one that does).

## The catalogue, as built (the single source of EX5b)

- `catalogue()`: points (owner, version, label, placement, protocol, published fields, read) with their offers in host order, each `{ point, offer, label, version?, state, sentence }`; `waiting` (offers bound to a point no running plugin declares); `refusedSources` (plugin ID to the host's sentence). States: `active` (sentence empty), `waiting`, `refused`, `failed` (from the diagnostics, with its sentence), `over`, and `off` (declared for EX5a, never produced yet).
- Stable identity: the same object comes back until something in it changes. It is rebuilt only when the revision moved or the diagnostics' snapshot did, and the new object is dropped for the old one when they hold the same data, so a timing (which changes the diagnostics' snapshot, not the catalogue) wakes nobody. `subscribeCatalogue(listener)` is called once, in a microtask, when `catalogue()` would answer another object, and the catalogue is built only when asked for while nobody subscribes. It runs and reads nothing of a plugin: it is made from the static index, the placements' last listings and the diagnostics (test: a placement whose context traps every read is not touched).
- Sentences (exact, the plan's): failed "<Contributor> › <offer label> failed in <Owner> › <point label>: <message>"; incompatible, same protocol ID and another definition "<C> › <offer> was built for a different definition of <protocol> than <Owner> declares. Rebuild <C> against <Owner>'s current contract."; incompatible, other IDs "<C> › <offer> was built for <offer protocol>; <Owner> now declares <point protocol>."; source refused "<Plugin>'s extensions were refused: <sentence>" (worded in `extensionConditions`); slow "<C> › <offer> took <n> ms to <load|render> in <Owner> › <point>."

## Differences from the plan, and why

1. **No `ExtensionDiagnosticsContext`, no constructor argument.** The authority owns its diagnostics (`authority.diagnostics`), because every place that records already holds the authority, `ExtensionView` can have only one context, and the view's `LiveBody` already nulls the authority for the contributor's subtree (a second context would have to be nulled too). EX5b reads `authority.diagnostics` and `authority.catalogue()`.
2. **No `refuseSource(id, sentence)`.** A native `extension.error` row is a source with `error` set (`ExtensionSource.error`), so it gets the generation fencing and the withdrawal of every other source (a stale refusal cannot outlive its load) with no second place that keeps state. `catalogue().refusedSources` lists it.
3. **`ExtensionSource` gains `name` and `version`, both optional.** The plan adds `version`; the sentences need the plugins' names, and the authority has no other way to know them. Optional so that no test fixture changes.
4. **`timed` also clears a failure of the same step, and there is no `succeeded`.** Every step that can fail has a time, so a separate call would always be paired with it. `ExtensionRecord.slow` carries its sentence (`{ stage, ms, sentence }`) so that Problems and the page need no names to word it.
5. **`catalogue()` merges the failures from the diagnostics** (the plan's table has the state `failed`); the timings stay in the diagnostics (`ExtensionDiagnosticsSnapshot`), where they change often.
6. **`DetailScalar.tsx` is not changed.** It has no boundary of its own (a card is drawn by the host from a validated scalar), so there is no render of a contributor to catch; a section's or an information item's failure is recorded by `evaluateExtensionFeature` (stage `evaluate`).
7. **More failure sentences than the plan names**, so that nothing is a bare "unavailable": "Its views module could not be read.", "... is not valid.", "... threw while loading: <message>", "Its module does not export <name>.", "... did not load within 5 s.", "It did not finish rendering within 5 s.", "It did not answer within 5 s.", "Its answer was not a valid label and value / text.", "The related read failed." and "The related read did not answer within 5 s.". A withdrawal, a cancellation and a role that did not load for the call that waited for it are not failures of the call.
8. **The sidebar's leaves obey the limit in `sidebarGroup`** (a local count of three for each contributor): they are discovered without a placement. They are therefore not recorded as `over`; EX6 moves the leaves onto `eligible`, which records.
9. **Tests of other areas changed for the new rule**: the cap tests of `extensionAuthority.test.ts`, the menu-screen test (the three places of one contributor), `extensionFeature.test.ts` (four cards from two points), the sidebar test (three leaves of one contributor, sixteen of six) and the window's test for `extension.error`.

## Left for later stages

- **EX6 / EX7a.** EX6 deletes the `edge.when` and sidebar clause in `#resolve` and moves sidebar leaves onto `eligible`: then `sidebarGroup`'s local count can go. EX7a plans a per-contributor cap of three in `eligible` for menus: it is here, for every placement (told to EX7a); its helper only has to keep the twelve of a menu.
- **EX5a/EX5b.** `off` is in the state union and produced by nothing yet. `ExtensionStage` keeps `command` for EX8. The Extensions page reads `catalogue()` and `diagnostics`.
- **Problems' Source column for a route-less contributor** says its ID (`fixture-y-peer`), as for every plugin the window was not told of (`resolverOf`); the sentence says its name. Making the resolver know the catalogue's names is a change to `panelTools.ts`.
- **API document** (`extension-api-v1.md`): not re-read for fan-out wording; EX11 consolidates it.

## Verification (2026-11-29, macOS arm64, load average 51 at the start of the real-host run, rule 27)

- `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json`: no errors. `eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`: clean. `pnpm --filter @omniviewdev/kit run verify`: ok (the kit is unchanged, so no `refresh`). `node --test scripts/react-compiler.test.mjs`: 13 of 13.
- `pnpm test` (root): 517 files passed, 1 skipped; 11,990 tests passed, 3 skipped.
- New or changed tests: `extensionDiagnostics.test.ts` (17), `extensionCatalogue.test.ts` (11), `conditions.test.ts` (+5), `panelTools.test.ts` (+3), `extensionAuthority.test.ts` (4 new, 2 adapted), `ExtensionView.test.tsx` (+7, 2 adapted), `extensionFeature.test.ts` (+8, 1 adapted), `extensionRelated.test.tsx` (+3, 1 adapted), `extensionWindow.test.ts` (+1, 1 adapted), `PluginHost.sidebarMount.test.tsx` (+1, 1 adapted), `PluginHost.detailOutlets.test.tsx` (3 lines).
- Rule 28, by temporary mutation (reverted with `git checkout`): the per-contributor limit made 999 fails `shows at most three offers...`, `withdraws a live selection...`, the menu-screen test and the catalogue's `over` test; the window made global (`rows.size`) fails the starvation test and `considers the first 32 bindings...`; a diagnostics that records for a binding the window no longer admits fails `records nothing for a binding that is no longer admitted...`. A re-check in the role loader's `failure()` that no test could reach was deleted instead of kept.
- Real host (server mode, Chromium, `OMNIVIEW_UI=next task build:server`, `env -i PATH HOME ENGINES=chromium SEAM_PHASES=extensions node ui-next/plugins/e2e/seam.check.mjs`): the phase passes (8.0 s) with the new assertion: the tab of `broken` says "View unavailable" and "Seam Extension Peer › Broken failed in Seam Extension Owner › Detail tabs: This view fails on purpose", the owner's tabs are intact, and Problems lists "Extension failed" (an error) and "Extension incompatible" (a warning, the `stale` offer, "... was built for a different definition of ... than Seam Extension Owner declares. Rebuild ..."). The control `problems-listed` is detected (`SEAM_CONTROL=problems-listed`) and passes undetected with its assertion removed (`SEAM_REMOVE=problems-listed`). Screenshot: `/tmp/ex4/problems-chromium.png`.

## Not verified

- WebKit, the other seam phases, the kit probes and the cluster check; the nightly's `controls-extensions` unit with its new control (`seconds` not re-measured); `node scripts/ci/seam-shards.mjs check` is run in the commit's final line of checks.
- A native window; a contributor that blocks the main thread; the slow thresholds on a real slow load (they are asserted with a fake clock).

## Dev tools

- Mutation harness: by hand, one change to a guard with the editor, the named tests, `git checkout -- <file>`. Nothing is committed of it.
