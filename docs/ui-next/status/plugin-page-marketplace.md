# Plugins page: marketplace and release details

Goal: finish the Plugins page against the design-lab Plugins page using host inventory and registry data. Workspace: `~/Repos/omniviewdev/worktrees/rich-editor-collection/workspaces/plugin-page-marketplace/omniview`, branch `feature/plugin-page-marketplace-2f95aea5`.

- 2026-12-03: traced the design reference, host bindings, release channel fallback, and the two external repositories. The dedicated workspace contains the host and the Kubernetes plugin; the local cluster answers `kubectl`.

## Backend catalog

- Confirmations select a registry, verification policy, full version, platform and package checksum. The host checks the original install revision under its operation locks and compares the verified digest before staging. Reload and rollback keep the same identity; replacement changes it.
- Release declarations cover all of that release’s published platform packages, not grants or sandbox restrictions. An older release can have unrecorded declarations; that is different from explicitly declaring none.
- Reviews show public ratings and text without reviewer identity. Download totals come from the catalog, not the 30-day stats binding.
- [registry#5](https://github.com/omniviewdev/registry/pull/5) fixes the default endpoint and provides scoped trust, summary catalogs and release data. The host pins exact commit `3cf677906ee99fa422e9666f90a12c5f41c95ed7`, a Go pseudo-version with no local replacement.
- [marketplace#23](https://github.com/omniviewdev/marketplace/pull/23) provides `latest_release_at` for the same release as `latest_version` and publishes manifest declarations for public versions. Unknown dates sort last, not by listing edits or reviews.
- Do not merge the host until both upstream changes land. The pinned SDK resolved in a fresh local Go module cache using the public proxy.

## Verification

- An isolated release-style Chromium host loaded the public catalog with no browser errors. Search, publisher filters, sort, all six tabs, the version chooser and confirmation worked against the real host. The catalog omitted READMEs; the page used its real empty state. The README and changelog rendering paths are covered with published Markdown in the UI tests.
- The reviewed host opened the live public catalog in Chromium, showed 20 versions on the first page and opened a version confirmation. The confirmation was cancelled without installing. Screenshot: `/tmp/ov-plugin-publish-live.25d4oG/`.
- The 50.0 s Chromium Plugins seam passed on the reviewed host. Two windows followed reload, disable, enable, failed enable, a killed process and uninstall. The second window updated without reload. Log: `/tmp/ov-plugin-publish-seam.5cSkiO/seam.log`.
- Two confirmed marketplace installs downloaded public artifacts and reached plugin startup. Both returned `UNSUPPORTED`; the host rolled the transactions back and the page showed failure. No successful public install was verified.
- The Chromium mock probe passed Installed geometry, paint, keyboard and accessibility checks at 1440 × 900 and 1280 × 800. A warm 200-row mount used one page commit. An unselected event changed only its row in one commit, with no detail mutations.
- The live three-package catalog took 304–475 ms from fresh navigation to visible entries and 27–38 ms to switch back with its cache. These are three local samples, not performance thresholds.
- 581 scoped Plugins and Settings UI tests passed. App/test typechecks, generated bindings, and scoped Go tests passed. Signed tests cover in-flight disable, key changes, same-version republication, rollback, reload, and native review conflicts. Unknown release declarations remain nullable through generated JavaScript.

## Independent review

- Registry cache invalidation survives closing Plugins. Refresh updates active release details. The sidebar labels publication without claiming platform eligibility.
- Opening a package makes one recommendation request for up to eight releases. In a local 2,000-release HTTP fixture it took about 1 ms. Versions and Changelog request cancellable pages; an incomplete feature window does not imply stable is the best available choice. Legacy responses without pagination can continue from a full page, and repeated pages stop.
- In the final seeded marketplace API, eight header summaries used 3,351 response bytes versus 37,911 for full releases. Summary keeps platform digests, declarations and pagination without release notes. Older registries may ignore the projection.
- Header fallback keeps both explicit channel pins and host channel follow. Retry appears after a recoverable failure, not after an uncertain or stale selection. Released package actions require a reported checksum.
- Native file/folder picks show the selected package and reject existing IDs under the host lock. Linked Status refreshes real watcher output. Automated tests did not launch the native file dialog.

## Kubernetes evidence

- Built the workspace Kubernetes `0.21.2` process and bundle from source. Chromium opened the real contribution at 1440 × 900, 1280 × 800 and 640 × 800, with no page errors. The More menu remained reachable at 640 px. The earlier session reached the loopback `v1.34.0` cluster in Overview. Screenshots: `/tmp/ov-kubernetes-reviewed.O3bk8d/`.
- The managed workspace launch is blocked by unowned dependency/output paths. An independently owned workspace-bound profile refused the source-built binary without trusted fixed-SDK evidence. No trust check was changed; the verified Kubernetes run used an isolated release profile and the same workspace sources.
- A disposable seeded Fiber endpoint fed unknown, empty and two distinct nonempty declaration lists through the actual registry SDK, Wails and Chromium. Each selected version showed its own declaration list before Cancel. Screenshots: `/tmp/ov-release-wire-browser.7CbXb3/`. This was not a public install.

## Dev tools

- `gh api` read the tagged `shell-page-plugins.js` and `.css` referenced by `mock-plugins-measure.mjs`.
- `omniview-dev workspace inspect plugin-page-marketplace --root ../../.. --json` identified the selected checkouts.
