# EX2b · A plugin served by its Vite dev server is a page and an extension source (rule 36)

- Goal: a plugin linked to its source tree (`plugin.dev.link`, the workspace's default managed runtime) works in the new UI with no step beyond starting the workspace: its own pages load from its dev server, and it is an extension source (owner and/or contributor) whose edits mint a new generation, so contributions and the page are swapped in place. Decision A28 (the owner, 2026-11-29): "In dev mode especially there should be no friction."
- Worktree: `~/Repos/omniviewdev/worktrees/ex2b-dev-served`. Branch: `ext/ex2b-dev-served`, rebased onto `origin/main` de889511b (after EX3, #850, and the EX2 squash, #848).
- Plan: "Dev-served design (EX2b)" in `~/Notes/omniview/ex2-review.md` (not in the repo) and the lead's brief. The lead accepted the page design below (watch-built `System.register` bundle through the existing loader) on 2026-11-29, with four conditions; see "Conditions".
- Repos: host only. No SDK tag. A plugin adopts the preset in its `vite.config.ts` (below).

## Log

- 2026-11-29 Go: `extension_dev.go` (fetch, watcher, refresh), `extensionInstall.snapshot`, `readInstallAsset`, `loader.go` fetches before `recordsMu`, `managedDevServers.GetDevServerState`; 12 new tests, each stress-run 30 times under `-race`.
- 2026-11-29 Vite preset: `omniviewExtensionsV1()` applies in serve; `src/extensions/dev.ts` answers `GET /__omniview/extensions/v1` and `GET /__omniview/page/v1/<file>`; 8 tests (`scripts/extensions-dev.test.ts`).
- 2026-11-29 Host TS: `importDevBundle`, `PluginDescriptor.dev`, the `development` load failure; tests in `importBundle`, `pluginStore`, `inventory`.
- 2026-11-29 Docs: `development-workspaces.md`, this file.
- 2026-11-29 Real run (EX2bVerify): the real host in server mode with three dev-linked throwaway plugins and a window in Chromium: a to e, the startup, the native origin, with the defects it found (below). Evidence is under `/tmp/ex2b/` (not in the repo).
- 2026-11-29 Fixes: a page with no first build is a 503 and not a version of its own; a link that has not answered says it has no page; a dev server that is not the preset's is a page the window can try (`errDevNoPreset`); an extension source that does not compile is a failure of the page; one-line build messages; the preset's guards mutated and each survivor tested.

## What it does

1. **The dev server is the plugin's package.** The preset compiles the extension files with the same `prepareExtensions` the build uses (production JSX, see Differences), memoised and invalidated by the files the compile read (and, after a failed compile, by any source of the project). The last good files stand while the source does not compile. It also builds the page as the production build does (the project's own config, `System.register`, watch mode) in an in-process Vite build whose output is captured in memory (nothing is written, `dist` is never touched) and answers `{ page, pageVersion, assets }`. `pageVersion` is a hash of the build's files or of its error, so an edit of the page alone changes the answer.
2. **The host keeps the answer as a snapshot.** `devExtension` is immutable and stands in for `plugins/<id>/assets`, which a link never reads. A load fetches it once, before it takes `recordsMu`, and waits at most 2 s. `watchDevExtension` (one goroutine per load of a link) asks every 750 ms; a changed hash replaces the load by a new `extensionInstall` under a fresh generation and emits `plugin/inventory_changed`; an equal hash changes and announces nothing.
3. **The fence is unchanged.** `readCurrentAsset` checks the generation before and after the read (the seam now takes the install, so a test can land a refresh between the two); `declaredRead` and `addExtensionManifest` read the snapshot. A link that has no snapshot yet publishes no source and no page.
4. **The window loads the page from the dev server** through the same `System.import`: the same shared registry, the same preflight refusal of unshared imports, `clearBundle` on a new generation. `PluginDescriptor.dev` comes from `PluginInfo.devMode`; the address comes from `DevServerManager.GetDevServerState(id).viteURL`, read at each load, and only `http://127.0.0.1:<port>` is imported from.
5. **A failed build is a state.** The page answers 500 `{ error }`, `pageVersion` changes, the window re-imports, and the loader's `DevServerError` is a `development` failure whose message is Vite's (one bounded line with the file and position). The next good build is a new version, a new generation and a load.

## What the dev fetch cannot do (rule 36)

| Property | How | Test |
|---|---|---|
| Only the plugin's own leased loopback dev server is asked | `devLease` is built only by `devExtensionLease` from `GetDevServerState` (own ID, managed, Vite ready, port 1..65535, canonical `DevPath` equal to the record's); the URL is built from the port and a constant path; the transport dials `127.0.0.1` only, with no proxy and no name resolution; a redirect is an answer, refused as any status but 200 | `TestADevFetchReachesOnlyTheLeasedLoopbackServer` (redirect to a second server that counts requests; `dialDevServer` table; status and content type; no port), `TestADevLeaseIsOnlyThePluginsOwnReadyServer` |
| Bounded | 4 MiB answer; 256 KiB manifest and 1 MiB module per file (an oversize file is not kept and reads as too large); 2 s for the load, 5 s for a poll, both on a context | `...HoldsEachFileToItsLimit`, the "answer over the limit" case |
| A slow or dead dev server never blocks a load, a listing or a shutdown | the load gives up after 2 s (a test shortens it); `ListPlugins` and `GetPlugin` read memory only; a poll's context is the load's `life`, which retirement cancels, and nothing waits for the goroutine | `TestASlowDevServerNeverBlocksALoadAListingOrAShutdown` (the held request is seen to be cancelled by `Shutdown`) |
| The watcher cannot leak | it is started only by `replaceExtensionLocked` for an install with a snapshot, exits on `life.Done()`, and stops its ticker; every path that drops an install cancels `life` | `TestTheWatcherEndsWithItsLoad` (unload, quit, stop, disable, reload; the injected ticker's stop is awaited), `TestReadsDuringEditsNeverMixGenerations` (201 loads, 201 stops) |
| A read that spans a refresh returns nothing | unchanged before/after check | `TestAReadThatSpansAnEditReturnsNothing`; `TestReadsDuringEditsNeverMixGenerations` (4 readers, 200 refreshes, `-race`) |
| No lock across network I/O | `devExtensionFor` runs before `recordsMu.Lock`; `pollDevExtension` fetches with no lock and swaps under it | by construction; the slow-server test |

## Resources added (rule 36)

- One goroutine for each running load of a development link (`watchDevExtension`), one `time.Ticker` each; stopped with the load. A link adds no lock: it takes `recordsMu` in `refreshDevExtension` only, after the fetch, in the existing order.
- One package-level `http.Client` (`devExtensionClient`), no keep-alive.
- In the dev server (Node): one Rollup watcher, one chokidar subscription on the server's watcher, one `Map` of the last build's files. `closeBundle` of the dev server stops the watcher; a test starts a server, closes it and requires the process to exit by itself (`dev-server-exit.mts`), which holds only if no handle is left.

## Differences from the plan, and why

1. **The page is a watch-built `System.register` bundle, not native ESM from `/src/entry.ts`.** Native ESM would need shims for `@omniviewdev/kit` and `@omniviewdev/runtime/ui/v1` (the vite-plugin's shims are the old 34 names, checked against `ui/`), a dev stylesheet layer, a preamble and no way to refuse unshared imports before they run. The built bundle meets the loader's own rules by construction. Cost: **no Fast Refresh** (component state is lost on an edit), and a rebuild of the page for each edit.
2. **`prepareExtensions(..., development = false)`.** The plan says `true`. With `true` the views module imports `react/jsx-dev-runtime`, which the role loader refuses by design (`ExtensionView.test.tsx`: "refuses react/jsx-dev-runtime before linking"). The dev answer is what an installed build ships.
3. **A manifest-less project still publishes a page and a generation** (`Extension{Generation}` with no manifest) when its dev server answers: that generation is how its page is loaded again after an edit. The authority skips such a row as a source.
4. **The first fetch waits 2 s, not 30 s,** because the brief says a slow dev server must never block a load. A project that compiles slower is picked up by the first poll; at startup that can load the page twice.
5. **`pageVersion` is an addition to the answer** (`{ page, pageVersion, assets }`): the page build is part of the version.

## Conditions of the lead's acceptance

1. *A UI edit shows with no action; tab and route kept; edit-to-visible time measured in the real host.* Done. Five edits on the final tree: 316, 852, 882, 602 and 404 ms (median 602; load average 15 to 17). Two earlier runs: 948, 430, 425, 454, 431 ms (the harness's rhythm kept the host's poll in phase, so it is not a distribution) and, with a random pause between edits, 625, 235, 297, 491, 680, 520, 227, 797 ms. The page build takes 187 to 556 ms and the rest is the host's 750 ms poll. The window's document (a token and `performance.timeOrigin`), URL and tab are the same after the edits; the page's own state is lost (no Fast Refresh).
2. *A build error is shown in the window and recovers.* Done: a syntax error is shown after 1.06 s with Vite's message and a Retry (`screens/04-syntax-error-in-window.png`), and the fix is back after 0.83 s with nothing restarted. An extension source that does not compile is shown the same way after 1.04 s (`screens/32-extension-compile-error-in-window.png`) and recovers after 0.40 s.
3. *The watch build stops with the dev server.* Done: `StopDevServer` returned in 35 ms and the four processes of that dev server (pnpm, sh, node, esbuild) were gone; a node process killed from outside took its chain with it; after a start again there were eight again. The host's goroutines (pprof, `OMNIVIEW_PPROF_PORT`) held one `watchDevExtension` for each running link: 2, 1 while one link was stopped, 2 again after its start. A dev server whose `vite.config.ts` changed five times restarted itself five times with the same 151 file descriptors and one node process. A stop of the host left no process and no port of the run.
4. *Open item and the plugin's config.* Below.

## The real run (2026-11-29, macOS arm64; load average 10 to 17, 30 to 40 for the compile measurement: other agents share the machine, rule 27)

Run on: the real Go host in server mode (`OMNIVIEW_UI=next task build:server`), a private HOME (its `.zprofile` puts node 26 and pnpm first: the host restores the login PATH, and this machine's has an old node first, on which Vite fails with `crypto.hash is not a function`), private ports (host 34917, pprof 34927, the dev servers 15173 and 15174), Chromium of Playwright 1.64.1 as the window, and three throwaway plugins under `/tmp/ex2b/plugins` linked with `InstallDevPluginFromPath`, which is what `plugin dev link` calls: `ex2b-owner` (a custom page with a counter, a sidebar point from a packed contract package, the shape of the Kubernetes plugin's `ui/vite.config.ts` plus the preset), `ex2b-contrib` (route-less, one view offer for that point) and `ex2b-old` (a bundle that imports `@omniviewdev/base-ui`). All three are `ui`-only: the host asks no backend binary of a plugin with no backend capability (`validateForLoad`). Scripts (`final.mjs`, `exp-*.mjs`, `mutate.mjs`), logs, `timings-b.json` and 32 screenshots are under `/tmp/ex2b/`.

| | Result |
|---|---|
| a | The owner's page is imported from `http://127.0.0.1:<port>/__omniview/page/v1/assets/entry.js` (200, `Access-Control-Allow-Origin` the window's origin) and its hook works (a counter reached 2, the kit's `Text` drawn in the host's theme): one React and one kit. `ex2b-old` is refused before it runs (`This plugin was built for another version of the app. Update it.`; `window.__ex2bOldRan` stayed false). |
| b, c | Conditions 1 and 2. |
| d | The contributor (a second dev plugin), unlinked and linked again with the window open: its group `EX2b tools` went from the owner's sidebar and came back 514 to 600 ms after the link. Its view mounted (`EX2B-CONTRIB-VIEW contrib-v0`). An edit of its `views.tsx` retired the mounted view after 794 ms (the old element detached, `View unavailable`, generation `6TT5ZD` to `ASSRM2`); `ReadExtensionAsset` refused the old generation (422) and served the new one; Retry mounted the new view in 72 ms. An edit of the descriptor (the offer's label) changed the sidebar's row after 789 ms. A mounted view needs Retry because EX2 and EX3 say so (a withdrawn mount runs no new code until Retry or a fresh visit: `ExtensionView`, EX3 step 2). |
| e | `StopDevServer`: the plugin says `The plugin's dev server is not ready.` with a Retry 54 ms after the stop (`screens/22-owner-open-dev-server-stopped.png`); the host answered `ListPlugins` in 1 ms and `GET /` in 0 ms; `StartDevServer` returned in 661 ms and the page was back 55 ms later, in the same document. A killed node process: the page that was loaded stays usable, `GetDevServerState` says `error` with no URL, the host answers in 1 ms, `RestartDevServer` loads it again. No leak (condition 3). A window loaded while the dev server is down says the same sentence. |
| startup | A host that starts with persisted links loads the plugins first and starts their dev servers after (`Initialize`, phase 2), so the first fetch of every such link misses. With a first build of 4 s the window imported the owner's page twice, 287 ms apart (190 and 477 ms), before the fixes below, and once (at 1994 ms) after them. |
| native | The native app's window has the origin `wails://localhost` (`assetserver_darwin.go`), which the preset answers (the unit test, and a request with that `Origin`: `Access-Control-Allow-Origin: wails://localhost`, `Vary: Origin`), also when the project's config says `cors: true` (Vite answers `*` first and the preset's answer replaces it for the window's origin). The development app bundle has `NSAllowsLocalNetworking` (`build/darwin/Info.dev.plist`), and ATS does not apply to an IP address. The native app was not launched. |

