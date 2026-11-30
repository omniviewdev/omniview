# EX5b · Extensions page, slot overlay, Plugins-page card

PR #865, merge `01c4922d6`. What they show and how to read them: [author guide, "Debugging"](../slices/extension-api-v1.md#debugging); what they read and their rules: [host reference, "Extensions page, slot overlay and Plugins card"](../slices/extension-runtime-v1.md#extensions-page-slot-overlay-and-plugins-card).

A developer can answer from inside the app "where can plugins extend this window, who is extending it, and why is my contribution not showing", and the person looking at a plugin can see what it declares and adds. Host only; one Go field (`PluginInfo.ExtensionsOff`, set by the manager from the startup override) and its generated binding; no SDK tag or contract change; two generic kit changes (`PageHeader.extendMenu`'s caller `data-*` come first so they cannot replace the trigger's own `data-ov-tip` and `data-ov-menu-label`; a `DataView` table's `data-*` reach its region).

## Decisions

- **The overlay marks places with `data-extension-slot="<owner>/<point>"`** on an element a site already has (the strip, the Overview's tab panel, a header's ⋯ trigger, a table's region, a sidebar group's node by its `~view/<owner>/<point>` ID, a session's screen, a custom page's `[data-page-slot]`). A row's menu, a terminal and a custom page are marked with the **owner's ID** because the contract picks the point when the menu opens (`rowOutlet(row)`, `useMenuOutlet(origin)`, `extensions.menu(outlet, …)`); a custom page is marked from its first menu on.
- **Numbered badges on a lattice, text in a legend.** Floating labels sized by their place could cover each other and the page; a number at the corner on a lattice cannot, and the legend (a pill that opens, moves, collapses and turns the overlay off) keeps the words keyed by number. The overlay is mounted only while on, with one subscription of the authority (`subscribeSlots`); a test counts observers, listeners and subscriptions while it is off. Focus goes to the control that takes the place of the one pressed and returns to where it was when the overlay goes, never to the document.
- **The Why sentence is made by the authority** from the parts of the sentence (`CatalogueEntry.brief`: problem and remedy, without the names the row already says), not cut out of it by the page.
- **A refused plugin is counted** (the Refused chip, `shown` and `total`); a plugin that is not running is listed and not counted (it has no extension). The first version's "New in <version>" mark and update notice, which compared the manifests a window had seen, were removed: they said what this window had noticed after the plugin was running, not what an install adds, and cost an authority that remembered every manifest.
- **One contributor-name helper** (`contributorName` in `notices.ts`: the contribution's name once ready, else the manifest's, else the ID) replaces the lambdas of the host, the detail outlets, the page menus and the terminal menu.
- **The Plugins card does not build the native fact** (the manifest of a plugin that is not running): it says why in the card's place.

## What a real install or update disclosure needs (A28 puts the permission here; not built)

1. **The registry's version record must carry the summary.** `PluginVersion` (`registry@v0.3.1/types.go:40-52`) has none, so nothing the host reads before the archive is unpacked says what a plugin adds.
2. **The host must keep the last manifest it admitted per plugin,** persisted next to the install, so that an update can say what it adds or removes and a window that was not open at the update sees the same.
3. **An install and update flow in ui-next to show it in** (`ui-next/shell/plugins-page/README.md`: progress, an update check and a consent surface, PL1-16 to PL1-18, are later slices).

## Limits

- The manifest of a plugin that is not running is not read, so the card and the page say why instead of what it would add. Reading it needs a native fact (the manifest text of an installed package, bounded, read through the same `os.Root`, in the inventory) and a way for the authority to decode it without making it a source: about 100 lines of Go, binding and TypeScript with tests.
- Problems rows for many incompatible offers are not collapsed (EX4).
- A contributor's runtime-call counts (`backendCalls`) are as of the last time the page built them: a call tells nobody, so the count moves with the next change the page is told of, not live.
- Unseen on the real host: a dev-served source (`dev-served` on the owner's row), the terminal's mark (no fixture opens a resource shell), the light and other themes (dark only; every colour is a kit token), keyboard order and focus rings walked with a keyboard (read from the kit's parts and tests).
- The `seconds` of seam units `extensions` and `controls-extensions` are laptop figures.

## Not verified

The native window (WKWebView), Windows, Linux; the other seam phases and the kit probes; the Kubernetes plugin; a contributor installed from the registry.
