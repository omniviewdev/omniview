---
"@omniviewdev/kit": minor
---

Trace, debug and fatal are first-class severity levels, each with a glyph, a word and a colour of its own, in the log view and wherever the kit draws a severity.

- New: `SEVERITY_PRESENTATION` (the glyph, word, status role, ink and fill of each step of the severity scale), `SEVERITY_RANK` (trace 1 to fatal 6, the SDK's ranks), `formatSeverity` and the type `SeverityPresentation`. `Badge` takes `severity` (`Badge severity="fatal" label="findings" count={3}`): the step's own glyph and tint, trace with no container, fatal the one solid fill, and a name that says the word first (`Fatal findings: 3`). It excludes `icon`, `tone`, `status` and `range`.
- Breaking: the log view tells six levels apart. `LogLevel` gains `fatal` (it is `LogFeedLevel`): a feed's `fatal` is no longer read as `error`, `detectLevel` reads `fatal`, `panic` and `critical` as `fatal`, and a log row, a copied line and an export row (`LogViewRow.level`) say `fatal` where they said `error`. A row draws `trace` with `activity`, `debug` with `bug` and `fatal` with `octagon-x`, each in its own ink; a fatal row also has a bold word, a 4 px edge and the error tint across it.
- Breaking: the level choice is All, Debug+, Info+, Warn+ and Error+. The choice that was `Error` is `Error+` (it keeps fatal), and `Debug+` is new.
- `ProblemList` and the finding cell of `CellView` draw their three levels (`error`, `warning`, `info`) from the same vocabulary. `ProblemList` says `Info` to assistive technology where it said `Information`. Neither has trace, debug or fatal: a fatal failure is passed as `error`.
- The theme audit gains advisory pairs for the new paints (the debug glyph and the solid fatal fill on a plain surface, and the quiet steps against the status inks). They report in the theme editor and refuse no theme.