Defects found by the run and fixed here, each at its cause:

1. **The page was loaded twice at startup, and a route-less plugin was asked for a page it does not have.** Two causes: the preset answered a page with no first build as a version of its own (`building`), which the first real version replaced; and a link that had not answered had no `hasPage`, which the window reads as "has a page", so it loaded one before any generation. Now the preset answers 503 until the page has a result, the host publishes nothing for a link that has not answered and says `hasPage: false` meanwhile, and a dev server that answers and is not the preset's is `hasPage: true` with an extension error (the window loads the page, and its 404 says `add omniviewExtensionsV1()`). Tests: `a page with no first build yet is no answer` (preset), `TestADevServerThatIsNotThePresetsIsAPageTheWindowCanTry`, `TestAFirstFetchThatMissedIsPickedUpByTheWatcher`, the fetch table.
2. **An extension source that did not compile was in the Vite log only.** It is now a failure of the page: the dev server answers 500 `The extension files failed to build: <the compile's line>` at the page, under a version of its own, so the window loads the page again, shows it, and loads it again after the fix. The dev server now writes the whole sentence (`The page failed to build: ...` or this one) and the loader shows it as it is. Tests: `extension files that do not compile are a failure of the page` (preset), the loader's table.
3. **A build error's message carried the plugin that raised it (`[commonjs]`) and the project's directory** next to the place already appended; it is one line without them (`oneLine`).

