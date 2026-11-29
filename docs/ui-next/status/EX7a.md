# EX7a · Header menus on detail and overview pages; overview outlets; one menu helper

- Goal: an owner may place a menu point in the header of a detail page and of an overview (connection) page; contributed items join the owner's existing kit overflow menu after its own items behind a separator, from one registration per page and resolved when the menu opens; overview pages get the owner's outlets; one composition (`extensionMenu.ts`) serves every menu, and the terminal menu and the Overview's "⋯ <point>" button no longer carry their own merging. Decision A28/A29, plan EX7a (`~/Notes/omniview/ext-fix-plan.md`, not in the repo). Track file: `status/EX.md`.
- Worktree: `~/Repos/omniviewdev/worktrees/ex7a-header-menus`. Branch: `ext/ex7a-header-menus`, cut from `origin/main` a16ea0c85 and rebased onto cf711dd02 (EX3) and then de889511b.
- Repos: host and one optional kit prop. No SDK tag. A plugin that sets `DetailTabContent.menuOutlet` still loads: the host ignores the member (`admit.ts` does not read view members).

## Log

- 2026-11-29 Kit: `PageHeaderProps.extendMenu?: { present: boolean; items(own) => MenuItem[] | MenuSource }`. `present` is a render-time input and draws the trigger (`hasOverflow || present`); `items` is called each time the overflow opens while `present` is true, with the header's own items to read, and answers only the items to add: the kit puts them after every own item (the destructive group too) behind one separator (`withAdded`), so a caller can neither reorder nor remove the header's own. One `useMenu` registration, as before; `present` is part of its revision, so a withdrawal dismisses an open menu. `kit.api.md` and `kit-examples.api.md` by `pnpm --filter @omniviewdev/kit run refresh`; example `OverflowExtended`.
- 2026-11-29 Host: `extensionMenu.ts` (`contributedMenu`, `menuScreen`, `withContributions`, `infoNotice`); `DetailView.headerMenuOutlet` replaces `DetailTabContent.menuOutlet`; `useDetailScope` is `useOwnerScope` for detail and overview pages; `useOwnerOutlets` (strip and header menu from one scope) is used by `DetailContribution` and `OverviewContribution`; `OverviewMenu` and its menu branch are deleted; `terminalExtensionMenu.ts` is rebuilt on the helper.
- 2026-11-29 Fixture and seam: the owner's detail uses `headerMenuOutlet` and two own menu items; the owner's overview of a connection (`overview`) has none of its own. The `extensions` phase reads the header menu (baseline, after the install, after the uninstall, owner back), tells the information item as a notice, opens the contributor's other item with the keyboard, and reads the header menu of the connection page.
- 2026-11-29 Review round (Main; seven findings) and review round 2 (CodeRabbit on #852; four comments), below.

## Review round

| # | Finding | Change |
|---|---|---|
| 1 high | The ⋯ was drawn only for a header with an item of its own, so contributions on a page with none (the connection Overview pages) were unreachable. | `extendMenu` is `{ present, items }` and is append-only (above). The host derives `present` from `useDetailPoints(scope, [header point])`: the request carries `accept` (the reach screen: `menuScreen(acts)`, so conditions and destinations are applied and `present` means a non-empty menu) and `watch` (the strip registry, which is outside the authority: `subscribeDetailTarget`). It is kept by one placement of the page, never computed in a render. Tests: kit 2 (append after own incl. the destructive group; trigger for the caller's items alone and none without); host 3 (a connection page with no own item draws the ⋯, loses it when the contributor goes and gets it back; a page whose only item opens a tab gets it once the strip is attached; an item with nowhere to go draws none). |
| 2 medium | A context-only change of the owner's facts was dropped after the first placement: origin/main closed the terminal menu and aborted the in-flight demand, the new code ran a stale row and told a stale answer (and the header would post a stale notice). | `Contributed.replace(context)` places the facts again on the same holder and runs `check()`. The terminal calls it on every showing, the header from an effect on its outlet. Tests: helper 2; terminal 1 (`mark` changes while the row is chosen); header 1 (`tag` changes while the answer is read). |
| 3 low | Dead exports and aliases. | `DetailInvocation`, `invokeDetailFeature` and `ScalarAnswer` are private and the dead `'text' in result` branch is gone; `useMaybeNotices` (a window with no notices extends nothing); `DetailProps` is gone and `OverviewProps` is `OwnerPageProps` (both pages); the unreachable `merge(items)` path is gone (`withContributions` hands on the contributed source, which only dismisses). |
| 4 low | The notice cut a long answer at 120 characters. | The full text is the notice's `details` (the sentence stays cut). The centre draws `details` in a later slice, so a long answer is stored whole and shown cut until then. |
| 5 low | Seam. | `aria-expanded === 'true'` is asserted, not branched on. New controls `menu-own`, `header-keyboard` (the Ports table already has `menu-keyboard`) and `menu-alone`, each with its own decoy, registered in `EXTENSIONS_CONTROLS`; the uninstall and owner-back controls plant the header decoy as well. |
| 6 | Tests. | The sidebarMount conversion is deleted; the overview-page test is replaced by the no-own-item test; the separator is asserted once per file. The ≤250-line aim for `terminalExtensionMenu.ts` is dropped (about 320 lines). `infoNotice` and the terminal's `select` were not folded: the shared function would be a net addition (the two differ in what they check around the answer). |
| 7 | Notes for the plugin stage. | Under "Open items". |

## Review round 2 (CodeRabbit on #852)

| # | Comment | Change |
|---|---|---|
| 1 | `Overflow` built its `useMenu` revision from the title and the header's own entries only, so withdrawing `extendMenu` while own items remain left an OPEN menu in place and a withdrawn contributed action could still be selected. | `present` is part of the revision (a withdrawal, or an arrival, dismisses an open menu, as a change of the header's own entries does), and `items` is not called while `present` is false. A caller whose added set changes while `present` stays true answers a source, which dismisses by itself. Kit test: the menu closes with focus back on the trigger, the own items remain for the next opening, `items` is called once. |
| 2 | After a row was chosen, the terminal's `openView` dispatch did not recheck that the destination was still the one first named. The shared header path had no record of the named destination at all. | One place, the helper: `MenuActs.destination(binding)` answers the view an item names (the surface's `reach` boolean is gone), the helper remembers what each item named when it was first offered, and its screen requires the same view at every gate (listing, choice, and the waiting demand, which the terminal asks again just before it navigates). `openView(binding, demand, destination)` is given the named view. The terminal's own `destinations` map and `handed` are gone (a flag `started` keeps the rule that a navigation in flight admits its target). Tests: helper (a replaced view opens nothing and ends the lease), terminal (the destination is replaced while the facts are verified: nothing opens). |
| 3 | The destination test withdrew both `inspect` and `show`, so it could not detect a broken screen. | Withdrawing `inspect` alone makes the decoder refuse the whole contributor, because `show` names it. The test makes the destination ineligible through the tab's facts instead, so `show` stays and the menu must leave it out by its screen, then brings the destination back and opens it. With the screen removed the test fails. |
| 4 | The recorded command was wrong. | The command is `env -i PATH="$PATH" HOME="$HOME" ENGINES=chromium,webkit SEAM_PHASES=extensions node ui-next/plugins/e2e/seam.check.mjs`. |

