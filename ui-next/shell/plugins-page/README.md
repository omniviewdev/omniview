# `ui-next/shell/plugins-page/`: Plugins

The host's singleton Plugins tab (`host:plugins`) shows installed plugins and the public registry. The page is host code and does not depend on any particular plugin. See [PL1](../../../docs/ui-next/status/PL1.md) for the original inventory work.

## Using the page

- Switch between Installed and Registry. Search, filter or sort each list without fetching it again. Recently updated uses the release date where reported; unknown dates sort last. Refresh the catalog and active release details from the sidebar.
- Select a plugin to see Overview, Versions, Changelog, Permissions, Reviews and Status. Installed shows its own package or source folder’s `README.md`, Details, and extension points; it never borrows a listing’s README. Registry shows the published README and public reviews even when the same ID is linked in Installed, but cannot replace that link. If a linked README can no longer be read, Overview offers Retry instead of showing its old contents.
- An installed plugin shows its registry listing (the **Official listing** chip, downloads, rating and reviews) only where the host verified that registry’s signature on the installed package. A package opened from a file shows none of it, whatever ID it names, and Registry says of it that it was installed from a file, not from that registry. Only the built-in registry calls a plugin official.
- Confirm an install, update, reinstall or downgrade for a specific registry release. The confirmation identifies the listing and shows the selected package's declarations, not grants. Omniview refuses a change if the registry or installed package changes after selection.
- On a feature build, choose **Registry**, select a plugin, and check the version and channel before installing. Use **Refresh the registry** if the build arrived after opening the page. With Settings → General → Updates set to Automatic, an enabled registry installation following the host gets newer compatible releases on startup; otherwise the update is only reported. Choosing a different channel in **Versions** pins it instead.
- Invited to test a private plugin? Choose **Sign in** below the Registry list, check the code and approve it in the browser with the GitHub account that was invited. Private plugins then appear under **Shared with you**, with what to test. They install and update like any other, and prereleases are offered. When access ends or you sign out, an installed plugin stays and the page says why it gets no updates. The sign-in is kept in the system keychain, needs the default registry URL, and can be ended here or in Connected apps on the marketplace.
- Use the Installed switch to enable or disable a plugin. Reload, retry and uninstall remain available where the host supports them. The header and status lane report what the host actually did.
- In the desktop app, use Add a plugin to install a package file or link a development folder. For a package file the host shows the file dialog, asks in its own consent window (install, update, downgrade or reinstall) and installs only the bytes it read for that question. For a linked plugin, Status shows its development state and offers Rebuild and build output. Browser server mode does not expose native pickers.

The sidebar belongs to this page. The palette's Plugins command opens the tab.

## Files

| Path | What |
|---|---|
| `core/types.ts`, `core/inventory.ts` | What the page reads of the host's inventory (`PluginInfo`), bounded and typed; the member that holds the raw text of the last error is never read |
| `core/events.ts` | The two events read for one plugin (`plugin/state_change`: an id and a phase; `plugin/enablement_changed`: an id and a flag), as values the host owns; no text |
| `core/state.ts`, `core/words.ts` | The one state of a plugin (the rail's words and the window's plugin store for the interface half; the host's phase for the rest) and the host's own sentences, including the Uninstall confirm's |
| `core/availability.ts` | What can be done now, and why not when it cannot (a plugin that is turned off is not reloaded; the product's own plugin is not uninstalled) |
| `core/model.ts` | Installed rows, event ordering, lifecycle actions and per-row change notifications |
| `core/catalog.ts`, `registry.ts`, `host.ts` | Catalog and release policy, query cache and host bindings |
| `sharedRegistry.ts`, `SharedAccount.tsx`, `SharedNotice.tsx` | The plugins shared with the person: their list, the sign-in below it, and what is said of access that ended. The host's side is `backend/pkg/plugin/shared_registry.go` |
| `hooks.ts`, `PluginsPage.tsx`, `index.ts` | React over the inventory, page actions and registration |
| `List.tsx`, `Row.tsx`, `Detail.tsx` and parts, `Tile.tsx`, `ConfirmUninstall.tsx`, `StateChip.tsx` | The panes, the plugin's tile (24 px in a row, 28 px in the header) and the dialog |
| `ExtensionsCard.tsx` | What the plugin does with extension points, read from the window's extension authority and not from the plugin (EX5b): the places it lets other plugins add to and what it adds to other plugins' places, each with the facts it reads, what a menu item does and the condition that limits it; in the card's place, why there is nothing to say (not running, or its manifest refused). A fact that only a running plugin can give is never built here |
| `failureReport.ts` | A failed action as the host's sticky notice: the words are chosen by the CLASS of the error (`parseAppError(error).type`), never by its text |
| `probes/` | `world.mjs` (the invented plugins both sides of a probe draw), `mock-plugins-measure.mjs` and `mock-plugins.json` (the design's rectangles and paint for the scenes below), `fixture.tsx` and `plugins-probe.mjs` (the page over the real shell, against the mock) |

## The registration (the host's route registry)

`ui-next/plugins/host/hostPages.ts` is a registry of the host's own pages: `registerHostPage(page)` (one call each; `PluginHost.tsx` registers this page), read by the tab model's `describe` and `availability` (`contributions.ts`), by the page host that draws the route, and by the palette (`palette.ts`: a command `host.<page id>`, "Plugins", opens the singleton tab). A test or a probe registers `createPluginsPage(deps)` over fakes in its place. The frame of a host route has the window's rail (no entry of it is current: no plugin is on screen) and no sidebar track; choosing a plugin on the rail while a host page is on screen opens that plugin. The shell insets every page 12 px inside its island; this page takes that inset back so that its list is flush, as the mock's sidebar island is (`PluginsPage.module.css`).

## The reference (the mock) and the probe

`probes/mock-plugins.json` records the design's page in WebKit and Chromium at 1440 x 900 and 1280 x 800 for the scenes running, failed, disabled, starting, empty, uninstall, busy and rowStates, with the six invented plugins of `world.mjs` written into the mock's world. Where the mock draws the list in the shell's sidebar slot the page draws both panes in its island, so compare sizes and offsets inside each pane, not absolute x (the rail adds 40 px).

## Local parts and the kit part each should become

| Here | Kit part | Notes |
|---|---|---|
| `Row.tsx` (a selectable two-line row with a tile and a state chip) | `SelectableRow` | the mock's `H.listrow` with a lead tile |
| `Tile.tsx` (a plugin's glyph on a tint of its hue, at 24 or 28 px) | `KindTile` with a size and a tint | the kit's `KindTile` has two sizes and no fill; the hue is the plugin's accent, as the rail's and the kit's are |
| `Header.tsx` (an identity header with right-aligned available actions and in-place progress) | `IdentityHeader` | the mock's `H.identityHeader` |
| `StatusLane.tsx` | `Notice` | the mock's `H.notice`; the kit has none |
| `ConfirmUninstall.tsx` | `Dialog` | a native `<dialog>` with `showModal()`, as the palette's |

## Lifecycle and evidence

Enable saves the choice and reloads the plugin; saving the choice alone does not start it. Failures use host error classes, not raw plugin text. The uninstall confirmation names what the host retains. See [the registry status note](../../../docs/ui-next/status/plugin-page-registry.md) for shipped registry changes and verification.
