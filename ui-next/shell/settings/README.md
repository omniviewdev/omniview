# Settings

Settings draws host and installed-plugin settings from the settings service (`backend/pkg/settings`). The service owns snapshots, validation and commits. Settings never infers a stored secret from its redacted value.

Status, the legacy findings, the decisions and what is not done: `docs/ui-next/status/ST1.md` (the resume file).

## Two containers, one content

Where the app has native windows, Settings is a **window of its own** (kind `settings`, non-modal, one instance, hidden rather than destroyed). In a browser it is the **same content as a modal sheet**. Both next-shell frames prefer 1280 × 800 px; the native window fits the screen's work area and the sheet leaves clearance around it in the viewport.

| Container | Where | What draws it | Opens by |
| --- | --- | --- | --- |
| the window | native app | `window.tsx` (lazy chunk) -> `view/WindowSurface.tsx` | the host: the menu's Settings (Cmd+, is the menu's accelerator), the gear and the palette command ask `WindowClient.OpenSettings('')`; a second ask focuses the open window |
| the sheet | browser | `surface.tsx` (lazy chunk) -> `view/Surface.tsx` (the kit's `Sheet`) | the gear, the palette command "Settings", Cmd/Ctrl+Comma (`chords.ts`, `useSettingsChords.ts`) |

Both draw `view/Body.tsx`, so both list the same pages: the host's categories (`model/adapter.ts`; the Keyboard page is the host's category `keymap`, a page with no form field, drawn by `plugins/host/actions/KeyboardSettings.tsx`) and the installed plugins'. The window has its own keymap, installed from the person's bindings (`chords/windowBindings.ts`), and the Keyboard page there lists the host's default commands; only the workspace's sheet adds the plugins' suggested shortcuts, so a request for the Keyboard page opens the sheet. Body: a 244 px navigation pane and a separate page pane with a 5 px gutter. The page pads by `--ov-page-pad` (24 px); dividers and group lines run to the pane's edge. The panes stack on narrow screens. Search stays above the scrolling navigation tree (see Navigation and pages). The page pane also holds loading, Retry and empty states. The browser sheet uses the kit's dialog header. The native window has a draggable 41 px caption with a Close button. Escape and Cmd+W / Ctrl+W hide it.

### How the entry decides

`ui-next/main.tsx` renders `WindowKindScreen`. In a browser there is no native window: the shell is drawn at once. In a native window the page asks the host's window service which window it is (`resolveWindowKind`: `Window.Name()` and `WindowClient.List()`, the kinds) and draws nothing until it knows; kind `settings` draws `window.tsx` and NO shell, any other kind (and any failure) draws the shell. `?screen=settings-window` draws the window's content in a browser page: development, the seam check and the probes use it as they use `?screen=parts`.

The window follows the host's window service (`backend/window/settings.go`): `OpenSettings(target)` makes a request `{requestId, target, visible}` (event `settings/state`; `GetSettingsState` reads it); a new `requestId` with `/settings?category=<id>` selects that page (`model/target.ts`), a change of `visible` is a show or a hide, a show refetches. A window that is hidden draws nothing (`content-visibility: hidden`) and runs nothing.

The host creates one hidden Settings web view after the main window paints. An immediate click can race that startup. `WindowKindScreen` transitions from an empty Suspense boundary to Settings so React can mount the lazy page without first committing a fallback and delaying the retry. The window stays out of focus order, takes no drop and remains hidden on a Dock click.

The page says when it has drawn a request (`SettingsRendered(requestId)`, from the commit that drew it, after layout is forced and the fonts are in: the window is hidden, so no animation frame comes) and the host shows the window then, or after 250 ms without the word. A late word, one for another request or one from another window changes nothing. A request without a new target (`OpenSettings('')` on a window that has one) shows the page as it was, at once.

## Layers

- `model/` is plain TypeScript with no React or kit import (`model/purity.test.ts` holds that): `types.ts` (the host's snapshot and the two clients), `adapter.ts` (the host's categories and settings -> pages, rows, the field model's definitions; what is NOT drawn is read from the declared `host:` editor of a setting, which the owning page draws), `session.ts` (the snapshot, the form store of `shell/core/fields`, apply-on-change, the host's events, announcements), `target.ts`, `testing.ts` (the host in memory, for tests and probes; nothing in the product imports it).
- `host.ts`, `chords.ts`, `context.tsx`, `Settings.tsx`, `Gear.tsx`: the always-loaded part. The control (`createSettingsControl`) holds whether the sheet is open, the page it was last on and the loading of the rest; closed, it is a store that holds nothing (no node, no listener, no timer). With `openWindow` it asks the host for its window instead and falls back to the sheet if the host cannot.
- `runtime.ts`: the production clients over the generated bindings (`SettingsService`, `WindowClient`, `Events`).
- `view/`: `Body`, `Nav`, `Page`, `Sections`, `SettingRow`, `slots`, `coreSlots`, `words` (the vocabulary: what the lane says), the two containers.

