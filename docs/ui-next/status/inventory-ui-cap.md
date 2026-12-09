# inventory-ui-cap · A plugin with a page and a backend stays in the window's inventory

Worktree `~/Repos/omniviewdev/worktrees/inventory-ui-cap`, branch `fix/inventory-ui-capability`, from `origin/main` `d2b4fddfd`.

## What the owner saw

The Kubernetes plugin's UI disappeared on `main` after #1027 (CRR1): the window said "No Plugins" and drew no rail.

## Root cause

#1027 made `withoutInterface` (`ui-next/plugins/host/inventory.ts`) drop a plugin whose capabilities list lacks `ui`, so that a backend-only plugin (Vault: `credential`) is not shown as a failed load. It read `PluginInfo.capabilities`, which is `PluginRecord.Capabilities` (`backend/pkg/plugin/types/plugin_record.go`): what the plugin's process detected (`DetectCapabilities`: credential, exec, log.v2, metric, networker, resource, settings), and never `ui`. Every plugin with a backend therefore lost its entry, with or without a page. #1027's test gave the fixture `capabilities: ['ui', ...]`, a list the host never sends.

The manifest's declared list is `PluginInfo.metadata.capabilities` (`PluginMeta.capabilities`, the one `HasUICapabilities` reads); the wire carries both (checked with a scratch Go test over `ToInfo()` JSON: `"metadata":{...,"capabilities":["ui","resource"]}` and `"capabilities":["resource"]`).

## What changes

- `inventory.ts`: `InstalledPlugin.metadata.capabilities` is read; `withoutInterface` uses it (non-empty list without `ui`; an empty or absent list loads as before). Doc comments say which list is which.
- `inventory.test.ts`: the backend-only test lists the capabilities in the manifest; a new test holds a plugin with `ui` plus the seven detected capabilities in the inventory, with the manifest's list and detected list as the host sends them.

## What ran

- Red first: both tests fail on `main`'s `inventory.ts` (2 failed), pass with the fix.
- `vitest run ui-next/plugins ui-next/shell/credentials-page ui-next/shell/plugins-page`: 180 files, 4,671 tests pass.
- `task check:ui-typecheck`, `eslint` on both touched files, `pnpm lint:ui-policy`, the kit's `verify`: exit 0 (the kit's vocabulary guard turned the first draft of the test red for naming a real plugin; renamed).

- Real host: `OMNIVIEW_UI=next task build:server`, `bin/Omniview-server` started by `scripts/ui-next-pods/host.sh start` on a throwaway HOME with the installed Kubernetes plugin (0.21.1) in the channel's plugin directory (the plugin ran: `Starting` to `Running`), WebKit 1440-wide window. Result: the rail shows the plugin's mark and Home lists "Kubernetes" under "Plugins you can open"; before the fix the window had no entry for it. Its page then says "This plugin was built for another version of the app. Update it.": the 0.21.1 release is the marketplace build made against the old host's shared packages (CLAUDE.md, "UI"), which is the plugin's release and not this change.

## Not verified / found, not changed

- `ui-next/plugins/host/extensionWindow.ts` (`absentOf`, line 13) has the same reading: `row.capabilities.includes('ui')` on the detected list, which never holds `ui`, so the Extensions and Plugins pages are never told that an installed plugin with a page is not running. Older than #1027 (EX5b, #865); left alone here, its tests assert the same fixture shape.

- A page of the Kubernetes plugin built for the new host (its `feature/ui-next` branch) was not run: the installed release is the old build.

## Dev tools

`scripts/ui-next-pods/host.sh` (host on a throwaway profile), a one-off Go test over `PluginRecord.ToInfo()` JSON (deleted), and the headless WebKit tab of the browser tool.
