# Status: WS1 plugin icons and identity

- Agent: WS1PluginIcons. Branch `feat/ws1-plugin-icons`, worktree `~/Repos/omniviewdev/worktrees/ws1-plugin-icons`; work saved on `wip/ws1-plugin-icons` (no PR yet).
- Goal: every plugin shows its own brand icon in the rail and on the Plugins page, installed and linked to its source tree; a plugin that failed or is starting again keeps its icon with a badge on it.

## Root cause

1. Manifests declare `icon: SiKubernetes` (a React Icons name of the old shell). The new UI's kit has 76 glyphs and cannot draw it (PL1-26), so it drew the host's `package` glyph.
2. No plugin ships an image: `make package` copies `plugin.yaml` and the UI build's `assets/` only.
3. The host never resolved an icon. `PluginAssetHandler` serves `/_/plugins/<id>/(assets|dist)/...` from the state root, which a development link does not have (its UI is its dev server's; only `plugin.yaml` and `bin/` are under `plugins/<id>`).
4. The rail drew `status-error` in place of the glyph of a plugin that did not load, so the plugin could not be recognised in the state in which it most needed to be.

## What is done

- Host (Go): `icon_url` of `plugin.yaml` is a path inside the package (`assets/icon.svg`; svg, png, webp, jpg, at most 256 KiB, type confirmed by its bytes, no link, no path out of the package). `backend/pkg/plugin/icon.go` reads it from the installed package or, for a link, from its source tree, and `PluginInfo.iconUrl` (ListPlugins, GetPlugin) is the address `/_/plugins/<id>/icon?v=<digest>` that `PluginAssetHandler` serves (immutable cache for the matching version, a CSP sandbox, served while a reload has deleted the record). Bindings regenerated with `task bindings`.
- Kit: `PluginIcon` (image, fallback glyph, tint, status badge cut clear of the art, examples, tests, API report).
- ui-next: `iconUrl` on the plugin store's descriptor and entries (refreshed when only the icon changes), `RailEntry.image/status`, `failedOf` keeps the plugin's icon with an `error` or `progress` badge, `Rail` draws `PluginIcon` (silhouette on the accent fill), the Plugins page `Tile` is `PluginIcon` over the model's `Tile` (image, status from the state), the palette keeps its single fault glyph.
- Tests: Go (`icon_test.go`, `plugin_asset_handler_test.go`), kit (`PluginIcon.test.tsx`), ui-next (rail, store, plugins page, a full-stack rail test in `PluginHost.failedLoad.test.tsx`).

## Not done (resume here)

- Plugin repos (worktrees off origin/main under `~/Repos/omniviewdev/worktrees/ws1-plugin-icons-<plugin>`): add the official mark (`assets/icon.svg`), `icon_url: assets/icon.svg` in `plugin.yaml`, and copy it in `make package` (`cp assets/icon.svg .package/assets/`), for kubernetes, aws, vault, containers; one PR each.
- `docs/plugin-development.md`: document `icon_url` in the `plugin.yaml` block ("a path in the package").
- Probes: `plugins-probe.mjs` reads `data-accent` from `[data-pl-part="row-tile"]` and paints the tile on that element; the kit part paints on its `[data-ov-face]` child and says the hue as `data-ov-tone` (lines about 285-298 and 687-720). Re-point, then run it and the rail probe with `FONT_DELAY_MS=40`.
- Real host run and screenshots in `evidence/ws1-plugin-icons/` (server mode, isolated HOME, installed archive and linked source, error plugin); wkperf numbers.
- Go lint of the diff (rule 31) and the Go tests of `backend/pkg/plugin` without `-short`.
- Adoption outside the scope: Home rows and the palette (one glyph by design), tabs (WS3).
- PR, CI, merge.

## Dev tools

None kept. Scratch: `/tmp/ws1/shot-parts.mjs` (Playwright shot of the kit parts page).

## Log

- 2026-12-08: root cause traced, host resolver and route, kit part, rail and Plugins page wired; unit tests green (kit 50, ui-next 135 files in host and plugins page, Go icon and handler tests).