## What changed (production code, `git diff --numstat origin/main`, tests, examples and docs excluded: about +500 / −380)

`OverviewOutlets.tsx` 138 → 34 lines; `terminalExtensionMenu.ts` 439 → about 320; `extensionMenu.ts` +196; `DetailOutlets.tsx` +115 (the hook); small edits in `detailScope.ts`, `detailPlacements.ts` (a request may carry `accept` and `watch`), `detailMenuTarget.ts`, `PluginHost.tsx`, `DetailPage.tsx`, `detailDefinition.ts`, `notices.ts` (`nameOf` exported) and the kit's `PageHeader.tsx` and `overflow.ts`.

## Differences from the plan, and why

1. **The kit gets the seam, not `DetailPage`'s `PageHeaderMenuItem[]`.** The plan's `extendMenu(own: PageHeaderMenuItem[]) => PageHeaderMenuItem[]` runs at render, cannot carry `metadata` (the contributor's name), cannot be a `MenuSource` and cannot say that it has anything to add. `PageHeader` takes one optional closed prop and `DetailPage` passes it on.
2. **No per-contributor cap here.** EX4 puts `SOURCE_LIMIT` into `ExtensionAuthority.eligible/#project/#refresh`, and the helper relies on `eligible` (EX4's message to EX7a). The 12-item cap is tested here; the 3-per-contributor case belongs after EX4 lands.
3. **Helper API.** `contributedMenu(authority, own, opening, acts)` takes `own` (its labels are reserved) and no `diagnostics` (EX4's class is not on main); `acts` = `current`, `watch`, `destination`, `info(binding, demand)`, `openView(binding, demand, destination)`, `name`. There is no `command` yet (EX8). The result is a `MenuSource` plus `retire` and `replace`.
4. **Leases.** One lease per opening. It ends when the menu closes with none of its items chosen, when a chosen item's demand ends, when the page's scope ends (the hook's effect cleanup) and when the next opening starts (one opening at a time). The page keeps one more placement, for `present`.
5. **The open menu follows withdrawal, not arrival.** A withdrawn item dismisses the menu; a newcomer joins at the next opening. Changed facts are placed again (`replace`), as on origin/main. The kit's revision does dismiss an open menu when `present` turns on, as it does for a new own entry.
6. **Information is a notice.** `infoNotice` posts `{ title: label, detail: text, details: text, severity: info, initiator: user }` for the contributor's source; a failure that is still current is a warning "Information unavailable."; nothing is posted once the choice does not stand.
7. **Overview pages place sections and the header menu, no tabs** (`detailTabPoint` needs an identity); the placements' subject is the connection (no reader yet).
8. **Contributor names** come from the window's plugin entries (`nameOf`); a route-less contributor has no entry, so its id is its name. EX4/EX5b can give the helper the inventory's names through `acts.name`.

## Open items

- **For the plugin stage (K1b, K2):** a plugin must re-vendor the host packages and contract types and move its menu outlet from `DetailTabContent` (an Overview tab) to `view.headerMenuOutlet`, and it should give the header menu its own items or none (the ⋯ is drawn for the contributed items alone). A build that still sets `menuOutlet` loads and gets no header menu from it.
- **The per-contributor cap** (3 items per contributor in a menu) comes from EX4's `SOURCE_LIMIT`; its header-menu test waits for EX4.
- EX7b adds list-row and custom-page surfaces on the same helper and the kit seam; EX8 adds `command` to `MenuActs` and the helper's choice.

## Verification (2026-11-29, macOS arm64, worktree root)

- `tsc` (app, test, kit), `eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`: clean. Kit `refresh` then `verify`: 126 files, 3,143 tests, API report ok. `node --test scripts/react-compiler.test.mjs`: 13 of 13. `vitest run ui-next/plugins ui-next/shell/panel/terminal`: 156 files, 5,430 tests. Root `pnpm test`: 516 files passed, 1 skipped; 11,956 tests passed, 3 skipped.
- Mutations (rule 28), each reverted, each failing the test named for it: header effect without `replace`; terminal without `replace`; the kit without `present`; the kit not append-only; the helper's `replace` without `place`; no `details`; no strip `watch`; presence without the screen; `destination` without the strip registry; and, in round 2, the kit revision without `present`, the kit not gated on `present`, the helper without the identity of the named view (the helper test and the terminal test), the screen without the destination (the destination test and three more).
- Real host: `OMNIVIEW_UI=next task build:server`, then `env -i PATH="$PATH" HOME="$HOME" ENGINES=chromium,webkit SEAM_PHASES=extensions node ui-next/plugins/e2e/seam.check.mjs`: PASS in both engines after round 2 (the keyboard choice of the contributor's sidebar tool and the connection page go through the new `destination`). The controls were run after round 1 (`SEAM_CONTROL=extensions`: 36 of 36 detected; `SEAM_REMOVE` of `menu-own`, `header-keyboard` and `menu-alone` not detected, as it must be) and not again: round 2 changed no assertion of the check. `menu-alone` is the check that a page whose owner has no own menu item shows the ⋯ with the contribution: the fixture owner's overview of a connection lists `Describe` and `Open` and nothing else.

## Not verified

- The native window (WKWebView), Windows and Linux; the Kubernetes plugin on a real cluster; a contributor installed from the registry.
- The per-contributor cap (EX4's) and its header-menu test.
- Full `pnpm lint` (only the new trees' ESLint, the UI policy and the CSS lint), the other seam phases, and the controls after round 2.

## Dev tools

- Throwaway mutation harness (`/tmp/ex7a/mutate.sh`: one exact-string change, the tests, restore).
