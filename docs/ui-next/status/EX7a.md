# EX7a · Header menus on detail and overview pages; overview outlets; one menu helper

- Goal: an owner may place a menu point in the header of a detail page and of an overview (connection) page; contributed items join the owner's existing kit overflow menu after its own items behind a separator, from one registration per page and resolved when the menu opens; overview pages get the owner's outlets; one composition (`extensionMenu.ts`) serves every menu, and the terminal menu and the Overview's "⋯ <point>" button no longer carry their own merging. Decision A28/A29, plan EX7a (`~/Notes/omniview/ext-fix-plan.md`, not in the repo). Track file: `status/EX.md`.
- Worktree: `~/Repos/omniviewdev/worktrees/ex7a-header-menus`. Branch: `ext/ex7a-header-menus`, cut from `origin/main` a16ea0c85 and rebased onto cf711dd02 (EX3) and then de889511b.
- Repos: host and one optional kit prop. No SDK tag. A plugin that sets `DetailTabContent.menuOutlet` still loads: the host ignores the member (`admit.ts` does not read view members).

## Log

- 2026-11-29 Kit: `PageHeaderProps.extendMenu?(own) => MenuItem[] | MenuSource`, called each time the overflow opens with the header's own items (one `useMenu` registration, as before); two tests; `kit.api.md` +1 line.
- 2026-11-29 Host: `extensionMenu.ts` (`contributedMenu`, `withContributions`, `infoNotice`); `DetailView.headerMenuOutlet` replaces `DetailTabContent.menuOutlet`; `useDetailScope` is `useOwnerScope` for detail and overview pages; `useOwnerOutlets` (strip and header menu from one scope) is used by `DetailContribution` and `OverviewContribution`; `OverviewMenu` and its menu branch are deleted; `terminalExtensionMenu.ts` is rebuilt on the helper.
- 2026-11-29 Fixture and seam: the owner's detail uses `headerMenuOutlet` and two own menu items; the `extensions` phase reads the header menu (baseline, after the install, after the uninstall, owner back), tells the information item as a notice, and opens the contributor's other item with the keyboard.
- 2026-11-29 Real host: the phase passes in WebKit and Chromium; every control (15) is detected in both engines; `menu-info` with its assertion removed passes undetected. Screenshots: `/tmp/ex7a/{chromium,webkit}-header-menu-2-items.png` (the owner's two items, before the install), `-header-menu-5-items.png` (two own items, a separator, the contributor's two with its name as metadata), `-info-notice.png` (the notice).

## What changed (production code, `git diff --numstat cf711dd02`, tests and docs excluded: +419 / −350)

`OverviewOutlets.tsx` 138 → 34 lines; `terminalExtensionMenu.ts` 439 → 322; `extensionMenu.ts` +188; `DetailOutlets.tsx` +70 (the hook); small edits in `detailScope.ts`, `detailPlacements.ts`, `detailMenuTarget.ts`, `PluginHost.tsx`, `DetailPage.tsx`, `detailDefinition.ts`, `notices.ts` (`nameOf` exported) and the kit's `PageHeader.tsx`.

## Differences from the plan, and why