Leftovers of this file:

- *The page loading twice at startup:* closed (1). *Extension compile errors only in the Vite log:* the page's failure for a plugin that has a page (2); a route-less contributor has no page, so its error stays in the Vite log. *The stale `HasPage` comment:* corrected (`types/plugin_record.go`). *The preset's own guards mutated:* done (table at the end): six survived, five got a test and one is equivalent.
- *The extension compile on the dev server's event loop:* **measured, not made non-blocking.** A worker thread needs a second entry in the package's `tsup` build (ESM and CJS) and a worker that outlives the compile, which is not simple. On a project of 8 files the dev server did not answer for 547 ms at the first compile and 220 ms after an edit, on one of 203 files 677 and 415 ms (`/tmp/ex2b/compile-block.log`, load average 30 to 40; the time is the TypeScript program of the project and its types, so a real plugin costs more). The host's poll gives up after 5 s and asks again, so a slow compile delays an update and blocks nothing of the host.
- *The earlier flake* (`TestInstallPluginFromPath_EmitsInstallSpanTree`, `installCaptureSpans`): EX2b's watcher does not make it more likely. The race is the helpers' unsynchronised write of the package variable `tracer` (`installCaptureSpans` and `recordLifecycleSpans`) against a goroutine of an earlier test that still reads it (`HealthChecker.checkPlugin` and the crash-recovery backoff call `tracer.Start`); the watcher reads no `tracer`, starts no health goroutine, and a manager made by `newTestManager` starts none either. It did not reproduce in 3 runs of the related tests nor in the whole package under `-race` (twice). The fix is not small: the tracer would become an atomic delegate in `tracing.go` (production code), so it is not made.

