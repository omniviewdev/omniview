# Settings redesign: summary, divergences and proposals

Status: 2026-12-20. Plan: the Settings redesign plan (`/tmp/settings-plan.md`, section 9). Per-item detail: `settings-k1.md` to `settings-k11.md`, `settings-h1.md` to `settings-h5.md`, `settings-c1.md`, `settings-c3.md`, `settings-m1.md` to `settings-m3.md`, `settings-x1.md`, `settings-int-polish2.md`. Code docs: `ui-next/shell/settings/README.md`, `packages/kit/README.md`, `docs/plugins/settings.md`.

Sections 1, 3 and 4 are recorded: D1 to D22 and A31 in `decisions.md`, B-94 to B-107 in `backend-catalog.md` (B-94 closed), the work in `TRACKER.md` (FM-rest).

## 1. Divergences from the mock

The first eleven come from the plan. The last rows were decided while building and are recorded in the item status files.

| # | Mock | Built | Source |
|---|---|---|---|
| D1 | Nav top level is collapsible "Core" and "Plugins" groups | No Core node: core pages are top-level rows. A flat, non-collapsible "Plugins" caption starts a second tree | plan; `settings-h3.md` |
| D2 | Row start padding 20 px | No top-level indent: rows start at the page padding (`--ov-page-pad`, 24); the modified bar sits in the padding | plan |
| D3 | Row dividers inside an 880 px column | Full-bleed dividers to the pane's edge; no max width (controls cap at `--ov-settings-control-max`) | plan; `settings-k4.md` |
| D4 | Sections flat, never collapsible, never nested | Collapsible titled separators (`GroupHeader`), nesting depth at most 2 | plan; `settings-h4.md` |
| D5 | Core page order curated; setting order unspecified | Declared `order`; alphabetical (by label) when equal | plan; `settings-h2.md` |
| D6 | No breadcrumb | Breadcrumb header, "Revert changes" link, description | plan; `settings-h4.md`, `settings-int-polish2.md` |
| D7 | Modified marker is the reset button and a tree glyph | Also a row start bar, a nav dot and the page Revert link | plan |
| D8 | Keyboard shortcuts are six rows in General | A Keymap page: schemes, tree, toolbar, shortcut recorder | plan; `settings-m3.md` |
| D9 | Plugin grouping is a section list | Pages, child pages, nested groups, order, display and editor hints, conditions | plan; `settings-h1.md`, `settings-h2.md` |
| D10 | Tree indent 26 px per level, 7 px inset, 5 px clearance | One scale: 20 px step, 8 px inset, selection edge to edge | plan; `settings-k1.md`, `settings-k10.md`, `settings-k11.md` |
| D11 | Custom editor and page through an inline `editor(ctx)` | Bundle-loaded slots with fencing, boundary and fallback | plan; `settings-x1.md` |
| D12 | Core node in the nav (S-Nav) | Removed (see D1); a page whose `parent` names another nests under it | `settings-h3.md` |
| D13 | Row height with a reserved message lane and help line (S126) | The lane and help are not reserved: a bare row is 32 px, help or a message makes it taller (the owner prefers space) | `settings-k5.md` |
| D14 | Toggle row: label start, switch at the row end | No `inline` layout: switches stand in the control column; labels are regular weight | `settings-k5.md` |
| D15 | Chevron trails the sidebar row | Chevron leads every tree row, sidebar included; row name reads `Label, 89` | `settings-k11.md` |
| D16 | Keymap editor not drawn | JetBrains-style keymap editor on kit `Tree`, `Toolbar`, `SearchField` modes, `ShortcutRecorder`; no "Keep both" in the dialog (the model refuses overlapping chords, so the dialog names the owner) | `settings-m3.md` |
| D17 | Revert shown per row only | Page "Revert changes" link, baseline from the session's first read; secrets and read-only settings never count | `settings-int-polish2.md` |
| D18 | Search mode menu on the field (plan 2.8) | Three inline toggle buttons (Aa, ab, .*) in the field: the menu crashed without a `MenuHost` and opened off its trigger | `settings-k7.md` |
| D19 | `Tree` node `glyph`, `density`; 24 px hover end slot | `visual`, `surface`; `trailing` always visible | `settings-k3.md` |
| D20 | No page or plugin glyph in the nav | Same (JetBrains has none); tests of plugin marks in the nav removed | `settings-h3.md` |
| D21 | `textSize` slider | `segmented` (a text setting with options) | `settings-c1.md` |
| D22 | `Menu` border `--ov-border-control` | `--ov-border-popup` kept | `settings-k10.md` |

