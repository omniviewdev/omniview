# Status: WS1 plugin icons and identity

- Agent: WS1PluginIcons. Branch `feat/ws1-plugin-icons`, worktree `~/Repos/omniviewdev/worktrees/ws1-plugin-icons`; host PR open from `feat/ws1-plugin-icons`.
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

## Not done

- Plugin repos (one PR each, off origin/main): the official mark (`assets/icon.svg`), `icon_url: assets/icon.svg` in `plugin.yaml`, and the copy into the package, for kubernetes, aws, vault, containers (WS1PluginRepos). Until they merge, a plugin without `icon_url` keeps its glyph.
- Adoption outside the scope: Home rows and the palette (one glyph by design), tabs (WS3).

## Checks

- `pnpm test ui-next`: 494 files, 13246 tests pass. `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json` and the kit's `typecheck`: clean.
- Go lint of the diff (golangci-lint v2.15.0, the recipe of `status/N24-L2.md`): 0 issues.
- `rail-probe.mjs` (FONT_DELAY_MS=40, WebKit and Chromium, 1440 x 900 and 1280 x 800): no failures.
- `plugins-probe.mjs` (FONT_DELAY_MS=40, same matrix): every section passes except `perf.mount` (3 commits where the probe wants one: mount, nested-update, update). The same three failures occur on an unmodified origin/main (Chromium, 1440 x 900), so they are not from this change. The probe now reads the tile's hue from `data-ov-tone` on the `PluginIcon` root and its paint from the `[data-ov-face]` child.

## Real host

Server build with the release channel (`OMNIVIEW_UI=next task build:server RELEASE=true`; the dev channel refuses to start without a workspace), `HOME=/tmp/ws1/home`, port 34299, plugins installed and linked through the real `ServiceWrapper` bindings: real packages of vault and aws (each with `assets/icon.svg`, built with the plugin repos' packaging), a dev link of a vault source tree, and a dev link that fails to start. Screenshots: `evidence/ws1-plugin-icons/`.

- `/_/plugins/<id>/icon?v=<digest>` answers 200, `image/svg+xml`, `Cache-Control: private, max-age=31536000, immutable`, `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; sandbox`.
- The installed plugin, the dev link (icon read from its source tree) and the plugin that did not start all draw their own icon in the rail and on the Plugins page; the failed ones carry the error badge on it. A plugin with no image (the built-in Grafana) draws its glyph.
- Seen, not from this change: a backend-only plugin (vault) is shown as "Did not load" by the new UI, and its `assets/entry.js` request answers 400.

Render cost (Chromium CDP `Performance.getMetrics`, median of 7 loads of the Plugins page with 5 plugins and the rail, machine load average 37, so the absolute numbers are loose): with the icons, TaskDuration 0.150 s, ScriptDuration 0.102 s, LayoutDuration 4.4 ms, RecalcStyleDuration 6.3 ms, 5 layouts, 12 style recalcs, 581 nodes; with every icon request aborted (the glyph path), 0.155 s, 0.108 s, 4.7 ms, 6.9 ms, 6, 14, 602. Images add no layout or style work. The native WKWebView recorder (`task build:wkperf`, which needs a named native workspace and its app bundle) was not run.

## Dev tools

None kept. Scratch: `/tmp/ws1/shot-parts.mjs` (Playwright shot of the kit parts page).

## Log

- 2026-12-08: root cause traced, host resolver and route, kit part, rail and Plugins page wired; unit tests green (kit 50, ui-next 135 files in host and plugins page, Go icon and handler tests).
- 2026-12-08: probes re-pointed and green (except `perf.mount`, red on origin/main too), full ui-next tests, typecheck, Go lint, real host run with screenshots, `docs/plugin-development.md` documents `icon_url`.
