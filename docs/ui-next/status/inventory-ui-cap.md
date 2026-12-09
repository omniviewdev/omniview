# inventory-ui-cap · Superseded by #1037

Worktree `~/Repos/omniviewdev/worktrees/inventory-ui-cap`, branch `fix/inventory-ui-capability`.

The rail lost every plugin that has a backend after #1027: `withoutInterface` (`ui-next/plugins/host/inventory.ts`) and `absentOf` (`ui-next/plugins/host/extensionWindow.ts`) read `PluginInfo.capabilities`, the set the plugin's process detected, which never holds `ui`, instead of `metadata.capabilities`, the manifest's list. This branch found the cause and fixed both functions (red tests first); #1037 landed the same fix on `main` first, with a fuller test set (`declaredCapabilities`, the real host's entries in every state of the backend). The merge took `main`'s four files whole, so this branch holds nothing of its own but this note.

## What ran

- Real host: `OMNIVIEW_UI=next task build:server` and `scripts/ui-next-pods/host.sh start` on a throwaway HOME with the installed Kubernetes plugin 0.21.1 (it ran) and the fix: the rail shows the plugin and Home lists it. Its page then said "This plugin was built for another version of the app": that release is built against the old host's shared packages.
- Wire shape, by a scratch Go test over `PluginRecord.ToInfo()` JSON: `metadata.capabilities` is `["ui","resource"]` and `capabilities` is `["resource"]`.

## Dev tools

`scripts/ui-next-pods/host.sh`, a one-off Go test over `ToInfo()` JSON (deleted), the browser tool's headless WebKit tab.
