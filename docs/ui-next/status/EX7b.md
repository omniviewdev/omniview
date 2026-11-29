# EX7b · List-row and custom-page menus

- Goal: an owner may place a menu point in the rows of a list page and in its custom pages (the landing included); contributed items join the row's context menu (the kit's `DataTable.rowMenu`: ONE `useMenu` for the table, the resolver runs when a row's menu opens, with the facts of that row, from the row already in memory) and the menus a custom page registers itself (`context.extensions.menu`, which the page spreads into its own `useMenu` and `PageHeader`), with the order, caps, destinations and replacement rules of EX7a, on the same helper (`contributedMenu`). The plan's list header outlet (`ListPageViewV1.headerMenuOutlet`) is in. Decisions A28/A29, plan EX7b (`~/Notes/omniview/ext-fix-plan.md`, not in the repo). Track file: `status/EX.md`.
- Worktree: `~/Repos/omniviewdev/worktrees/ex7b-row-menus`. Branch: `ext/ex7b-row-menus`, cut from `origin/main` 90e6c5190 and rebased onto c83304b54 (EX6, #854).
- Repos: host only (TypeScript); the kit is untouched. No Go, no SDK tag. Every new contract member is optional.

## Log

- 2026-11-29 Page: `ListPageDefinition.rowMenu` (the page's own items for a row) and `rowOutlet` (the point of a row's menu and its facts); `ListPage` registers ONE `useMenu` and passes `rowMenu` to the table only when the definition has either, or the host an `extendRowMenu`; `extendMenu` reaches the header.
- 2026-11-29 Contract: `ListPageViewV1.headerMenuOutlet`, `CustomPageContextV1.extensions.menu`, the minor-rule paragraph; admission refuses a `rowMenu` or `rowOutlet` that is not a function.
- 2026-11-29 Host: `pageMenus.ts` (`useRowMenu`, `useListHeaderMenu`, `useCustomMenus` over one `usePageMenus`); `detailScope.ts` splits `useOwnerScope` into `useScope` plus what a detail page wants of it, and adds `placeNow` (the page as it stands when a menu opens) and `useListScope`; `extensionMenu.ts` gains `sidebarActs` (information as a notice, a view opened in the sidebar) and `Contributed.live()`; `useHeaderMenu` is built on `sidebarActs` and takes the outlet member.
- 2026-11-29 Fixture and seam: the owner's list has `rowMenu`, `rowOutlet` and a header outlet; a custom page, the board, registers a card menu and asks for the header's items through `context.extensions.menu`. Six controls and their assertions in scenario x (`row-menu`, `list-header`, `row-open`, `board-menus`, `row-closes`, `row-own`).

## What changed (`git diff --numstat origin/main`; production code of the host and the page, +412 / −99; tests +570; docs, fixture and seam excluded)

`pageMenus.ts` +140; `detailScope.ts` +106 / −54 (`useOwnerScope` split around `useScope`, `placeNow`, `useListScope`); `extensionMenu.ts` +35; `ListPage.tsx` +35 / −4; `PluginHost.tsx` +23 / −8; `contract/v1.ts` +23 / −2 (mostly its comment); `DetailOutlets.tsx` +17 / −25 (the sidebar branch is shared); `definition.ts` +15 / −1; `detailPlacements.ts` +11 / −5; `admit.ts` +6. Tests: `PluginHost.pageMenus.test.tsx` 459, `ListPage.rowMenu.test.tsx` 107.

## Differences from the plan, and why

1. **`ListPage` always calls `useMenu`.** A hook cannot be called "when either is set". The registration is one `Map.set` at mount and no render; what the plan asks is kept: the table gets `rowMenu` only for a definition with `rowMenu` or a host with `extendRowMenu`, so rows of a list with neither are the `tr` they were (test: no row is a trigger).
2. **Rows and custom pages are placed lazily.** `placeNow` reads the tab and connection stores when a menu opens and subscribes to none until it is open (`acts.watch` lives with the opening), so a page with a row outlet has no live scope and no re-render on tab changes. The list's header is the one live scope (its trigger needs `present` at render), and only while the list's answer has a `headerMenuOutlet`.
3. **`extensions.menu` has the plan's signature; `own` of `[]` returns the items to add alone** (the kit's `PageHeader.extendMenu` takes additions, not a whole menu). It answers `own` itself, the same array, when nothing is offered.
4. **A destination is a sidebar view only.** A list and a custom page have no detail strip, so an item that opens a tab is not offered there (`sidebarActs.destination`); the header of a detail page keeps both.
5. **The helper gains `live()`**, so that the host asks the owner for a row's facts again only while a menu is open (a closed opening is dropped, and a list that was opened once costs nothing per patch).
6. **The `useHeaderMenu` of EX7a is exported and reads the outlet member** (`ownData(view, 'headerMenuOutlet')`), so a list whose hook answers a new object each render does not place again while the member is the same object; behaviour for detail pages is unchanged (all of `PluginHost.detailOutlets.test.tsx` passes).
7. **`rowMenu` and `rowOutlet` are refused at admission when they are not functions** (not in the plan; the same rule as `getRowKey`). The contract has no `CONTRACT_MINOR_V1` on main (LS1 is not merged), so the minor rule is stated in the contract's comment.
8. **The board is a custom page of scope `connection`, reached by its address** (as the owner's `overview`), not a sidebar leaf, so the sidebar's expectations of the other steps are as they were. A landing (no connection) is covered by the host test, not on the real host: a landing on the owner would change how every other step opens it.
9. **A route-less contributor is named by its id in a row menu** (EX7a difference 8; EX4's `sourceName` is there for it).

## Verification (2026-11-29, macOS arm64, worktree root, rebased on c83304b54)

- `tsc` (app, test) and the kit's `typecheck`: clean. `eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`: clean. Kit `verify` (vocabulary guard): ok; the kit is unchanged, so no `refresh`. `node --test scripts/react-compiler.test.mjs`: 13 of 13.
- Root `pnpm test`: 520 files passed, 1 skipped; 12,095 tests passed, 3 skipped. New: `ListPage.rowMenu.test.tsx` 5, `PluginHost.pageMenus.test.tsx` 23, two rows of `admit.test.ts`. `node scripts/ci/seam-shards.mjs check`: ok (32 phases, 291 controls, 27 units); the CI scripts' tests: 83 of 83.
- Mutations (rule 28), each reverted byte for byte, each failing the test named for it: the table given `rowMenu` always (page test); no retirement of the earlier opening; no `live()` skip; `bare` ignored (the landing); no refresh of an open row's facts (two tests); a hidden window ignored; a connection that is not connected taken for none; the extension always answered for a list with no outlet; the header ignoring the list's outlet (two tests); a row's outlet not contained; no end of a never-shown opening with the page; a sidebar destination always reachable; the connection left out of `current()` and of `watch()` (the connection-loss test). Not detectable: the `location` clause of `current()` (the route identity check in `visitOf` implies it; the clause is kept from EX7a).
- Real host: `OMNIVIEW_UI=next task build:server`, then `env -i PATH HOME ENGINES=chromium,webkit SEAM_PHASES=extensions node ui-next/plugins/e2e/seam.check.mjs`: PASS in Chromium (8.2 to 11.6 s) and WebKit (9.2 to 12.6 s), load average 6 to 17. `SEAM_CONTROL=extensions`: 29 of 29 controls detected for their own words in both engines; each of the six new ones with its assertion removed (`SEAM_CONTROL=<c> SEAM_REMOVE=<c>`): not detected, as it must be, in both (12 of 12). Seen on the host: a right click on `alpha` shows `Copy name`, a separator, `Describe` and `Open` (named `fixture-y-peer`); `beta` (manager `other`) only `Copy name`; Shift+F10 on `gamma` opens the first's menu; `Open` by keyboard mounts the tool in the tab; the list's ⋯ and the board's ⋯ and card menus say the same; an uninstall with a row menu open closes it and leaves `Copy name`. Screenshots: `/tmp/ex7b/shots/` (WebKit and Chromium, one file for each menu read).
- Cost of a list with no contribution (throwaway test through `PluginHost`, 5,000 rows, a patch to one record, 70 patches per run, four runs each interleaved with `origin/main` in a scratch worktree, load average 5 to 10): both draw exactly one commit and one cell call per patch; median patch 0.81 to 0.92 ms on the branch against 0.78 to 1.51 ms on main (minimum 0.65 to 0.72 against 0.62 to 0.71): no difference outside the noise. The kit's table is not touched (`git diff` has nothing under `packages/kit`), a list with no declaration passes `rowMenu: undefined` (as before), and `ListPage.rowMenu.test.tsx` holds "one row renders for a patch to one row, with a menu as without".

## Open items

- **K2 and plugins** re-vendor the host packages and contract types to use `rowOutlet`, `headerMenuOutlet` and `extensions.menu`; a custom page that wants the kit header's ⋯ for the contributed items alone has to draw it (`present: true` with an item of its own): the host cannot tell a page at render that something is offered.
- **EX8** adds `command` to `MenuActs`; `sidebarActs` then gains its run and busy state.
- **`seconds`** of the units `extensions` and `controls-extensions` are laptop figures from before this step (the phase takes 1 to 2 s more here); set them from the first nightly.
- **A row's facts are asked again on every `rows` change while its menu is open** (one scan of the rows by key); a list of many thousands with a menu left open and a very fast feed pays that scan per update, and nothing otherwise.

## Not verified

- The native window (WKWebView), Windows and Linux; the Kubernetes plugin; a contributor installed from the registry; a landing on the real host (host test only).
- Full `pnpm lint`, the other seam phases and the kit probes (the kit is unchanged); Go (untouched).

## Dev tools

- `/tmp/ex7b/mutate.sh` (throwaway): one exact-string change, the named tests, the file restored. `/tmp/ex7b/listCost.test.tsx` (throwaway, not committed): the cost test, run on the branch and on a scratch worktree of `origin/main`, which was removed. The screenshots came from a local, reverted line in `readMenu` of the seam that wrote `page.screenshot` when `EX7B_SHOTS` is set.
