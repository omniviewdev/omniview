---
"@omniviewdev/runtime": minor
"omniview": minor
---

A plugin's page can ask for a folder: `context.settings.pickFolder(id)` opens the native dialog of its window and adds the chosen folder to a list setting of the plugin that is declared with `AllowFolders`. The page hears what came of it, never the path: `saved` instead of `added` means that the folder is in effect only after a restart, and `busy` that another dialog is open. A browser has no such dialog and answers `unavailable`.

Settings has `Browse…` for every list of files or folders.