## 2. Not done, recorded gaps

- `radio` and `textarea` display hints; `depth` indent of dependent rows has no source (`settings-h5.md`).
- Telemetry event `settings.slot.failed` is not declared in `telemetry/registry.yaml`; a thrown view is reported as a placement error (`settings-x1.md`).
- No seam-check scenario (rule 37) and no fixture-plugin build entry for plugin settings views; Rule 36 review (plugin channel) is open (`settings-x1.md`).
- Mock-geometry probes (`tour-probe`, `strip-probe`, mock-sidebar) were re-baselined in `settings-int-polish2.md`; `kit-probe` still reports 348 failures that are not the Tree.
- Monaco settings, `dateFormat`, Updates page, `connectionEvents`, `systemNotifications`, `confirmQuit` (`settings-c3.md`).
- The temporary `replace` of `plugin-sdk` is gone: v0.54.0 is tagged and pinned (B-94, closed).

## 3. Backend catalog entries

These are B-94 to B-107 in `backend-catalog.md` (the last id before them was B-93); no renumbering was needed. Class and status as the catalog's columns.

| ID | Class | Where | What | Evidence | Interim in the UI | Status |
|---|---|---|---|---|---|---|
| B-94 | WIRE | plugin SDK `settings/`, `proto/v1/settings/settings.proto`, `pkg/sdk/plugin.go`; host `go.mod` | Cut and tag `plugin-sdk` v0.54.0 with the settings metadata (`Setting.group/order/display/editor/...`, `Category.parent/groups/page`, `Condition`, `ListCategories`, `PluginOpts.SettingsPages`). The host builds against a local `replace`. | `settings-h1.md` | `go.mod` `replace` to `worktrees/wip-settings-s1b`; must not merge | todo |
| B-95 | TANGENTIAL | plugin repos (kubernetes, containers, vault) | Migrate plugins to declared pages, groups, order, display and conditions; the old flat list shows as one `plugin` page. | plan section 8; `settings-h1.md` | one flat `plugin` page per plugin | todo |
| B-96 | WIRE | plugin SDK `pkg/action/chord.go` `reservedHostChord` | Reserve the scheme chords the SDK does not hold: `Alt+ArrowLeft`, `Alt+ArrowRight`, `Control+Alt+S`, `Control+ArrowLeft`, `Control+ArrowRight`, `Control+PageDown`, `Control+PageUp`, `Mod+Shift+A`, `Mod+Shift+F12`, `Mod+Shift+P`, `Mod+T`. Pinned by `pendingSDKReservation` in `internal/keymap/keymap_test.go`; remove an entry when the SDK reserves it. | `settings-m1.md` | a plugin action may suggest one of these chords | todo |
| B-97 | TANGENTIAL | host `internal/keymap`, `main.go` Migrations | `keymap.bindings` v1 to v2 migration is one way: a build before schemes cannot read a v2 document. Note it in the release notes. | `settings-m1.md` | none | todo |
| B-98 | TANGENTIAL | host `telemetry/registry.yaml`, ingest allow-list | Declare `settings.slot.failed {pluginId, slotId, reason}` (`task telemetry:gen`). | `settings-x1.md` | thrown views reported as placement errors (`ui.error`, source `placement`) | todo |
| B-99 | TANGENTIAL | host `backend/pkg/plugin/settings/controller.go` | A plugin reload with no inventory event cannot be seen by the Settings epoch fence. Emit an explicit generation-change event if one is wanted; the inventory events and the state-change event cover reload, update, dev reload, recovery and unload today. | `settings-x1.md` (F1) | fence on `extension.generation / revision / version / phase` of `ListPlugins` | open |
| B-100 | TANGENTIAL | host `internal/settings/store/plugin_schema.go` | The remembered schema holds only setting ids, so after a host restart a stopped plugin that has not started has no labels or groups. Persisting page and group metadata would keep its page grouped. | `settings-h1.md` | in-memory page cache; a plugin not started this session shows the stub page of stored values | open |
| B-101 | TANGENTIAL | host `backend/pkg/settings/redaction.go` | `RedactSettingsSchema` has no logger, so a dropped condition (one naming a secret setting) is not logged. | `settings-h1.md` | silent drop | open |
| B-102 | TANGENTIAL | host Monaco bridge, `ui-next` | No host-settings channel to the kit `CodeEditor`: `editor.fontFamily`, `fontLigatures`, `tabSize`, `insertSpaces`, `wordWrap` and the existing `editor.*` settings have no consumer. Indentation detection needs a policy. | `settings-c3.md` | settings declared where they existed, not wired | open |
| B-103 | TANGENTIAL | host (formatters) | `dateFormat` has no shared formatter: eight scattered formatters. | `settings-c3.md` | not offered | open |
| B-104 | TANGENTIAL | host `internal/settings` | Updates page: `channel` is a profile-switch flow; `autoCheck` duplicates `update_mode`; moving `update_mode` to its own category needs a cross-category migration. | `settings-c3.md` | Updates group stays on General (mode and interval) | open |
| B-105 | TANGENTIAL | host | No source for Notifications `connectionEvents`, no OS notification service for `systemNotifications`; `confirmQuit` not done. | `settings-c3.md` | not offered | open |
| B-106 | TANGENTIAL | host `internal/netconfig` | Plugins are separate processes: proxy and extra CA settings do not reach them. Needs an SDK or env contract to pass them. | `settings-c3.md` | applies to the host's own clients only | open |
| B-107 | TANGENTIAL | host `internal/netconfig` | Review needed for network and TLS (no `InsecureSkipVerify`, CA read once at startup, an empty or invalid manual proxy fails requests with no direct fallback). | `settings-c3.md` | merged behind review | open |

