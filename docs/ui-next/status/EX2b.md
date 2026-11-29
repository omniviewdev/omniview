# EX2b · A plugin served by its Vite dev server is a page and an extension source (rule 36)

- Goal: a plugin linked to its source tree (`plugin.dev.link`, the workspace's default managed runtime) works in the new UI with no step beyond starting the workspace: its own pages load from its dev server, and it is an extension source (owner and/or contributor) whose edits mint a new generation, so contributions and the page are swapped in place. Decision A28 (the owner, 2026-11-29): "In dev mode especially there should be no friction."
- Worktree: `~/Repos/omniviewdev/worktrees/ex2b-dev-served`. Branch: `ext/ex2b-dev-served`, rebased onto `origin/main` a16ea0c85 (the EX2 squash, #848).
- Plan: "Dev-served design (EX2b)" in `~/Notes/omniview/ex2-review.md` (not in the repo) and the lead's brief. The lead accepted the page design below (watch-built `System.register` bundle through the existing loader) on 2026-11-29, with four conditions; see "Conditions".
- Repos: host only. No SDK tag. A plugin adopts the preset in its `vite.config.ts` (below).

## Log

- 2026-11-29 Go: `extension_dev.go` (fetch, watcher, refresh), `extensionInstall.snapshot`, `readInstallAsset`, `loader.go` fetches before `recordsMu`, `managedDevServers.GetDevServerState`; 12 new tests, each stress-run 30 times under `-race`.
- 2026-11-29 Vite preset: `omniviewExtensionsV1()` applies in serve; `src/extensions/dev.ts` answers `GET /__omniview/extensions/v1` and `GET /__omniview/page/v1/<file>`; 8 tests (`scripts/extensions-dev.test.ts`).
- 2026-11-29 Host TS: `importDevBundle`, `PluginDescriptor.dev`, the `development` load failure; tests in `importBundle`, `pluginStore`, `inventory`.
- 2026-11-29 Docs: `development-workspaces.md`, this file.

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

1. *A UI edit shows with no action; tab and route kept; measure edit-to-visible time in the real host.* The mechanism is built and unit tested (page edit, generation, reload, kept route as for a reloading plugin). **The real-host run and the timing are not done** (below).
2. *A build error is shown in the window and recovers.* Built: the failure state carries Vite's message; recovery is the next good build's generation. Tested in the dev server (500 with the message, new version on the fix) and in the loader (`development` failure with the words). **Not seen in the real window.**
3. *The watch build stops with the dev server.* It is in process (no child to leak); the exit test above.
4. *Open item and the plugin's config.* Below.

## Open items

- **No Fast Refresh.** Component state is lost on an edit; native ESM dev would need kit and runtime/ui/v1 shims (and a layer for dev CSS) first.
- **The Kubernetes plugin's `feature/ui-next` Vite config needs the preset** (read at 50502e3, `ui/vite.config.ts`). Add `import { omniviewExtensionsV1 } from '@omniviewdev/vite-plugin';` to the imports (lines 1-5), and `omniviewExtensionsV1(),` as the last member of the `plugins` array (after `foldCssIntoLayer(pluginId),`, lines 15-19; the extension branch `ecdf8f1` already has it, but behind `pluginId === 'kubernetes' &&`, which should go). `@omniviewdev/vite-plugin` must be a `ui/` dependency (vendored like the kit and the runtime by `hack/vendor-host.sh`). Without it the dev server answers 404 and the window says "add omniviewExtensionsV1() to its vite.config".
- **The extension compile runs on the dev server's event loop,** for the whole TypeScript program of the project (`checkAuthor`). For a large project that is seconds of a blocked dev server after an edit; a worker thread would fix it.
- **A compile error of the extension files is logged by Vite only;** the window keeps the last good contributions and shows nothing (EX4's Problems is the place).
- **A page loaded twice at startup** when the first fetch missed (slow first build): once from the dev server's first bundle, once when the first generation arrives.
- **`PluginInfo.HasPage`'s comment** still says "only for a package that ships an extension manifest"; a dev link also has it when its dev server answers.
- A dev server that is not a Vite server of the preset is asked every 750 ms for ever (one failed request; no log).
- Windows and Linux: the Go side is `GOOS=windows go vet` checked only; the preset's tests ran on macOS.

## Not verified

- **The real host.** I did not run the Go host with a dev-linked fixture, did not load a plugin page from its dev server in a browser, did not edit a file and watch the window, and did not measure edit-to-visible time or a build error in the window. Everything above is by unit and integration tests of the pieces (the Go manager against a stub dev server, a real Vite dev server with the preset, the loader against a faked `fetch`); the seam between them (the Wails binding's `viteURL`, CORS from the window's origin in a browser, `wails://localhost`) is unproven.
- The rule-28 mutation table covers the Go guards only; the preset's guards (Host check, origin list, method, last-good, `failed` invalidation, page-build marker) were not mutated.
- The kit's `verify` and the full root `pnpm test` were not run on the final tree (the `ui-next/plugins` tests, 94 files / 2536 tests, both tsc projects, eslint over `ui-next` and `packages/kit`, and the react-compiler test were). Changed-lines `golangci-lint` (v2.15.0) reports 0 issues.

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
