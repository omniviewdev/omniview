# T6-renderer: the renderer the person chose (#697 step 4)

Worktree: `~/omniview/wt/t697-renderer`. Branch: `feat/terminal-renderer-setting` (from `origin/main` `47ced9efc`). Builds on #698 item 15 (#717: the WebGL addon made ONCE for a terminal, a failure counter, a sticky DOM fall back) and the setting `gpuAcceleration` (`auto|on|off`, declared and read since #807).

## What it does

`gpuAcceleration` reaches the emulator, at once, with no new emulator (`Engine.setGpuPolicy`, `EngineOptions.gpu`), hidden or shown, once for each change and for no other setting (`screen.ts`).

- `auto` (the default): as it was. The GPU's renderer while the terminal is shown; the addon is made once and kept while it is hidden (in `@xterm/addon-webgl` 0.19.0 `dispose()` does not release the GL context and WebKit allows 16 live ones in a page); a lost context lets go of the addon and counts a failure; an addon that cannot be made counts one too; after TWO the terminal stays on the DOM's renderer for its life (sticky).
- `on`: the GPU's renderer WITHOUT the sticky fall back. A failure is tried again at the next showing, every time. Turning it on starts the count over and, when the terminal is shown, makes the addon at once.
- `off`: the kill switch. No addon is made for the life of the terminal, and the one a terminal has is let go of at once (`addon.dispose()`: its canvas leaves the page and the DOM's renderer draws the same screen). The setting wins over a showing that was asked for before it: a chunk that arrives after the switch is not used.
- `Engine.rendererState()` says what the emulator draws with, the failures it counted, and whether the fall back is sticky: the failure counter is a number a test and a probe read, not a guess.

Decision, the context a kill switch cannot free (SUPERSEDED by the 6.1 beta line: see "Update, #698 item 16" at the end): `dispose()` does not release the GL context in 0.19.0, so turning the GPU off while it is drawing leaves ONE lost-for-use context (its canvas is gone) until the page goes, and turning it back on makes a new one. Bounded by what the person does; the probe counts it: off, on, off, on makes one context for each turn on. The fix is the addon's (#6069 in the 6.1 beta line, `status/T698-paste.md` item 16), not this slice's.

## Tests, first and seen red, and the emulator of each

- Red commit `1d5a431cb` (tests only). On the code of `origin/main` the four screen tests fail by assertion (the emulator is not made in the setting, never told, `gpuPolicies` does not exist) and the engine suite fails to load (`setGpuPolicy`, `rendererState`).
- **Real xterm (jsdom) with the addon MOCKED** (`xtermEngine.test.ts` "the renderer the person chose, on a real emulator"): the mock is the existing one of #717 (it counts what is made, disposed and lost; the real addon needs a GL context, which jsdom has not). The state and counters; sticky after two with auto; no addon made when made off (40 showings); the addon let go of when turned off while drawing, and none made in 40 more showings; the addon made when turned back to auto while shown, and at the next showing when it was hidden; on after a sticky fall back (count starts over, one at once, a retry at each showing, never sticky); one addon for a terminal with on; a showing that was over before the chunk came, with the setting off meanwhile, makes none.
- **Fake engine**: `screen.test.ts` "the renderer setting": made in the setting, told once for each change shown or hidden, not for another setting or the same one again, and a change that came while the emulator was being made.
- **Real xterm and the REAL WebGL addon in WebKit and Chromium** at 1440x900 and 1280x800: the probe `terminal-renderer.mjs` (below). Both engines have WebGL here (headless, software), so nothing is skipped: the sections would say GAP where an engine has none.

## The probe (`terminal-renderer-probe.mjs`; 5 assertions in each engine and viewport, 20 in all)

The page is NOT given `?renderer=dom`, so a shown terminal asks for the GPU's renderer as in the product. A wrapper of `getContext` (installed before the page's scripts) keeps every canvas that asked for a WebGL context: `made` is how many contexts were ever asked for, `live` how many of those canvases are still in the page. The rows are text under the DOM's renderer and empty under the GPU's.

