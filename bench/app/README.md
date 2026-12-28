# Plugin archive smoke

## Production plugin archive acceptance

Run the production frontend against an extracted release archive, without
rebuilding or linking the plugin:

```bash
node bench/app/archive-smoke.mjs --directory /absolute/path/extracted-plugin

# Optionally save the interaction:
node bench/app/archive-smoke.mjs --directory /absolute/path/extracted-plugin --screenshot /tmp/connections.png
```

The harness runs the new UI only. A package's `contract.json` says which UI it was
built for: a `host/` surface means the new one. The old shell of host `main` does
not export what old-UI plugins import, so when the caller's `host-ref` is `main`
the workflow tries such a package on `v0.36.0`, with that checkout's harness.

The directory must be the whole extracted archive.
Verify the archive's SHA-256 before extraction. Install the frozen host
dependencies, build providers → kit → runtime → Vite plugin, and install the pinned
Playwright Chromium first. The harness removes its temporary build and
closes its browser and HTTP server on success or failure.

This gate uses the production React renderer, host shared-module registry,
SystemJS loader, and packaged Kubernetes frontend bytes. It checks the homepage,
the empty-kubeconfig plugin route, and cluster search: it opens Kubernetes
from Home, visits All connections, and applies and removes a region filter. Every shipped
System.register module, including lazy routes, has its named external imports
checked against the actual host namespaces of the plugin's own page registry. A missing export, route failure,
uncaught exception, or console error fails acceptance.

The Wails backend is a deterministic in-page fixture. This is not proof of native
WKWebView behavior, real Kubernetes/backend lifecycle, archive installation, or
every lazy screen's behavior. Add workload-specific tests when changing resource views or connections.

`.github/workflows/plugin-archive-smoke.yml` is a reusable workflow only. Plugin
release callers must supply `archive-artifact`, naming an artifact from the same
workflow run containing `kubernetes-linux_amd64.tar.gz` and
`checksums_sha256.txt`. The existing packager builds once and generates the
checksum manifest beside its archives. The smoke verifies that manifest before
extraction; marketplace publication verifies it again before uploading the same
archives. GitHub artifact transport binds both consumers to the producer's
same-run output. No published-plugin download or maintained archive digest is a
fallback.

The workflow checks out host `main` by default and records its resolved commit.
It builds providers → kit → runtime → Vite plugin without stamping a separate package
cohort, then runs the archive export/browser checks and installed-plugin chunk
retirement test. Merge this reusable workflow into host `main` before merging a
plugin release caller.

### Release publication order

Stable publication starts only from a pushed `v*` tag, which supplies the npm
version. The selected commit must be an ancestor of `origin/main`. Existing
platform builds and Homebrew checks complete before npm publication; desktop
publication waits for npm. Nightly retains its scheduled and manual triggers,
but runs only from `main`, with the same platform/Homebrew → npm → rolling
desktop order.

There is no npm-only bootstrap dispatch, bootstrap publication branch, or
published-plugin smoke prerequisite for host publication. Published package versions, plugin archives, and release tags remain immutable.
Before desktop publication, verify that compatible plugins are approved for the
new host version and that old hosts cannot acquire incompatible releases.

### Upgrade-state regression

Plugin bundles use stable chunk names such as `entry2.js`. Clearing only the
SystemJS entry leaves child modules alive; loading new code can then read old
minified exports and fail with an undefined function. `ui-next/plugins/loader/importBundle.test.ts`
executes two real SystemJS generations with changed child exports and checks that
another plugin's registry entries survive retirement.

The asset handler also sends `Cache-Control: no-store` for every plugin asset,
not only `entry.js`. `backend/pkg/plugin/plugin_asset_handler_test.go` checks updated bytes and cache
policy for entry modules, child chunks, lazy chunks, and stylesheets.

These are confirmed invalidation defects, not proof of the exact reported
`Is()/ls` incident. Deleting `~/.omniview` fixed that incident but removed the
failing profile. Do not recommend deleting a profile as routine recovery: retain
a private copy first, record the host/plugin versions and stack, and compare
installed asset hashes with the release archive. Do not upload kubeconfigs,
credentials, or the full profile.

