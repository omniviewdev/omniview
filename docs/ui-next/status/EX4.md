# EX4 · Attribute failures, keep refusal sentences, record timings, feed Problems

- Goal: every refusal, failure and slow record of an extension is attributed to `<plugin>/<offer>` at `<owner>/<point>`, kept in one catalogue that the later Extensions page (EX5b) reads, and listed in Problems. Two items earlier reviews gave this stage: a per-contributor limit at a point, so that one plugin's offers cannot hide another's (EX1 review, finding 2), and a sentence on screen for the refusal and for a thrown view (EX3 notes). Decision A28 (the owner, 2026-11-29): "using bad extensions is on them for now", so the host says whose fault it is.
- Worktree: `~/Repos/omniviewdev/worktrees/ex4-attribution`. Branch: `ext/ex4-attribution`, cut from `origin/main` a16ea0c85 and rebased onto de889511b (EX3 is in it: #850).
- Plan: EX4 of the extension fix plan (`~/Notes/omniview/ext-fix-plan.md`, not in the repo). Track file: `status/EX.md`.
- Repos: host only (TypeScript). No Go change, no SDK tag, no contract change: plugins need not re-vendor.

## Log

- 2026-11-29 Diagnostics: `extensionDiagnostics.ts` (records per binding: latest failure, slow flag, latest time of each step; bounded at 128; `messageOf` reads only an Error's own `message` data property, through the host's text gate, one line of at most 200 characters).
- 2026-11-29 Authority: owns the diagnostics; `catalogue()` and `subscribeCatalogue()`; refusal sentences for a manifest that does not decode, a manifest that changed under one generation and a native `extension.error`; incompatible-offer sentences; the per-contributor limit in `eligible`, `#project` and `#resolve`; `forget` of the records of a binding that is withdrawn or replaced.
- 2026-11-29 Attribution: `ExtensionView` (render failure, render time, the 5 s suspended-render deadline, the boundary names the contributor), `extensionRoleLoader` (load time, failures: not read, not valid, threw while loading, does not export, deadline), `extensionFeature` (evaluate time and failures), `extensionRelated` (read time and failures).
- 2026-11-29 Problems: `extensionConditions` in `conditions.ts`, one producer (`extensions`) in `panelTools.ts`, handed the authority by `PluginHost`.
- 2026-11-29 Seam: phase `extensions` gains one assertion (the boundary's sentence, and Problems lists the view that threw as an error and `stale` as a warning) and its control `problems-listed`.
- 2026-11-29 Review round (Main, eleven items): below, "Review round". The catalogue became a cheap store (one revision, one announcement), Problems no longer builds it, the limits became a table per placement, and a plugin's own words pass the host's text gate.

## What was added

| Part | Files |
|---|---|
| Diagnostics | `extensionDiagnostics.ts` (records, `messageOf`, `tell`, the epoch of the failures; + test) |
| Catalogue, refusals and limit | `extensionAuthority.ts` (types `ExtensionState`, `CatalogueEntry`, `CataloguePoint`, `ExtensionCatalogue`, `ExtensionRefusals`; `SOURCE_LIMIT`; `diagnostics`; `catalogue`, `refusals`, `sourceName`, `subscribeCatalogue`), `extensionCatalogue.test.ts` |
| Sources | `extensionContract.ts` (`ExtensionSource` gains optional `name`, `version`, `error`), `extensionWindow.ts`, `inventory.ts` (`metadata.version`) |
| Attribution | `ExtensionView.tsx`, `extensionRoleLoader.ts`, `extensionFeature.ts`, `extensionRelated.ts` |
| Problems | `conditions.ts` (`extensionConditions` over `ExtensionRefusals`), `panelTools.ts`, `PluginHost.tsx` (one line) |
| Sidebar | `sidebarMount.ts`: leaves obey the sidebar's own limit (they are listed without a placement, so `eligible` cannot do it) |
| Docs | `slices/extension-runtime-v1.md`: the thrown-value and text-gate rule, "Visible fan-out", the diagnostics line and one test row now say what the code does |

## The limit (item a), as built

- `SOURCE_LIMIT` is one table beside `SURFACE_LIMIT`, by placement: menu (header, row, terminal: all `context-menu`) 3, detail tab 3, overview section and card 3, sidebar view 8. A placement shows at most that many offers of one contributor. The limit comes **after** the conditions and after a menu's destination screen: `eligible` walks the rows in host order, evaluates the declarative condition of each (no contributor code), and counts only the ones that apply and are allowed, so a contributor with ten conditional offers shows the ones that apply to the object in front of the person.
- `EDGE_WINDOW = 32` (the old global 32, now per contributor): a contributor's first 32 bindings at a point, in ASCII order of the qualified offer ID, are in the point's rows; the rest are never considered. This replaces one window of 32 for the whole point, which was the starvation: 32 offers of `aaa` that never matched left no room for `zzz`.
- Order: the plan's ASCII order of the qualified offer ID (`<plugin>/<offer>`) is kept, which is plugin ID and then offer ID for every ID the segment rules allow. The contract has no declared priority, so none is used.
- Recorded, not silent, and only what is sure: the catalogue says `over` for an offer that **no** placement can show, in two causes with their own sentences. Past the contributor's first 32: "<C> › <offer> is not looked at in <Owner> › <point>: <C> offers more than 32 there, and only the first 32 count." Past the contributor's limit, for an offer with no condition (which applies to everything) at a placement other than a menu: "<C> › <offer> is not shown in <Owner> › <point>: <C> can show at most N of its offers there at a time." A menu has no sure count (its destination screen can drop an offer at an opening), and an offer with a condition may still be brought in, so neither is called `over`. Nothing is written by a read: `eligible` keeps no state about what it dropped (the first version kept it on the placement; a read that wrote state and woke watchers was one of the review's findings).
- The sidebar's leaves are listed without a placement (`sidebarGroup`), so they count their own limit of 8 there; the catalogue computes the same count, so it never says `active` for a view that is not shown. EX6 moves the leaves onto `eligible` and the local count goes.
- Test of the starvation case: `extensionAuthority.test.ts`, "does not let one contributor's offers that never apply hide another's" (`aaa` binds 32 offers that never apply, `zzz` one that does).

## The catalogue, as built (the single source of EX5b)

- `catalogue()`: points (owner, version, label, placement, protocol, published fields, read) with their offers in host order, each `{ point, offer, label, version?, state, sentence }`; `waiting` (offers bound to a point no running plugin declares); `refusedSources` (plugin ID to the host's sentence). States: `active` (sentence empty), `waiting`, `refused`, `failed` (from the diagnostics, with its sentence), `over`, and `off` (declared for EX5a, produced by nothing yet).
- A store for `useSyncExternalStore`: one revision, bumped when a source, a point, an edge, a refusal or the **set of failures** changes (the diagnostics' snapshot carries `failures`, which counts exactly those changes: a time is not one). `catalogue()` and `refusals()` are made when asked for and are the same object until the revision moves. `subscribeCatalogue(listener)` is called once, in a microtask, after a change, by comparing the revision at that moment with the last one announced, so no read can swallow it, and it **builds nothing**: the reader reads what it needs. The catalogue is therefore built only for the Extensions page. It runs and reads nothing of a plugin (test: a placement whose context traps every read is not touched until `eligible`).
- `refusals()`: the cheap part, from the index of sources and edges alone (no point is materialized, no placement read): the refused sources and the offers built against another definition than their owner's, with the catalogue's own sentences. This and the diagnostics feed Problems. `sourceName(id)` gives Problems the name a route-less contributor has in the inventory (the plugin store has no entry for it).
- A plugin's own words in a sentence (its name, an offer's or a point's label, a thrown message) go through the host's text gate (`line` of `shell/core/notices/text.ts`: escapes, bidirectional overrides, zero-width and private-use characters gone), in the authority and in `messageOf`.
- Sentences (exact, the plan's): failed "<Contributor> › <offer label> failed in <Owner> › <point label>: <message>"; incompatible, same protocol ID and another definition "<C> › <offer> was built for a different definition of <protocol> than <Owner> declares. Rebuild <C> against <Owner>'s current contract."; incompatible, other IDs "<C> › <offer> was built for <offer protocol>; <Owner> now declares <point protocol>."; source refused "<Plugin>'s extensions were refused: <sentence>" (worded in `extensionConditions`); slow "<C> › <offer> took <n> ms to <load|render> in <Owner> › <point>."

## Differences from the plan, and why

1. **No `ExtensionDiagnosticsContext`, no constructor argument.** The authority owns its diagnostics (`authority.diagnostics`), because every place that records already holds the authority, `ExtensionView` can have only one context, and the view's `LiveBody` already nulls the authority for the contributor's subtree (a second context would have to be nulled too). EX5b reads `authority.diagnostics` and `authority.catalogue()`.
2. **No `refuseSource(id, sentence)`.** A native `extension.error` row is a source with `error` set (`ExtensionSource.error`), so it gets the generation fencing and the withdrawal of every other source (a stale refusal cannot outlive its load) with no second place that keeps state. `catalogue().refusedSources` lists it.
3. **`ExtensionSource` gains `name` and `version`, both optional.** The plan adds `version`; the sentences need the plugins' names, and the authority has no other way to know them. Optional so that no test fixture changes.
4. **`timed` also clears a failure of the same step, and there is no `succeeded`.** Every step that can fail has a time, and since the review `load` records its time on a cache hit as well, so a load failure ends when the role later loads, by a sibling's read or by its own. `ExtensionRecord.slow` carries its sentence (`{ stage, ms, sentence }`) so that Problems and the page need no names to word it.
5. **`catalogue()` merges the failures from the diagnostics** (the plan's table has the state `failed`); the timings stay in the diagnostics (`ExtensionDiagnosticsSnapshot`), where they change often. `extensionConditions` takes `ExtensionRefusals`, not the catalogue (the plan's signature): Problems must not build the whole catalogue.
6. **`DetailScalar.tsx` is not changed.** It has no boundary of its own (a card is drawn by the host from a validated scalar), so there is no render of a contributor to catch; a section's or an information item's failure is recorded by `evaluateExtensionFeature` (stage `evaluate`).
7. **More failure sentences than the plan names**, so that nothing is a bare "unavailable": "Its views module could not be read.", "... is not valid.", "... threw while loading: <message>", "Its module does not export <name>.", "... did not load within 5 s.", "It did not finish rendering within 5 s.", "It did not answer within 5 s.", "Its answer was not a valid label and value / text.", "The related read failed." and "The related read did not answer within 5 s.". A withdrawal, a cancellation and a role that did not load for the call that waited for it are not failures of the call.
8. **Render time is the time to the first commit.** A view's render is timed from the arrival of its code to its first commit; when the Body suspends, that commit is the one of the wait (`Loading`, the Suspense fallback), so a wait for the view's data (EX9's data views) is never render time and never "slow".
9. **Tests of other areas changed for the new rule**: the cap tests of `extensionAuthority.test.ts`, the menu-screen test (the three places of one contributor), `extensionFeature.test.ts` (four cards from two points), the sidebar test (the original eighteen roles of one contributor, now eight shown, and one test for sixteen leaves of eight from each of two contributors) and the window's test for `extension.error`.

## Review round (Main)

| # | Finding | Change | Fails without it |
|---|---|---|---|
| 1 | A `load` failure never cleared when the role later loaded for a sibling and this binding hit the cache | `timed(binding, 'load', …)` after the `if`/`else`, so both branches record | `ExtensionView.test.tsx` "ends the load failure of a binding when its role later loads for a sibling…" |
| 2 | `#schedule` captured `before` at microtask time, so a synchronous `catalogue()` read (Problems' producer) swallowed the notification | `#announced` revision compared at the announcement; `sameData` and the identity machinery deleted | "tells a watcher once of each change, whatever read the catalogue in between, and of no time" |
| 3 | The generation guard of `#describe` had no failing test | authority-level test with the real `describe` | "records nothing for the old load of an offer that was rebuilt…" |
| 4 | `messageOf` and the labels were weaker than the host's gate for drawn plugin text | `line(…)` of `notices/text.ts` for the thrown message, the names and every label in a sentence | the five rows of `messageOf` (U+202E, a zero-width, a private-use character, an ANSI sequence, format characters only) and "draws a plugin's own words … through the host's text gate" |
| 5 | Problems showed a raw id for a route-less contributor | `authority.sourceName(id)` on `ExtensionSource.name`, then the resolver | "lists a contribution that failed … named by the authority" |
| 6 | The plan's 3 was for menus | `SOURCE_LIMIT` table by placement (3, 3, 3, sidebar 8); sidebar test restored to eighteen roles; `over` computed in `#build` (so a sidebar view that is not shown is not `active`), in two causes with plain sentences | the sidebar tests, "counts a sidebar by its own limit of eight…", "tells apart the two causes…" |
| 7 | `forget` ran before the abort loop and a throwing listener could skip the fence or escape `componentDidCatch` | `forget` after the abort loop; `tell()` wraps each listener of the records and of the watchers | "fences every demand of a replaced load even when a listener of the records throws", "lets a listener that throws cost nobody else their call…", "contains a peer render fault even when a listener of the records throws…" |
| 8 | The always-on catalogue subscription of Problems materialized every declared point | Problems reads `refusals()` and the diagnostics; the catalogue is built only for a reader that asks | "is fed from the refusals and the diagnostics, and never builds the catalogue of every point" |
| 9 | A Suspense wait counted as render time | time to the first commit, which is the commit of the wait | "does not count the wait of a Body for its data as render time…" (and the slow test now uses a synchronous 80 ms render) |
| 10 | Dead weight | `&& extension.error === undefined` of `extensionWindow.ts`; `Lease.over` and `#limit` (writes on the read path); the self-spy and store-identity tests of the catalogue; two duplicate lines of `PluginHost.detailOutlets.test.tsx` | |
| 11 | Notes, no code | below | |

Each guard was mutated and its test failed, with every other mutant's tests green (two rounds, 14 and 6 failing tests; the mutants were reverted with `git checkout`, nothing of them is committed): the load time on a cache hit; the announcement compared at microtask time; `row !== undefined` in `#describe`; an identity `said`; the sidebar limit 16; no `try` in `tell`; a failure epoch that always counts; Problems that builds the catalogue and names from the resolver; the Suspense fallback without `onShown`; a catalogue rebuilt on every read; the old `replace(/[\p{Cc}\s]+/gu, ' ')` gate for a thrown message.

## Left for later stages

- **Notes from the review (no code).** Problems gets **one row per incompatible offer**: collapse them per plugin in EX5b if that is noisy. A quarantined contributor (a feature call that timed out suppresses new calls of that generation's feature role) **hides its sibling cards silently**: show it in the inspector, EX5b. The `off` state is produced by EX5a.
- **EX6 / EX7a.** EX6 deletes the `edge.when` and sidebar clause in `#resolve` and moves sidebar leaves onto `eligible`: then `sidebarGroup`'s local count can go. EX7a plans a per-contributor cap of three in `eligible` for menus: it is here, for every placement (told to EX7a); its helper only has to keep the twelve of a menu.
- **EX5a/EX5b.** `ExtensionStage` keeps `command` for EX8. The Extensions page reads `catalogue()` and `diagnostics`; it subscribes with `subscribeCatalogue` and the diagnostics for timings.
- **`over` is only what is sure.** An offer with a condition that a placement drops because its contributor already shows its limit, and a menu's offers past the limit, are not recorded: a read must not write, and neither case is knowable without a placement.
- **API document** (`extension-api-v1.md`): not re-read for fan-out wording; EX11 consolidates it.

## Verification (2026-11-29, macOS arm64, worktree root, on the tree rebased onto de889511b)

- `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json`: no errors. `eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`: clean. `pnpm --filter @omniviewdev/kit run verify`: ok (the kit is unchanged, so no `refresh`). `node --test scripts/react-compiler.test.mjs`: 13 of 13. `node scripts/ci/seam-shards.mjs check`: ok (32 phases, 278 controls, 27 units).
- `pnpm test` (root): 517 files passed, 1 skipped; 12,002 tests passed, 3 skipped.
- Real host (server mode, `OMNIVIEW_UI=next task build:server` rebuilt, `env -i PATH HOME ENGINES=webkit,chromium`, load average 23 at the start, rule 27): phase `extensions` passes in WebKit (9.5 s) and Chromium (7.1 s). `SEAM_CONTROL=extensions`: all 16 controls detected in both engines (exit 0), among them `problems-listed`; `SEAM_CONTROL=problems-listed SEAM_REMOVE=problems-listed`: "NOT DETECTED … with its assertion removed, as it must be" in both (exit 0). What the new assertion sees: the tab of `broken` says "View unavailable" and "Seam Extension Peer › Broken failed in Seam Extension Owner › Detail tabs: This view fails on purpose" with the owner's tabs intact, and Problems lists "Extension failed" (an error) and "Extension incompatible" (a warning, the `stale` offer with its "Rebuild …" sentence). A screenshot of the first real-host run is `/tmp/ex4/problems-chromium.png`.

## Not verified

- The other seam phases, the kit probes and the cluster check; the nightly's `controls-extensions` unit with its new control (`seconds` not re-measured).
- A native window; a contributor that blocks the main thread; the slow thresholds on a real slow load (they are asserted with a fake clock).

## Dev tools

- Mutation harness: by hand, one change to a guard with the editor, the named tests, `git checkout -- <file>`. Nothing is committed of it.