## Open items

- **No Fast Refresh.** Component state is lost on an edit; native ESM dev would need kit and runtime/ui/v1 shims (and a layer for dev CSS) first.
- **The Kubernetes plugin's `feature/ui-next` Vite config needs the preset** (read at 50502e3, `ui/vite.config.ts`): add `import { omniviewExtensionsV1 } from '@omniviewdev/vite-plugin';` to the imports and `omniviewExtensionsV1(),` as the last member of `plugins` (the extension branch `ecdf8f1` has it behind `pluginId === 'kubernetes' &&`, which should go); `@omniviewdev/vite-plugin` must be a `ui/` dependency at a version that ships the preset's dev answer (this branch's, not released). Without it the dev server answers 404 and the window says "add omniviewExtensionsV1() to its vite.config".
- **A mounted contributed view that an edit replaced needs Retry** (EX2's rule, measured above). Mounting the new generation by itself is a change of `ExtensionView`, not made here.
- **A tab restored from the session for a link whose dev server has not answered says "This plugin is not installed, or is turned off." for the first seconds of a host start** (the link is hidden until its first answer, `screens/` of the startup run); it loads by itself under the first generation. A pending state in the window would say "loading" instead.
- **A route-less contributor whose dev server is stopped and started again is listed in Home as "Did not load" in a window that stays open** (a stopped link has no `hasPage`, so the window asks it for a page, and the store, which only adds, keeps the failed entry) until the window is reloaded. Found by the run, not fixed.
- A kill of a dev server's process leaves the page that was loaded working and says nothing; the plugin says its dev server is not ready at its next load.
- A link whose dev server never answers is not offered to the window (the host's log says why): a persisted link's dev server is started after the plugin loads and its failure is logged only; the workspace's link reports it as a failed plugin.
- A dev server that is not a Vite server of the preset is asked every 750 ms for ever (one failed request; no log).
- Windows and Linux: the Go side is `GOOS=windows go vet` checked only; the preset's tests ran on macOS.
- **Intermittent failure of two preset tests under heavy load** (caveat under the mutation table): after the fix of a broken file the page may not answer 200 again for 20 s. Not diagnosed; if it is the compile keeping a stale failure, the window would show a stale `The extension files failed to build` until the next edit.

## Not verified

- **The workspace supervisor:** `omniview-dev workspace create ... --start` and `OMNIVIEW_UI=next task dev` were not run (they need an initialised collection with source repositories, link evidence and the pinned pnpm). What ran is the host itself with the link the control plane makes. Its build reuse keys on `OMNIVIEW_UI` and its host is built with `ui_next` (read, not run).
- **The native window, WKWebView, WebKit and Windows** were not launched: Chromium was the only engine, in server mode. The native origin is covered by a request with that `Origin` and by a unit test.
- Real plugins: only the three throwaway plugins ran, none of the Kubernetes plugin's size (the compile measurement used generated components).

## Mutation table (rule 28; a throwaway harness copies the file, changes one string, runs the new Go tests and restores it; nothing of it is committed)

| Guard | Mutant | Failed |
|---|---|---|
| redirect refusal | `CheckRedirect: nil` | `TestADevFetchReachesOnlyTheLeasedLoopbackServer` (redirect) |
| dial only `127.0.0.1` | `host == ""` | the same, "only a loopback address is dialled" (the first version of this test also passed the mutant: it accepted any error, now it requires the guard's own) |
| status 200 only | `if false` | "only JSON with status 200" |
| answer limit | `if false` | "an answer over the limit" |
| each file's limit | `if false` | `TestADevSnapshotHoldsEachFileToItsLimit` |
| lease: ready, canonical `DevPath` | clause dropped | `TestADevLeaseIsOnlyThePluginsOwnReadyServer` (each) |
| refresh: equal content | clause dropped | `TestAnEditOfTheSourceMintsAGenerationAndRetiresTheOldOne` |
| refresh: load still running | clause dropped | `TestAWatcherLeavesALoadThatIsNotTheRunningOneAlone` |
| poll: load still running | block dropped | the same |
| poll bounded by the load's life | `context.Background()` | `TestASlowDevServerNeverBlocksALoadAListingOrAShutdown` (survived the first time: the transport's own 5 s timeout ended the request; that timeout is gone and the test holds the poll wait at one hour through `devPollWait`) |
| watcher exits on retirement | no `return` | slow-server, edit and stress tests |
| a link reads its snapshot, never disk | `if false` | six tests |
| only a link is watched | `if true` | `TestADevLinkPublishesWhatItsDevServerCompiles` |

## Dev tools

- `packages/omniviewdev-vite-plugin/scripts/fixtures/dev-server.ts` starts a project's dev server as the workspace does; `dev-server-exit.mts` is the process the exit test runs.

## Mutation table of the preset (rule 28; `/tmp/ex2b/mutate.mjs` changes one string of `dev.ts` or `vite.ts`, runs `extensions-dev.test.ts` and restores the file; nothing of it is committed)

24 mutants: 18 killed at once, 5 survived and got a test, 1 survived as equivalent.

| Guard | Mutant | Result |
|---|---|---|
| Host rule | any Host header; `allowedHosts` ignored | **survived**: Vite 7.3.7 refuses the Host before the preset's middleware, so the 403 test cannot reach the preset's own rule. `hostAllowed` is exported and tested directly (`the host rule is Vite's own`); both killed |
| `Vary: Origin` | removed | **survived** (Vite's default cors adds it); killed by `a project that lets every origin read its dev server...` (`cors: true`, the Kubernetes plugin's setting) |
| Headers | no `nosniff` | **survived**; an assertion was added; no `Cache-Control` killed |
| Origin list, method | no `wails://localhost`; any origin echoed; any method answers | killed (`only the host's window can read it`) |
| Last good files, invalidation after a failed compile | a failed compile empties them; an edit after it is ignored | killed |
| ... `node_modules` excluded | not excluded | **survived, equivalent**: a recompile of the same failing project gives the same answer; the guard only saves the work |
| Version is the content, build error is a state, no page is a 404, content type of the page, the page build writes nothing | each changed | killed |
| Page-build marker, `closeBundle` stops the page build only for the dev server, the page watcher closed with the server | each removed | killed (the last by the exit test, 150 s) |
| The preset configures builds and not the server (`vite.ts`) | no `command` guard | **survived**; killed by `the preset configures builds and leaves the configuration of a dev server as the project wrote it` |
| Extension failure in the version and on the page; no answer before the first build; the page error keeps its sentence | each removed | killed by the tests added with them |

Caveat: the mutant runs that I made while the Go race run loaded the machine all failed `a failed build of the page is the answer...`, which passed unmutated at the time. Part of the cause was that test and not the mutants: for its edit both the page build and the compile of the extension files fail, a request names the one it finds first (the page's or the extension files'), and under load the compile came first; and the compile of the extension files follows an edit through another watcher than the page build, so right after an edit the page may still be served from the old compile. Both tests that name this (`a failed build of the page is the answer...` and `extension files that do not compile are a failure of the page...`) now wait for the page the way the host's poll does. **They still fail intermittently under artificial load:** with six CPU burners 2 of 10 runs failed `a failed build of the page ...` with `timed out waiting for the page again` (the page did not answer 200 within 20 s after the fix); with four burners, before the last change, 3 of 6 runs failed and then 0 of 8; on the quiet machine 12 of 12 runs passed, and one run of the whole package failed once (62 of 64) before the first change. I did not find the cause: either the page build missed the fix, or the compile of the extension files kept a stale failure; the second would be a defect of the preset (`ExtensionCompile`) and the first of Rollup's watcher. It is open (above). A kill is counted only where a test named for the guard failed, and the six survivors were run again alone.
