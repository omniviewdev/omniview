# Settings M3: Keymap editor

`ui-next/plugins/host/actions/KeyboardSettings.tsx` (default export, no props) is the page slot `host:keymap` (`replace`, registered by H4's `coreSlots.tsx`). It is rewritten as the JetBrains-style editor on kit parts; `KeyboardSettings.module.css` is deleted for `KeymapPage.module.css`.

- `SchemeBar`: `Select` of built-in / mine schemes (optgroups), gear `IconButton` menu (Duplicate, Rename, Delete, Reset to parent, Import, Export), muted "Based on <parent>". Rename is a `Sheet`, Delete a `ConfirmDialog`, Import a `FileButton` in a `Sheet`, Export downloads `<id>.keymap.json`.
- `KeymapToolbar`: Expand all, Collapse all, Show modified, Show conflicts (count badge), Accept all suggestions (only when a plugin offers some), `SearchField` with Match case / Whole words / Regex, Find by shortcut (`ToolbarToggle` with dot while a chord is searched; `ShortcutRecorder mode="find"` under the lane).
- Kit `Tree` (bordered, virtualized) of folders and commands (`folderTree`); each leaf has `KeyHint variant="caps"` at its end, muted "inherited from <scheme>" only when a scheme that is neither the active one nor the root Omniview decides the row, a modified dot, a conflict status glyph, and a plugin's suggestion with Accept.
- Row context menu: Add / Change shortcut, Remove <chord> per chord, Reset to <parent>, Copy command ID, Show same shortcut; a plugin folder offers Accept suggestions. Enter or double click opens `ShortcutDialog` (`Sheet` + `ShortcutRecorder`, messages: conflict names the owner, system chords, stale binding).
- `ConflictBanner`: up to three linked row names, "N more" link (turns on Show conflicts), one sentence.
- `keymapModel.ts`: rows (`resolveRows` for chords/source), `conflictsOf` (overlapping contexts, at least one row the person's or an action, plus macOS system chords), `nodesOf`, `refusal`.

Deviations
- No "Keep both" / "Remove from <other>" in the shortcut dialog: the keymap model refuses overlapping chords (`collision`), so the dialog names the owner and the person removes it from that row's menu.
- Expand/Collapse use `chevron-down` / `chevron-up` and Find by shortcut `zap`: the kit registry has no better glyphs.
- Kit `TreeNode.spoken` (new, undrawn) carries the spoken words of a row's shortcuts into its accessible name (`Toggle panel, Control J`).
- A focused tree takes unmodified letters for type-ahead, so a chord without a modifier does not run from the tree (`textEntry.test.tsx` clicks away first).
- `ui-next/shell/probes/settings-fixture.tsx` gains `?keymap=demo` (keymap in memory, a scheme of the person on JetBrains) for screenshots.
- `@omniviewdev/kit/tree` (`filterTree`) is flagged by the `no-restricted-imports` rule, as Nav/Shell already are on this base.

Checks: `pnpm vitest run ui-next/plugins/host ui-next/shell/settings ui-next/shell/chords ui-next/shell/core/keymap`, `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json`.