- `renderer.off`: off from the start, ten hidings and showings: 0 contexts, the rows are text.
- `renderer.kill`: auto: 1 context and 1 canvas, the rows are not text (the GPU draws); turned off while open: 0 canvases at once, the rows are text, ten hidings and showings make no context.
- `renderer.back`: turned back to auto while shown: 1 canvas again (the second context made in all), ten more showings make none.
- `renderer.sticky`: the page loses the GPU's context twice (the browser's own `WEBGL_lose_context`, as a driver reset does): after the first the next showing makes a new one (1 canvas), after the second eight hidings and showings make no third; the DOM draws, no canvas.
- `renderer.on`: turned to on after that: one context at once, and three more losses each followed by a showing make exactly three more contexts: tried again at every showing, never sticky.

## The controls, run whole

`ui-next/shell/probes/terminal-renderer-controls.sh` (from the repository root; `FIXTURE_DIST=<a build>` reuses a build; it restores every file it plants in): each control clean first (must pass), then planted (must fail, and a planted fault that does not compile is WRONG); the probe's also with the assertion dropped (NOT DETECTED), in both engines.

- probe: a context made with the GPU off, a kill switch that is never heard, a context for each showing, a third context after two were lost.
- source: the kill switch ignored, the kill switch that keeps the addon, auto that is not sticky, on that is sticky, on that keeps the count, a change of policy that is not applied, a showing that is over still made, a lost context not counted, the renderer not told when it changes, the emulator not made in the setting.

CI: `terminal-renderer` (probe) and `terminal-controls-renderer` (its controls) are units in `scripts/ci/probe-units/terminal.mjs` with ESTIMATED seconds (150 each), and are in the manifest (kept sorted); `node scripts/ci/probe-shards.mjs check` is ok.

## Commands and results

On the final tree, rebased onto `origin/main` `615d17f67` (commits red tests, implementation, the probe's back check, then this file's):

| Check | Result |
|---|---|
| tsc app, test, kit | exit 0, 0, 0 (after `task packages`; the shim and `dist/.gitkeep` restored, never committed) |
| `pnpm lint` | exit 0 (0 errors, 8 warnings that were there before) |
| `vitest run ui-next/shell/panel ui-next/plugins/host/PluginHost.terminal.test.tsx` | 95 files, 4073 tests, all passed |
| probe `renderer` (WebKit and Chromium, 1440x900 and 1280x800) | PASS, 20 assertions |
| probes that share files: `copy`, `panes` | PASS (44, 96) |
| `terminal-renderer-controls.sh` WHOLE | exit 0, every control seen: 4 probe controls in both engines and 10 source controls. Its first whole run found one weak probe control (a planted context shifted the count another check compared with), fixed and rerun whole |
| `pnpm run build`, `node --test scripts/ui-flavour.test.mjs` | exit 0, 7 of 7 |
| `task local:seam -- terminal-core,terminal-find` (`SEAM_SHELL=/bin/bash`) | exit 0 |
| `node scripts/ci/probe-shards.mjs check` | ok (116 units, 63 control units, 517 controls); the manifest is sorted |


## Not verified

- A real GPU: the engines here draw WebGL in software. A real context loss under memory pressure, and WebKit's 16-context cap in a page with many terminals, are not exercised (the probe loses contexts with `WEBGL_lose_context`).
- The native window (Wails) and a Mac's Metal: only the probe's fixture.
- The kill switch leaves one unreleased context per turn (above). Gone on the 6.1 beta line: see the update below.

## Update, #698 item 16 (the 6.1 beta line, `status/T8-xterm61.md`)

The known limit "dispose does not release the GL context" is gone. `@xterm/addon-webgl` `0.20.0-beta.333` calls `WEBGL_lose_context.loseContext()` when the addon is disposed (#6069; 1 match in its built `lib/addon-webgl.mjs`, 0 in 0.19.0). The probe `renderer` now counts the contexts the browser still holds (`isContextLost()` is false), `unreleased`, in WebKit and Chromium at both viewports: auto holds 1; after the kill switch 0; after off and on, twice more, 0 after each off and 1 after each on, and each turn on makes exactly one context (assertion `renderer.kill`, 20 assertions in all, unchanged in number). The control `renderer-no-release` (a page with no `WEBGL_lose_context` to give: what 0.19.0 did) is seen by `renderer.kill` and by no other assertion, and passes undetected with that assertion dropped.

What did not change: the addon is still made ONCE for a terminal and kept while the panel is hidden (#717), because a showing must not make a context; the kill switch still lets go of it at once. Only the cost of the kill switch changed: it no longer leaves a context behind.
