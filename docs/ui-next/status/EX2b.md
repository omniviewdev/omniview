# EX2b · A plugin served by its Vite dev server is a page and an extension source

PR #859, merge `2d17b9ab7`. What a plugin author does and sees: [author guide, "Build, install and develop"](../slices/extension-api-v1.md#build-install-and-develop) and [`development-workspaces.md`](../../development-workspaces.md#a-linked-plugin-in-the-new-ui-omniview_uinext). Rule 36 stage (a goroutine and a ticker per running link, a dev server's watcher).

A plugin linked to its source tree (`plugin.dev.link`, the workspace's default runtime) has no `plugins/<id>/assets`, so the preset in its `vite.config.ts` (`omniviewExtensionsV1()`, `packages/omniviewdev-vite-plugin/src/extensions/dev.ts`) serves the page and the extension files, and the host keeps the answer as an immutable snapshot (`devExtension`) that stands in for the assets.

## Decisions

- **The page is a watch-built `System.register` bundle through the existing loader, not native ESM from `/src/entry.ts`.** Native ESM needs shims for the kit and `runtime/ui/v1`, a dev stylesheet layer and cannot refuse unshared imports before they run. Cost: no Fast Refresh, and a page rebuild per edit. The page is a development-mode build (`react/jsx-dev-runtime`, which the window's loader serves to every bundle); the **extension files** are compiled with production JSX (`prepareExtensions(…, development = false)`), because the role loader refuses `react/jsx-dev-runtime` by design.
- **A manifest-less project still publishes a page and a generation** when its dev server answers: the generation is how its page is loaded again after an edit; the authority skips such a row as a source.
- **The first fetch waits 2 s** (per plugin, under that plugin's own operations lock, never `recordsMu`), then `watchDevExtension` (one goroutine per running load of an enabled link) asks every 750 ms. A changed `pageVersion` (hash of the build's files or of its error) replaces the load under a fresh generation and emits `plugin/inventory_changed`. A link that is turned off has no snapshot and no watcher.
- **A mounted contributed view that an edit replaced needs Retry** (EX2's rule); mounting the new generation by itself was not built.
- **The cache directory:** the preset sets Vite's `cacheDir` from `OMNIVIEW_VITE_CACHE_DIRECTORY` when the project sets none, because the workspace owns the project's `node_modules` and refuses to find it changed.
- **A save is never missed:** `awaitWriteFinish`, a stat of every file the last build read, and a "written while it ran" rule (`writtenSince`, bounded against a file dated ahead of the clock). The intermittent failures were a startup race (an edit within 1 to 35 ms of the first build produces no watcher event).

## What the dev fetch cannot do

Only the plugin's own leased loopback dev server is asked (`devLease` from `GetDevServerState`: own ID, managed, Vite ready, canonical `DevPath`; dials `127.0.0.1` only, no proxy, a redirect is refused); the answer is at most 4 MiB, a manifest 256 KiB and a module 1 MiB; a slow or dead dev server delays that plugin's load by 2 s and never blocks a listing or shutdown; the watcher ends with its load; a read that spans a refresh returns nothing; no lock is held across network I/O. Tests: `TestADevFetchReachesOnlyTheLeasedLoopbackServer`, `TestADevLeaseIsOnlyThePluginsOwnReadyServer`, `TestASlowDevServerNeverBlocksALoadAListingOrAShutdown`, `TestTheWatcherEndsWithItsLoad`, `TestReadsDuringEditsNeverMixGenerations`, `TestAReadThatSpansAnEditReturnsNothing` (`backend/pkg/plugin/extension_dev_test.go`) and the preset's `extensions-dev.test.ts`.

## Measured (macOS arm64, Chromium, server mode, load average 15 to 17)

An edit is visible in 316 to 882 ms (median 602; the page build is 187 to 556 ms and the rest is the 750 ms poll), with the document, URL and tab unchanged and component state lost. A syntax error shows after about 1 s with Vite's message and recovers in under a second; an extension source that does not compile shows the same way; `StopDevServer` returned in 35 ms with the four processes of that dev server gone.

## Limits

- No Fast Refresh.
- A kill of a dev server's process leaves the loaded page working and says nothing until the plugin's next load.
- A link whose dev server never answers is not offered to the window (the host's log says why).
- A dev server that is not the preset's is asked every 750 ms for ever (one failed request, no log).
- A plugin that does not list the preset gets a 404 from its dev server and the window says so.
- Only throwaway plugins ran; none of the Kubernetes plugin's size (the compile measurement used generated components).

## Not verified

The native window, WKWebView, WebKit and Windows (Chromium only; the native origin is covered by a request with that `Origin` and a unit test); Linux (the Go side is `GOOS=windows go vet` only).
