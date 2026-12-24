# EX7b · List-row and custom-page menus

PR #858, merge `e5f9b26a6`. The contract members: [author guide, "Owners: placing points"](../slices/extension-api-v1.md#owners-placing-points); composition and where an item is offered: [host reference, "Menus"](../slices/extension-runtime-v1.md#menus).

Worktree `~/Repos/omniviewdev/worktrees/ex7b-row-menus`, branch `ext/ex7b-row-menus`, cut from `origin/main` `90e6c5190` and rebased onto `1088905b3`. PR: <https://github.com/omniviewdev/omniview/pull/858>.

An owner may place a menu point in the rows of a list page and in its custom pages (the landing included). A list's rows are ONE `useMenu` for the table (the kit's `DataTable.rowMenu`); the resolver runs when a row's menu opens, from the row already in memory. A custom page asks `context.extensions.menu(outlet, scopeKey, own)` inside its own `useMenu` or a `PageHeader`'s `extendMenu`. Host only (TypeScript); the kit is untouched; every new contract member is optional.

## Decisions

- **Rows and custom pages are placed lazily.** `placeNow` reads the tab and connection stores when a menu opens and subscribes to none until it is open, so a list with a row outlet has no live scope; the list's header is the one live scope and only when its answer has a `headerMenuOutlet`. What the stage first claimed ("no re-render on tab changes") was wrong for the data hook: the menu hooks read the window's navigation, which changes on every tab switch, and called in `ListContribution` they redrew it and called `usePage` once more. They live in `ListWithMenus`, a child that exists only for a list with a row or header outlet.
- **`ListPage` always calls `useMenu`** (a hook cannot be conditional; one `Map.set` at mount, no render). The table gets `rowMenu` only for a definition with `rowMenu` or `rowOutlet`, so the rows of a list with neither are the `tr` they were.
- **`extensions.menu` takes the SDK's typed outlet** (`menuOutlet(point, facts)`), not a string and untyped facts; with `[]` as `own` it answers the items to add alone, for `PageHeader.extendMenu`; it answers `own` itself, the same array, when nothing is offered or the outlet is malformed.
- **A destination is a sidebar view where the page has the plugin's sidebar, and nowhere else:** a list's rows and header and a custom page of scope `connection` have it; a page read in no connection (a landing) has none, so an `openView` item is never offered there, only information (and a command, EX8). A tab is offered in a detail page's header and, from EX7c, on a row.
- **`rowMenu` and `rowOutlet` are refused at admission when they are not functions** (the rule of `getRowKey`). The contract has no `CONTRACT_MINOR_V1`, so the minor rule is stated in the contract's comment.
- **The board is a custom page of scope `connection` and the lobby one of scope `plugin`, both reached by address**, not sidebar leaves; a `landing` on the owner would change how every other step opens it.
- The helper gains `live()`, so the host asks for a row's facts again only while a menu is open. A route-less contributor is named by its ID in a row menu until EX5b.

## Limits

- **A row's facts are asked again on every `rows` change while its menu is open** (one scan of the rows by key): a very large list with a menu left open and a very fast feed pays that scan per update, and nothing otherwise.
- A landing's rows and cards can be offered information and, from EX8, a command, never a view; a view from a landing connection is a plugin's own navigation (`context.connections.open`). A custom page that wants the kit header's ⋯ for the contributed items alone draws it (`present: true`): the host cannot tell at render that something is offered.
- `CustomContribution`'s Body is not drawn again for a tab switch (the review measured it; no test holds it).

## Not verified

The native window (WKWebView), Windows and Linux; the Kubernetes plugin; a contributor installed from the registry; a landing declared as the owner's `landing` on the real host (a page of scope `plugin` is: the lobby; the rule is the same code); full `pnpm lint`, the other seam phases and the kit probes.

## Log

- 2026-11-29 done (page, contract): `ListPageDefinition.rowMenu` and `rowOutlet`, `ListPageViewV1.headerMenuOutlet`, `CustomPageContextV1.extensions.menu`; admission refuses a non-function; the minor-rule paragraph.
- 2026-11-29 done (host): `pageMenus.ts` (`useRowMenu`, `useListHeaderMenu`, `useCustomMenus` over one `usePageMenus`); `detailScope.ts` split into scope and placement (`placeNow`, `useListScope`).
- 2026-11-29 fixture and seam: the owner's list has `rowMenu`, `rowOutlet` and a header outlet; the board (a custom page) registers a card menu and asks for the header's items through `extensions.menu`; the phase passes with 30 controls.
- 2026-11-29 review (Main, eight items): `extensions.menu` takes the SDK's typed outlet; the claim "no re-render on tab changes" was wrong for the data hook and was fixed (`ListWithMenus`); a plugin-scope page documented.
- 2026-11-29 finished: PR #858 merged `e5f9b26a6`. Exit test: `pnpm test` 520 files, 12,114 tests; CI scripts 83 of 83; the seam passes in WebKit (8.9 s) and Chromium (8.3 s). Next: EX7c (a tab on a row), EX8 (commands).
