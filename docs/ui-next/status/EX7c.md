# EX7c · A contributed tab on a list row

PR #862, merge `e7edb56ca`. The contract: [author guide, "A tab on a row"](../slices/extension-api-v1.md#a-tab-on-a-row). Added after EX7b's review; not in the original plan.

Worktree `~/Repos/omniviewdev/worktrees/ex7c-row-tab`, branch `ext/ex7c-row-tab`, cut from `origin/main` `2d17b9ab7` and rebased onto `80190051d` (EX10, with EX5a before it). PR: <https://github.com/omniviewdev/omniview/pull/862>.

From a list row, a contributed menu item whose destination is a detail tab opens that row's own page with the contributed tab selected. The owner's list states each row's page in an optional, additive member of its definition (`ListPageDefinition.rowDetail`), built with the same function as the link of the row's name cell, so the two cannot disagree; the choice goes through the existing `openDetail` path with every menu's destination-identity, withdrawal and limit rules.

## Decisions

- **The member is on the list definition, not on the outlet.** The outlet is the SDK's exact two-key value (`outletOf` refuses any other number of keys), so a third key would change the SDK. A custom page therefore gets no tab; it would need another optional argument of `extensions.menu` (the fourth, `about`, was taken by EX13). Recorded, not built.
- **The page's key is stated by the list** (`RowDetail.key`, default `getRowKey(row)`, text of 1 to 256 characters): a row's key is a per-read hash and a page may name its object by a uid, so the tab was never selected without it. At ready time a page whose key differs from the launch's is said once per owner page in the console with both keys (developer-facing; no diagnostics entry, which would blame the contributor).
- **What the origin holds to is the connection, not the place.** A row's place ends with the very move the choice makes and the list page is unmounted by it; `heldOf` holds the connection the choice was made in and `onRetire` listens to the window's connections.
- **The choice is a push in the tab the menu was opened in, even where another tab already shows that page.** Back returns to the list. The tab model's `smart` open is not used, and modifiers and the middle button cannot reach a menu choice (`MenuItem.onSelect` takes no event), so there is no background or new-tab form.
- **A pending choice is for the very showing of the page it pushed** (the tab model's `staleOrigin`): Back and Forward no longer leave it armed, for the terminal's choice too. The choice waits while the page is `refreshing` (no scope key then).
- **`rowDetail` addresses an object in the list's own connection.** `targetOf` refuses an answer whose parameters the launch would drop or override (a connection, a parameter the page does not address an object by); the row then has no tab item and the console says which, once for the list.
- **`DetailPageDefinition.tabPoints`** (admission-checked) states the tab points a page places; a page that states them is offered items only for those, for a terminal's items too. A page that does not state them is offered any, and one that does not place the tab opens with no tab selected and ONE information notice from the contributor, "That view is not available for <object>."
- An open menu is dismissed when the view its item opens is withdrawn or switched off (`contributedMenu` follows the point of every destination).

## Limits

- A card or a row of a custom page is offered no tab.
- A row's target changing while its menu is open is not asked again: `rowDetail` answers the same for as long as the row has its key (the contract says so).
- The "not available" notice is also told when the page is `not-found`, `denied` or `failed`: the choice is spent on a page that cannot show the tab, and the person is told beside the page's own state.
- The `seconds` of the seam units are unchanged (one control more).

## For an owner adopting it (written for the Kubernetes Pod list)

Build the name link and `rowDetail` with one function; `RowDetail.key` is the object's uid (the page's `extensionScopeKey`); `params` are the identity's name and facets only, no `connection`; the detail page states `tabPoints`; the page's key is named only once the object is read and not while it is refreshing.

## Not verified

The native window (WKWebView), Windows and Linux; the Kubernetes plugin; a contributor installed from the registry; Go (untouched); the first nightly's `seconds`.

## Log

- 2026-11-29 done (page, contract): `ListPageDefinition.rowDetail` and `RowDetail` (the shape of a `Link`'s `to` with an optional `key`); `useRowMenu` asks it when a row's menu opens; `rowActs` makes a tab destination open the row's page with the tab selected.
- 2026-11-29 defect found by the test of a pending choice and fixed in the shared intent: it compared the tab and the visit but not the location, so Back before the page was ready and Forward left it armed (`staleOrigin`).
- 2026-11-29 fixture and seam: `pageOf` is both the row's link and `rowDetail`; the contributor's `show-edges` item opens the second thing's page with the Edges tab selected.
- 2026-11-29 review (Main, seven items): `RowDetail.key`, a refreshing page, destination subscriptions, `tabPoints` and a notice, `rowDetail` parameters (see Decisions).
- 2026-11-29 finished: PR #862 merged `e7edb56ca`. Exit test: `pnpm test` 525 files, 12,261 tests (one wall-clock test failed once at load 34 and passed on rerun); the seam passes in WebKit (15.8 s) and Chromium (13.9 s). Next: EX8.