## 4. Decision row A31

Added to `decisions.md` after A30. Source text: `settings-x1.md`. The date is the day the lead adds it. It supersedes the "settings-section kind is deferred" sentence of A29 for the Settings window.

| A31 | Plugins may contribute custom settings views (DATE, the owner: plugins may contribute custom settings views like JetBrains' `Configurable`, with security handled well): **A plugin may register a custom editor for one of its own settings (`editor: "plugin:<id>"`, placement `settings-editor`) and a custom page for one of its own categories (`page: "plugin:<id>"`, placement `settings-page`) in its bundle's `extensionRegistrations`.** The host loads the plugin's bundle only when a person opens a row or page that declares such a view (never at the window's start, never for search; the bundle is bounded to 4 s), draws the view in the row's control column or the page body (the host owns the label, message lane, revert marker, header and focus order), and falls back to the standard control or rows with the reason and a Retry when the bundle does not load, is slow, does not provide the view or the view throws; a view that throws three times is off for the window's life. **A view reaches only its own plugin's settings:** an editor proposes a value through `onChange`, a page is given one `ScopedSettingsV1` bound to its plugin and its page's declared ids (no host setting, no other plugin's, no `SettingsClient`); every write is the host's own commit (validation, apply on change, restart flags, revert baseline); a secret is told as presence only and never read back. **Epoch fencing and call binding hold (rule 9):** the epoch is per plugin and moves whenever the plugin inventory is read again and that plugin's generation changed (installed, reloaded, updated, stopped); the views of the old epoch are refused and unmounted, and the plugin is imported again; bundle integrity is `importBundle`'s. **No consent (A28)**: the view grants no capability the plugin's trusted host-realm code does not already have. Rejected: a cross-origin iframe (breaks the shared kit, theming and focus; R10 says no containment), shadow DOM (no security value), a looser CSP (the window keeps the host's, no `unsafe-eval`). The old `omniview/settings/editor` (`SettingsEditorV1`) is left to the old UI. Built in X1/X2 (`status/settings-x1.md`). |

Also for `decisions.md`: the keymap document is v2 and the v1 migration is one way (`settings-m1.md`); the indentation scale (`--ov-indent-step` 20, `--ov-row-inset` 8) is the one scale for hierarchical rows (`packages/kit/README.md`).
