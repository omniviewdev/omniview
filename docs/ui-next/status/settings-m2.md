# Settings M2: keymap scheme model (TS)

The window reads and writes the v2 `keymap.bindings` document (`active`, `schemes[]` of `{id,title,parent,bindings:[{command,chords,contexts?}],actions}`) that M1's Go validator requires. No visual change: the existing Keyboard page works on v2 until M3 rewrites it.

- `ui-next/shell/core/keymap/schemes.ts`: the four built-in scheme files imported (Go's `rows`/`titles`/`folders` mirrored), `resolveSchemes` (chain, nearest scheme decides a command, empty chords = unbound, accepted actions union nearest-first), `resolveRows` (rows with `source`/`sourceTitle`/`customized`/`unbound`), `schemeList`, `chordsOfRows`.
- `document.ts`: v2 types and `decodeDocument` (refuses another version, missing parent/active, cycles; drops damaged or duplicated entries), pure edits: `withChords`/`withCommand`/`withoutCommand`/`withoutChoices`/`withAction`/`withoutAction`, `withActive`, `duplicateScheme`, `renameScheme`, `deleteScheme` (children keep what it gave), `exportScheme`/`importScheme`, `deriveOnEdit` (editing a built-in scheme makes `<title> copy`, active).
- `folders.ts` (`folderTree`: longest-prefix folders, `Other`, `Plugins > plugin > category`), `systemChords.ts` (`systemChords`, `systemConflict`, macOS reserved chords).
- `keymap.ts`: `commands` input is `Map<command, {chords, contexts?}>` (several chords, explicit contexts). `defaults.ts` now reads the root scheme through `schemes.ts`.
- `chords/bindings.ts`: derive uses the active chain (base scheme rows as defaults); new `setChords`, `setScheme`, `duplicateScheme`, `renameScheme`, `deleteScheme`, `importScheme`, `exportScheme`; `snapshot` gains `document` and `base`; `resetCommand` restores what the parent scheme gives; `resetAll` clears the active scheme's own choices and actions.
- Test support: `chords/testing.ts` `memoryHost` speaks v2; `customDocument(...)` builds the scheme the Go migration makes from v1 entries.

## Deviations
- Accepting or changing a plugin action chord while a built-in scheme is active also creates the copy scheme (same rule as commands).
- `withoutAction` removes the identity from every user scheme of the chain, otherwise an ancestor would give it back.
- No screenshots: the page has no visual change and the browser build has no host to read settings from.
