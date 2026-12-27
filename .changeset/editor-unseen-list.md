---
'@omniviewdev/kit': minor
---

A `CodeEditor` with `suggestions="chosen"` keeps the keys that mark a row for the caret until its list is shown. A press of Down just before could mark a row, and Enter then wrote a value that nobody saw. `CodeEditor.supportsChosenSuggestions` tells a plugin that the running host knows the setting.