## Navigation and pages

The mock's choices that changed are listed in `docs/ui-next/status/settings-summary.md` (divergences D1 to D11).

- `view/Nav.tsx` draws the kit `Tree` (`@omniviewdev/kit`), with `filterTree` and `createMatcher` from the kit for search. There is no Core node: core pages are top-level rows in semibold, ordered by the host's declared `order`; a page whose `parent` names another page nests under it. A flat, non-collapsible "Plugins" caption separates a second tree of plugin pages (a plugin's declared child pages nest under its root). Tree indent, chevron slot and edge-to-edge selection come from the indentation tokens (kit README, "Indentation"); the nav keeps no measure of its own. A page with a changed field shows a modified dot.
- Search covers page titles and keywords, group labels, setting labels and setting keywords. Matches are marked with the kit `Highlight`; each result names its place (`Editor › Minimap › Group`). The match modes (case, whole word, regex) are the kit `SearchField` modes; an unusable regex is said, never thrown.
- `view/Page.tsx` draws a header (breadcrumb of the page's ancestors as links, title, "Revert changes" when the page has session changes, description), a full-bleed `Divider`, then the page's slots and groups. It compares no page id: what is special is a slot (below).
- `view/Sections.tsx` and `view/sectionTree.ts` turn the page's `SectionSpec`s into kit `GroupHeader`s (titled separator with a line to the pane's right edge; collapsible; nested to depth 2, each level one `--ov-indent-step`). The page's own rows have no header. A group folds only when the host declares `collapsed` (or every row is `advanced`) and opens for a modified row or a search jump. A group with no visible row draws nothing.
- `view/SettingRow.tsx` is a thin adapter over the kit `SettingsRow`: `aligned` layout for concise controls, `stacked` for lists and multiselects, a start bar and Reset button for a modified row, one message lane, `restart` note, `disabledReason`, search `matcher`, `flash` for a deep link, `divider` (full-bleed) on every row but the last. A row with no help and no message is 32 px: the lane is not reserved.
- Controls: switch, select, number with unit and bounds, text, path, list, multiselect, color, segmented, slider. An unknown `display` falls back to the type's control.
- Revert: `ScopeSession.changedSinceOpen` / `revertToOpen` keep the host's values from the session's first read; "Revert changes" writes a page's changed settings back in one commit. Secrets and read-only settings never count.

## Slots

`view/slots.ts` is the typed registry. A page slot answers to a page's declared `page`, a `host:` editor the page owns or a field id, at `replace`, `before-rows`, `after-rows` or `title-aside`; an editor slot draws a declared `editor` in its own row; policies lock rows; group slots add an action at a group's end. `view/coreSlots.tsx` registers the host's own: the Keymap page (`host:keymap`, `plugins/host/actions/KeyboardSettings.tsx`), layout, resource visuals, the plugin registry, the privacy summary, resource history, the theme picker and the material policies. Plugins register `plugin:<pluginId>:<id>` slots through the same API (`plugins/`: `slotIds.ts`, `pluginViews.ts`, `pluginSlots.tsx`, `PluginSlotBoundary.tsx`, `scopedSettings.ts`). A plugin's bundle is imported only when a person opens a row or page that declares its view; search, host pages and other plugins' pages load no plugin code. A slot may name only its own plugin's views: a `host:` name or another plugin's name on a plugin's page names nothing. Author guide and security rules: `docs/plugins/settings.md`.

## Keymap page

`plugins/host/actions/KeyboardSettings.tsx` is the Keymap page: a scheme bar (`Select` of built-in and personal schemes, gear menu: Duplicate, Rename, Delete, Reset to parent, Import, Export, and "Based on <parent>"), a kit `Toolbar` (Expand all, Collapse all, Show modified, Show conflicts with a count, `SearchField` with match modes, Find by shortcut), a bordered kit `Tree` of folders and commands, and a conflict banner. A leaf shows its chords as `KeyHint variant="caps"`, a modified dot, a conflict glyph, and "inherited from <scheme>" when a scheme other than the active one or the root decides it. The context menu offers Add or Change shortcut, Remove a chord, Reset to the parent, Copy command ID and Show same shortcut. Enter or a double click opens a `Sheet` with the kit `ShortcutRecorder`; Find by shortcut uses the recorder in `find` mode. The model is `keymapModel.ts` (rows, conflicts, tree nodes, refusals) over the scheme document of `shell/core/keymap` (`document.ts`, `schemes.ts`, `folders.ts`, `systemChords.ts`). The host stores `keymap.bindings` as document v2 (`active`, `schemes[]`); v1 is migrated once, one way.

