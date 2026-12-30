# Settings M1: keymap schemes (Go)

Built-in schemes `omniview` (root, was `defaults.json`), `macos`, `vscode`, `jetbrains` in `internal/keymap/schemes/*.json`. A child holds only deltas: a command it binds replaces all of the parent's rows for it; `unbound` leaves a command without chords. The root adds `folders` (command id prefix to folder title).

`keymap.bindings` is document v2 (`active`, `schemes[]` of `{id,title,parent,bindings:[{command,chords,contexts?}],actions?}`). `MigrateKeymapValues` (registered in `main.go` Migrations) turns v1 into scheme `custom` (parent `omniview`), active when non-empty. The commit validator accepts v2 only.

Go API: `keymap.Rows/Titles/Folders(schemeID)`, `keymap.ParseSelection(doc)` (reads v1 and v2) and `keymap.NewSelection`. `keymap.Menu` is unchanged; the menu callback now takes `keymap.Selection`.

Open for M2: `ui-next/shell/core/keymap/defaults.ts` imports `schemes/omniview.json`; `document.ts` still reads v1 only, so until M2 lands the window does not read a v2 document.

## Backend catalog (WIRE): SDK reservations

`plugin-sdk/pkg/action/chord.go` `reservedHostChord` does not hold these scheme chords yet (pinned by `pendingSDKReservation` in `internal/keymap/keymap_test.go`; remove an entry once the SDK reserves it): `Alt+ArrowLeft`, `Alt+ArrowRight`, `Control+Alt+S`, `Control+ArrowLeft`, `Control+ArrowRight`, `Control+PageDown`, `Control+PageUp`, `Mod+Shift+A`, `Mod+Shift+F12`, `Mod+Shift+P`, `Mod+T`.

## Release notes

The v1 to v2 migration of `keymap.bindings` is one way: a build before schemes cannot read a v2 document. Go refuses a menu accelerator that another command's row of the same scheme also uses. A user entry's `contexts` limit where its chord replaces the menu's.
