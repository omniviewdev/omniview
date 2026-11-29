# EX6 · List facts; conditions on every binding

- Goal: an owner can publish a fact that is a list of strings, and any contribution (a section, a detail tab, a menu item, a sidebar view) can test a fact: `equals` for a string or number, `includes` for a list. A contributor's entry shows under an owner's sidebar only for the connections whose published list holds its value. Decisions A28 and A29 (`decisions.md`): "Facts may be lists"; "every binding may test declared facts".
- Worktree: `~/Repos/omniviewdev/worktrees/ex6-conditions`. Branch: `ext/ex6-conditions`, cut from `origin/main` a16ea0c85 (EX2) and rebased onto 90e6c5190 (after EX3, EX7a and EX4), as one commit.
- Plan: EX6 of the extension fix plan (`~/Notes/omniview/ext-fix-plan.md`, not in the repo). Track file: `status/EX.md`.
- Repos: host packages (`@omniviewdev/runtime`, `@omniviewdev/vite-plugin`) and host. Go is untouched: the native side decodes only `points[].{id, read}`; the renderer's decoder owns every condition and field tag, and a read row (the one thing the Go side reads further) cannot hold a list. No SDK tag. A plugin re-vendors the host packages and contract types to use it; every new member is optional.

## Log

- 2026-11-29 Runtime: `json.ts` gains `MAX_LIST_ITEMS = 64` and `MAX_LIST_ITEM = 256` (re-exported from `wire.ts` for the host); `wire.ts` accepts the `list` tag in a point's `fields` and refuses it in `read.row` and in a section's `schema`, decodes `{field, equals}` on a string or number and `{field, includes}` on a list for every kind of offer at every placement (`comparisons`: exactly one operator, the one the field's type has), and lets a sidebar declare `fields` (never a `read`); `v1.ts` types `Scalar<'list'>`, `Match`, `Target` for every placement, closes a test to one operator and exports `SidebarFacts<T>`.
- 2026-11-29 Packager: `manifest.ts` drops its own "when requires a menu or detail-tab point" refusal; the canonical decoder is the one place a condition is judged, at build time and at admission. `static.ts` needed no change: it reads `'list'` and `includes` as the literal data they are.
- 2026-11-29 Host: `extensionProjection.ts` copies an own array of at most 64 strings of at most 256 units into a frozen array (`copyList`: own enumerable data properties, the lease checked after each element, never a getter), tests `includes`, compares inputs list by list (`sameInput`) and weighs a list in the 16 KiB projection bound; `extensionAuthority.ts` no longer skips a conditional edge at a sidebar point; `extensionRoleLoader.ts` lets a sidebar Body be told facts (still never a read); `contract/v1.ts` and `admit.ts` add `SidebarV1.useOutletContext` and refuse a non-function; `sidebarMount.ts` and `PluginHost.tsx` run the owner's hook for each mount of the point and list leaves from `eligible()`.
- 2026-11-29 Fixture pair: the owner's tab and menu points carry `tags: 'list'` and its sidebar point `capabilities: 'list'`; the contributor gains `gated-tab`, `gated-tool` and `loaded-tool`; the seam's `extensions` phase asserts them on the real host.
- 2026-11-29 Docs: the author reference (`extension-api-v1.md`) and the runtime reference (`extension-runtime-v1.md`) say list facts, `includes`, a condition on every kind, `SidebarV1.useOutletContext` and its three states, and the bounds.
- 2026-11-29 Review round (Main): see "Review round" below.
- 2026-11-29 Rebase onto EX7a and EX4: see "Rebase onto EX7a and EX4" below.

## What was added, by file

| Part | Files |
|---|---|
| Wire decoder, bounds, author types and their tests | `packages/omniviewdev-runtime/src/ui/extensions/{json,wire,v1}.ts`, `wire.test.ts`, `scripts/fixtures/extensions-v1-author.ts` (three `@ts-expect-error` for lists) |
| Packager and its pair | `packages/omniviewdev-vite-plugin/src/extensions/manifest.ts`, `scripts/fixtures/extension-pair.ts`, `scripts/extensions-v1.test.ts` |
| Projection, authority, role loader | `ui-next/plugins/host/{extensionContract,extensionProjection,extensionAuthority,extensionRoleLoader}.ts` and the tests of the first two |
| Contract | `ui-next/plugins/contract/{v1,admit}.ts`, `admit.test.ts` (one refusal row) |
| Sidebar mount and its facts | `ui-next/plugins/host/{sidebarMount.ts,PluginHost.tsx,ExtensionView.tsx,ContributionBoundary.tsx}`, `PluginHost.sidebarMount.test.tsx` |
| Real host | `ui-next/plugins/fixture/src/entry-extension-owner.tsx`, `ui-next/plugins/e2e/seam.check.mjs` (four assertions, four controls) |

## Differences from the plan, and why

1. **The owner's hook runs in a component of its own, not in `useSidebarMount`.** The plan says to call `useOutletContext` unconditionally in the sidebar host component. `PluginHost` and `MountedLocation` are not keyed by owner and a plugin's hook is another plugin's hook count: calling it inline would throw "rendered more hooks" when the rail changes owner or a plugin reloads, and take the whole window with it. `SidebarFacts` is the one wrapper used at both mounts of the point (the rail's and the tab's, each with its own lease): a `ContributionBoundary` keyed by plugin and generation (another load can call other hooks) with `resetKey` the visit (a hook that threw is asked again at the next one), around a `Suspense` whose fallback, like the boundary's, is `NoFacts`. `OutletContextSource` calls the hook with the context `useNodes` is told (`useSidebarContext`, shared with `NodesSource`).
2. **`ContributionBoundary.resetKey` is `unknown`, compared by identity.** `activeVisit` changes only when another tab becomes active, so a string cannot tell two visits of one tab apart; the visit object (`origin`, `visit`) can.
3. **Three states, the lead's decision.** An object from the hook is *known*; `undefined` is *not known yet* (what was known stays, nothing with a condition is listed before the first object, the mount is `pending`); a hook that throws or suspends (`clear`), or none, is *no facts*. Unknown is never true. `ExtensionView` refreshes a sidebar Body in place when a list it requested changes and still matches (it did so for a detail tab only, because a sidebar had no field to change), and a restored conditional tab draws the host's loading page until the hook first answers.
4. **`observeSidebar` no longer takes the visit.** The visit moved to `attach(visit)`, so one observation lives for an owner and a scope and the leaves stay drawn across a navigation; a mount that has never been attached lists nothing, since a condition cannot be tested without a lease. The lease is still new for each visit. The cleanup writes nothing to the snapshot (see "Review round", item 4).
5. **Leaves come from `eligible()` where a placement exists; elsewhere from the point's declared bindings.** `sidebarGroup` draws what `eligible` allows the placement, which is where EX4's limits apply (8 of one contributor, 16 in all, after the conditions): the group counts nothing of its own. A tab's face (`viewFace`) and the switch of a tab's connection (`viewBinding`) have no lease and no facts: they ask whether the point declares the leaf, so an entry declared after the sixteenth (or past its contributor's eighth) is named and switched in its own tab, and the face of a restored conditional view shows its label while the main area says "View unavailable" where the list lacks the value (open item).
6. **`DetailOutlet.context` (`detailDefinition.ts`) needed no change**: it is `Readonly<Record<string, unknown>>` already. `TerminalMenuOutletV1.outlet.context` was widened to `string | number | readonly string[]` instead.
7. **`loadExtensionBody` no longer refuses a sidebar Body that requests a field.** A condition's field must be requested, so a conditional sidebar offer has an effective field; the refusal of a `read` stays. The plan does not name this line.
8. **Read rows and facts have two types** (`Row` and `Fields` in the wire types, `RowFields` and `Fields` in the author types) so that `defineRead` refuses a list at compile time and the decoder at build time.
9. **The author's build error names the offer and the field** (`Extension manifest condition on "tags" of offer "gated-tab": expected includes, not equals, for a list field`), not a path into the generated manifest.
10. **One test of gating for each kind stays in `extensionAuthority.test.ts`** (a short loop), because the stage's acceptance says a condition gates each kind in a unit test; the duplicate decoder rows, the admission test and the other `it.each` are gone. `admit.test.ts` keeps one row, the refusal (a guard), and not the positive case.

## Review focus of the plan, answered

- **Bounds.** 64 strings of 256 UTF-16 units, own array only; N and N+1 for both and for the `includes` string; a list counts against the 16 KiB projection bound (63 strings of 256 units fit, 64 do not); the `includes` string is bounded by the parser's nesting limit as well (a list as `includes` is refused as a sixth container).
- **No coercion.** A string for a list, a number or anything but a string in a list, a hole, an accessor, a hidden element, an array-like or a nested list is no fact; `equals` on a list and `includes` on a scalar never match and read nothing (the decoder refuses them first).
- **No other field is inspected on a non-match.** The effective set is established before the first descriptor, the tested facts are read in order, and the first failure stops (`extensionProjection.test.ts`, "reads the tested facts in order").

## Review round (Main, 2026-11-29)

| # | Finding | Change |
|---|---|---|
| 1 | A hook that suspends was not contained; two copies of the boundary | `SidebarFacts` (difference 1). Tests: it suspends and a later navigation still draws, then the entry is listed when it answers; it throws, drops what it said, and is asked again at the next visit; a reload to a hook of another count starts afresh |
| 2 | The face and the witness cut the declared leaves to 16 | `viewLeaf` without bindings does not cut. Test: a restored tab of the 17th declared entry is named by its label |
| 3 | Unknown was taken as false | Three states (difference 3), in the contract comment and the author reference. Tests: `undefined` keeps the view; a list that still matches is told to the open view; a restored tab is loading, then drawn |
| 4 | Mutants without a test | Table below. `attach` cleanup: the mutant "drop the bindings" was equivalent (every path republishes at the next attach and no render runs between a cleanup and the next attach), so the write is gone instead of tested; a navigation keeps the group's nodes (asserted by identity) |
| 5 | The south check passed with facts never delivered | The owner's hook says `loaded` (and nothing until the window has the connection); the contributor's `loaded-tool` is listed in both connections; four decoy controls (`gated-tab`, `north-leaves`, `beta-no-gated`, `south-leaves`) each trip their own words and pass with `SEAM_REMOVE`; step 1b opens the group only when it is closed |
| 6 | Messages, names, comments | Build errors name offer and field; `SidebarFacts<T>` replaces `SidebarContext<T>`; the contract comment and the test comment agree and say that a stable object spares re-testing; RT line 216 mentions lists |
| 7 | Bloat | The decoder duplicate, the authority admission test, six `@ts-expect-error` lines and the positive admit test are gone (difference 10) |

Each mutant below was applied with the edit tool, the test file run, and the file restored with `git checkout`; the test named failed:

| Mutant | Fails |
|---|---|
| boundary key without the generation | starts the hook of a reloaded owner afresh |
| the boundary's fallback draws nothing (no `NoFacts`) | contains a hook that throws |
| no `resetKey` | contains a hook that throws (the last step) |
| no `Suspense` | contains a hook that suspends |
| `checkNodes` without the eligible bindings | ends the mount of a view whose entry the owner stopped listing |
| loader without the sidebar read refusal | never loads a Body for a sidebar entry that asks for a read |
| `viewLeaf` cutting the declared leaves to 16 | names the entry of a restored tab declared after the sixteenth |
| a sidebar Body not refreshed in place | keeps its view while the list is not known or still matches |
| `undefined` taken as an answer | the same test |
| no loading page for a pending view | says a restored view is loading |
| `attach` cleanup writing `UNMOUNTED` | none: equivalent, so the write was removed |

## Rebase onto EX7a and EX4 (2026-11-29)

The three commits of the stage were squashed first, so that each conflict was resolved once. Five files conflicted, and a sixth merged cleanly but called a signature that changed:

- `sidebarMount.ts`: EX4's note says that EX6 moves the sidebar's leaves onto `eligible` and the local count goes. The leaves already come from `eligible` (the clause that skipped a conditional edge at a sidebar point in `#resolve` was deleted by this stage), so the count of eight per contributor and the cut to sixteen are gone: `sidebarGroup` and `groupOf` are one function, and `SOURCE_LIMIT` is not imported here. `#build` already counts an unconditional sidebar offer past the contributor's eighth as `over`, and does not count a conditional one.
- `PluginHost.sidebarMount.test.tsx` (merged without conflict, but it called the old signature): EX4's test of sixteen leaves and eight of each contributor moved to `extensionAuthority.test.ts`, which tests `eligible` at a sidebar placement; the test of eighteen roles of one contributor, which goes through the real mount, stays.
- `extensionAuthority.test.ts`: both sides added a `describe` after the same test; both are kept.
- `entry-extension-owner.tsx`: EX7a's overview page and this stage's sidebar hook; both are kept.
- `seam.check.mjs`, three hunks: `drawn()` has no `menu` count since EX7a (the header menu is read by `headerMenu()`), so the `shown` shape keeps EX7a's and adds the `Gated` tab; the keyboard path of EX7a (the header menu opens the tool and its group of the sidebar is left open, asserted) replaces this stage's `openTools()` before the tool is chosen, since the group is open there; EX7a's `menu-alone` step and this stage's south step are both kept in that order.
- `extension-runtime-v1.md`: the bounds table has EX4's two rows, with the list bound added to the first.

## Open items (recorded, not fixed in EX6)

- **The face of a restored conditional view.** `describeView` has no lease, so a background or restored tab of a conditional leaf shows the leaf's label while its page says "View unavailable" where the list does not include the value. The main area is right; a title that agrees needs the facts of a mount that is not on screen.
- **A hook that answers `undefined` for ever** leaves a restored conditional tab loading for ever: there is no deadline, by the lead's decision that unknown is not false.
- **An owner switch on the rail draws the extension group one render later than before:** a mount lists nothing until it is attached (difference 4), where it listed the point's declared leaves at once.
- **The face of an entry past its contributor's limit.** A restored tab of an unconditional entry beyond its contributor's eighth shows its label (the face has no placement to ask `eligible` of) while its page says "View unavailable"; it is the same gap as the conditional face above.
- **Per-source cap per point** (EX1's open item) is untouched.

## Verification (2026-11-29, macOS arm64, worktree root, after the rebase onto 90e6c5190)

- Types and lint: `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json` and the kit's `typecheck`: no errors; `eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`: clean; `pnpm --filter @omniviewdev/kit run verify` ok (vocabulary guard included); `node --test scripts/react-compiler.test.mjs` 13 of 13. `task packages` was run after the rebase.
- Runtime package: `vitest run` 1,086 passed, 4 skipped; one file (`resourceErrorTransport.test.ts`) does not run for want of the `C02_ERROR_CORPUS` that CI generates from Go; `api:check` ok. Packager: `pnpm --filter @omniviewdev/vite-plugin run test` 52 tests, 51 passed, 0 failed.
- Root `pnpm test`: 518 files passed, 1 skipped; 12,065 tests passed, 3 skipped. `node scripts/ci/seam-shards.mjs check` ok (32 phases, 285 controls, 27 units); `node --test scripts/ci/seam-*.test.mjs scripts/ci/main-red.test.mjs scripts/ci/changes-workflows.test.mjs` 83 of 83.
- Real host (`pnpm --filter @omniviewdev/vite-plugin run build`, `OMNIVIEW_UI=next task build:server`, then `env -i PATH HOME ENGINES=webkit,chromium SEAM_PHASES=extensions node ui-next/plugins/e2e/seam.check.mjs`): the phase passes in WebKit (9.2 s) and Chromium (8.1 s); `SEAM_CONTROL=extensions` in each engine: 23 of 23 controls detected for their own words (the 23 keys of `EXTENSIONS_CONTROLS`: this stage's four, EX4's `problems-listed`, EX7a's `menu-own`, `header-keyboard` and `menu-alone`, and the earlier ones); this stage's four with their assertion removed (`gated-tab`, `north-leaves`, `beta-no-gated`, `south-leaves`): not detected, as it must be, in Chromium. What the phase asserts for EX6: the contributor's `Gated` tab is on the first thing's page with the body `Tagged on`, and the second thing's page has the other tabs and not it; north's sidebar lists `Gated tools`, `Loaded tools` and `Tools`, south's `Loaded tools` and `Tools` and not `Gated tools`.

## Not verified

- **Go and Windows:** no Go file changed; nothing was run for it. Linux was not run.
- **A real owner:** nothing was run against the Kubernetes plugin; K2a and K2b re-vendor and place the points.
- **The `loading` page's wording:** it is the list page's loading state under the entry's label; it was asserted by its busy state, not read in a browser.

## Dev tools

- The mutation procedure of "Review round": one or a few changes applied with the edit tool, the test file run, `git checkout -- <files>`; nothing of it is committed.