1. **The kit gets the seam, not `DetailPage`'s `PageHeaderMenuItem[]`.** The plan's `extendMenu(own: PageHeaderMenuItem[]) => PageHeaderMenuItem[]` runs at render, cannot carry `metadata` (the contributor's name) and cannot be a `MenuSource`. `PageHeader` takes one optional closed prop and `DetailPage` passes it on. The header still draws its trigger only for an item of its own: an owner with no own item has no ⋯ to extend.
2. **No per-contributor cap here.** EX4 puts `SOURCE_LIMIT` into `ExtensionAuthority.eligible/#project/#refresh` (EX4's message to EX7a); the helper relies on `eligible`. The 12-item cap is tested here; the 3-per-contributor test belongs after EX4 lands.
3. **Helper API.** `contributedMenu(authority, own, opening, acts)` takes `own` (its labels are reserved) and no `diagnostics` (EX4's class is not on main); `acts` = `current`, `watch`, `reach`, `info(binding, demand)`, `openView(binding, demand)`, `name`. `openView` takes the demand because the terminal's handoff must stay current with it; there is no `command` yet (EX8). The result is a `MenuSource` plus `retire`; `withContributions` is overloaded so the terminal gets a source.
4. **Leases.** One lease per opening. It ends when the menu closes with none of its items chosen, when a chosen item's demand ends, when the page's scope ends (the hook's effect cleanup) and when the next opening starts (one opening at a time, as the terminal's: opening the menu again ends information still being read).
5. **The open menu follows withdrawal, not arrival.** A withdrawn item dismisses the menu; a newcomer joins at the next opening. The terminal used to add a newcomer to an open menu and to place the owner's new context on every render of its hook; it now places once and the row witness (`subscribeExtensionRoot`) ends the opening when the record changes.
6. **`terminalExtensionMenu.ts` is 322 lines, the plan aims at ≤250.** What remains is the origin, session and resource-shell checks, the verification of the clicked row's native witness before any disclosure, the status line and the navigation handoff. `terminalExtensionMenu.test.tsx` keeps its 15 cases (one line changed: the `name` dependency): each tests a terminal-only guard (origin per session, stale session, witness, split pane, handoff); there were no listing, order or cap cases in it to delete.
7. **Information is a notice.** `infoNotice` posts `{ title: label, detail: text, severity: info, initiator: user }` for the contributor's source; the notice store cuts `detail` at 120 characters, as its contract says; a failure that is still current is a warning "Information unavailable."; nothing is posted once the choice does not stand.
8. **Overview pages place sections and the header menu, no tabs** (`detailTabPoint` needs an identity, which the page of a connection has none of); their placements' subject is the connection, as the plan says (no reader yet).
9. **Contributor names** come from the window's plugin entries (`nameOf`, as the notices' source names do); a route-less contributor has no entry, so its id is its name (the screenshot shows `fixture-y-peer`). EX4/EX5b can give the helper the inventory's names through `acts.name`.
10. **Seam.** After the menu's keyboard choice opens the tool the sidebar group is open, so that step opens it only when it is closed.

## Open items

- The 3-per-contributor case in the header menu's test, once EX4 is on main.
- A header with no own item has no trigger (kit rule: a trigger that opens nothing is not a control).
- EX7b adds list-row and custom-page surfaces on the same helper; EX8 adds `command` to `MenuActs` and the helper's choice.

## Verification (2026-11-29, macOS arm64, worktree root)

- `tsc` (app, test, kit), `eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`, `pnpm lint:css`: clean. Kit `refresh` then `verify`: 126 files, 3,141 tests, API report ok. `node --test scripts/react-compiler.test.mjs`: 13 of 13. Root `pnpm test`: 516 files passed, 1 skipped; 11,949 tests passed, 3 skipped (before: 515 and 11,929).
- Tests added or converted: `extensionMenu.test.tsx` (15), `PluginHost.detailOutlets.test.tsx` (17: header menu by mouse and keyboard, notice, destination, withdrawal, replaced object, one opening, overview page, quota, A → B → A), `PluginHost.sidebarMount.test.tsx` (1 converted), kit `PageHeader.test.tsx` (2).
- Mutations (rule 28), each reverted: helper (no separator, no reserved labels, lease kept on empty, retire on every close, no withdrawal check, no recheck at choice, reach ignored, notice ignores the choice, no early-ended dismissal, chosen demand not watched, generation check, abort not retiring) and header (no effect cleanup, no retire on reopening, tab outlet on overview): each fails the test named for it, except two guards the authority already gives (placement kind, the surface's own `current` in the choice), which were removed from the helper as redundant. The kit's `extendMenu` call removed fails its test.
- Real host: `OMNIVIEW_UI=next task build:server`, then `env -i PATH HOME ENGINES=chromium,webkit SEAM_PHASES=extensions node ui-next/plugins/e2e/seam.check.mjs` (load average 30 to 45, rule 27): PASS in both engines (17 s for both); `SEAM_CONTROL=extensions`: 30 of 30 controls detected; `SEAM_CONTROL=menu-info SEAM_REMOVE=menu-info`: not detected, as it must be; `node scripts/ci/seam-shards.mjs check`: ok.

## Not verified

- The native window (WKWebView), Windows and Linux; the Kubernetes plugin on a real cluster; a contributor installed from the registry.
- The per-contributor cap (EX4's) and its header-menu test.
- Full `pnpm lint` (only the new trees' ESLint, the UI policy and the CSS lint) and the other seam phases.

## Dev tools

- Throwaway mutation harness (`/tmp/ex7a/mutate.sh`: one exact-string change, the tests, restore) and, for the screenshots, two env-gated `page.screenshot` lines in the seam that are not committed.