## What a row is

Apply-on-change (S125): a switch, a select, a stepper or a text field commits when the field model says it does (a text field on Enter or blur), the host validates and either applies or answers with its own words (shown in the row's lane, the typed text kept), and a value that differs from the default offers Reset in the row's trailing slot. There is no Save and no unsaved question. A secret is drawn only for a sensitive setting the host says whether it holds (`Snapshot.Stored`): its value never reaches the page, the field says "Saved" or not, and clearing commits the empty string.

**Colors** lists the nine built-in themes before installed families. Each choice shows swatches from its own palette; an unavailable saved theme stays visible. Follow System stores separate dark and light choices without changing the fixed theme. Find more themes opens Registry filtered to themes. **Layout and text** uses segmented choices for density and motion and a five-stop text-size slider. The labels and stored scale values (80%, 90%, 100%, 110%, 125%, stored as strings without `%`) come from the host options. Choosing a theme or segment applies that setting; a slider commits once per completed adjustment. Reset restores the host's declared default. A rejected write restores the applied choice and describes the error in the field.

**Window material** and **Surface opacity** follow when the host declares those settings. Unsupported materials remain visible but unavailable. The four opacity sliders (Window frame, Sidebar and page, Menu and picker, Dialog and sheet) paint each step of a drag as it happens and commit one integer percentage on release (the keyboard previews while a key is held and commits on its release). A setting previews live when the window's appearance reader lists it as `live` (`ui-next/appearance.tsx`, the `surfaces` table); its row sends the steps to that reader through `ui-next/livePreview.ts` and never to the form.

A preview paints every window of the app, so the main window follows a drag in the Settings window. The reader relays its hold over the runtime event `appearance/preview`, at most once a frame, and each window paints at most once a frame. Nothing is stored. A gesture ends in one of two ways: `end` (Escape, blur, a lock, the window hiding, the row going, a release on the starting value), which shows the applied value again, including an edit from another window; or `commit`, whose token `release` must name, so that an earlier save cannot touch a later drag. A refused save shows the applied value at once; a save that took, or whose fate is unknown, holds until the host is read. A sender's `pagehide` or unmount ends its holds; a receiver that gets the focus drops another window's unfinished hold, which covers a sender that died.

Each surface setting, and Window material, says what it paints on its help line and has an info button that opens a kit `Popover` with a sketch of the window (`view/SurfaceHelp.tsx`, the `SURFACE_OF` table in `model/material.ts`). `--ov-surface-menu` paints menus, pickers and the filter panel; popovers and hover cards follow the Dialog and sheet setting (`--ov-surface-sheet-raised`). Reset material settings sends only the six material defaults in one commit.

## Staying true to the host

The session shows what the host holds and asks again when that may have changed: on the host's `settings/changed` event for a commit that wrote to a category it draws a setting of (the event names the categories a commit wrote to, `changes.ts`; the layout document is the window's own, so a column choice asks nothing of Settings), when the page is looked at again (focus, visibility, `online`: `view/Body.tsx`) and when the page's events connection comes back (`onEventsReconnect` in `@omniviewdev/runtime/runtime`: in server mode a dropped socket is reopened and nothing told meanwhile is replayed). Only the answer to the newest question is given to the form; a question that is lost is asked again after waits of 0.5, 1, 2, 4 and 8 s (15.5 s in all, `RETRY_WAITS` in `model/session.ts`), and then the session waits to be told something. At rest it holds no timer. What a host-side revision would let it delete is the brief in `docs/ui-next/status/ST1.md` section 8.

## Not drawn yet (the next slices, with what each needs)

`terminal.nativeApplication` (a native-application chooser listing what the host finds), developer-only settings, multi-select / colour / date-time types, AI Tools, Updates and Notifications pages.

Never drawn here, by design: `extensions.disabled`, the list of turned-off extensions. It is not a text to type: the Extensions page of the shell (not built yet) is to write it, one switch at a time. The category's other setting, `extensions.enabled` (every extension on or off), is drawn as any switch, before the Developer page. Only the next shell's host declares the category (`internal/settings/definitions_next.go`): the host of the current shell does not send it.

## Checks

`pnpm exec vitest run ui-next/shell/settings` (model, control, chords, containers, kind screen, stylesheet). Real-engine and real-host checks: the seam scenario `s` (`ui-next/plugins/e2e/seam.check.mjs`) and the settings probe (`ui-next/shell/probes/settings-probe.mjs`).
