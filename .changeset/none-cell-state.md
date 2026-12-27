---
'@omniviewdev/kit': minor
'@omniviewdev/runtime': minor
---

A `none` cell can say that a value is not told, and why: `state: 'unknown'`, `'refused'` (not shared with the plugin) or `'forbidden'` (the person has no access). It is a quiet glyph with its word as the tip, not a warning and not the dash of a value that is not there. A host older than this refuses such a cell and draws the dash, so a plugin that uses it needs this host.

A row of a list that is a link says in its tip all that its state and its value say in theirs, whatever kind of cell they are: the link lies over them. `cellTip` of the kit gives those words.
