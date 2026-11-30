# EX7a · Header menus on detail and overview pages; overview outlets; one menu helper

PR #852, merge `cf7471bb8`. What an owner places and what a contributor's item does: [author guide, "Owners: placing points"](../slices/extension-api-v1.md#owners-placing-points); how menus compose: [host reference, "Menus"](../slices/extension-runtime-v1.md#menus).

An owner may place a menu point in the header of a detail page and of an overview (connection) page: contributed items join the kit's overflow menu after the owner's own, behind a separator, from one registration per page and resolved when the menu opens. Overview pages get the owner's section outlets. **One composition (`extensionMenu.ts`, `contributedMenu`) serves every menu**; the terminal menu and the Overview's separate "⋯ <point>" button no longer carry their own merging (`OverviewOutlets.tsx` 138 to 34 lines, `terminalExtensionMenu.ts` 439 to about 320). Host and one optional kit prop; no SDK tag. A plugin that still sets `DetailTabContent.menuOutlet` loads and the host ignores the member (`admit.ts` does not read view members).

## Decisions

- **The kit gets the seam, not a `PageHeaderMenuItem[]` callback.** `PageHeader` takes one optional, closed, append-only prop `extendMenu: { present, items }`: a render-time `(own) => items` could not carry `metadata` (the contributor's name), be a `MenuSource` or say that it has anything to add. The ⋯ is drawn for the contributed items alone when the owner has none of its own.
- **One lease per opening.** It ends when the menu closes with none of its items chosen, when a chosen item's demand ends, when the page's scope ends, and when the next opening starts (one opening at a time). The page keeps one more placement, for `present`.
- **An open menu follows withdrawal, not arrival:** a withdrawn item dismisses the menu, a newcomer joins at the next opening; changed facts are placed again (`replace`).
- **Information is a notice** (`infoNotice`: title the label, detail the text, severity info, initiator user, for the contributor's source); a failure that is still current is a warning "Information unavailable."; nothing is posted once the choice does not stand.
- **Overview pages place sections and the header menu, no tabs** (`detailTabPoint` needs an identity); the placements' subject is the connection.
- **Contributor names come from the window's plugin entries** (`nameOf`); a route-less contributor has no entry, so its ID was its name until EX5b's `contributorName`.
- **No per-contributor cap in this stage:** it comes through `eligible` (EX4); the 12-item cap was tested here.

## Limits

A plugin must re-vendor the host packages and contract types and move its menu outlet from `DetailTabContent` (an Overview tab) to `view.headerMenuOutlet`, and should give the header menu its own items or none; a build that still sets `menuOutlet` loads and gets no header menu from it.

## Not verified

The native window (WKWebView), Windows and Linux; the Kubernetes plugin on a real cluster; a contributor installed from the registry; full `pnpm lint` (only the new trees' ESLint, the UI policy and the CSS lint), the other seam phases.
