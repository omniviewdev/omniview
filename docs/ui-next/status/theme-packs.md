# Theme packs: first distributable archive

Goal: install, select, restart, update and uninstall a declarative theme in ui-next without a plugin process or bundle. A rejected update leaves the current theme installed and selected.

Host worktree: `~/Repos/omniviewdev/worktrees/theme-packs-plan` (`wip/theme-packs-plan`). SDK, registry CLI and marketplace worktrees: sibling `theme-packs-plugin-sdk`, `theme-packs-registry-cli` and `theme-packs-marketplace` (`wip/theme-packs-milestone`).

2026-12-11: Started implementation. Feature boundary and acceptance plan: [theme packs](../theme-packs-plan.md).

2026-12-11: Packaged Arctic 1.0.0 and 1.1.0 with the registry CLI. Each archive contained exactly `plugin.yaml` and `themes/arctic.theme.json`; all six target keys had identical SHA-256 per release. Both versions passed local marketplace submission, worker validation, approval and signing. The worker rejected a third submission with an invalid accent.

2026-12-11: Built the ui-next server with `production,server,ui_next`. Chromium installed the signed marketplace releases. WebKit installed the same releases locally. Both selected Arctic Night through the real Settings sheet, retained selection across a host process restart, repainted after a same-ID update, kept 1.1.0 after a rejected update, and fell back after uninstall without erasing the preference. No production release or native desktop visual check.

## M2: reusable theme families

The [original requirements ledger](theme-packs-requirements.md) records M1 evidence and the remaining T0–T7 exit criteria. M2 covers author schema, palette references, bounded sibling inheritance and derived tints on the existing role vocabulary. Packaging, the Wails variant shape and stable theme IDs stay unchanged.

## M3: versioned token vocabulary

Contract 3 adds dedicated focus, terminal, status, data, graph and diff roles. Contract 2 palettes upgrade automatically. Fjord 1.1 demonstrates independent ANSI red in a real terminal. [Verification and remaining requirements](theme-packs-requirements.md#m3-verification).

## M4: plugin status refinements

The [Signal pack](../../../ui-next/plugins/fixture/status-pack) changes status inks without changing their glyphs. Chromium and WebKit verified theme overrides and scheme defaults in an installed plugin. [Verification, Kubernetes pin, and outstanding seam check](theme-packs-requirements.md#m4-verification).

## M5: graph and chart roles

Signal 1.1 gives graph structure and chart series their own colors. Chromium and WebKit verified the installed theme on the shipped graph and chart stories. [Verification and remaining requirements](theme-packs-requirements.md#m5-verification).

## M6: T1 complete

All nine built-ins now have a contrast audit and a CI regression gate. Known failures remain visible in the raw report. [T1 acceptance evidence](theme-packs-requirements.md#m6-verification-and-t1-closure) · [Tracked contrast deficits](contrast-baseline.md).

## M7: compiler and runtime catalog

Arctic, Fjord and Signal 1.2 target strict plugin admission. Earlier signed archives remain historical M1 evidence; they are not examples of passing the new accessibility gate. See the [T2 requirements ledger](theme-packs-requirements.md).

## M8: SDK and backend theme packs

T3 covers the manifest contract, process-free lifecycle, original-family binding, change events and selected-theme cache. Applying that cache before React paints is a separate T4.5 acceptance item. [Requirements and evidence](theme-packs-requirements.md).

## M9: window integration

Dedicated host worktree: `worktrees/theme-packs-plan`, branch `wip/theme-packs-plan`. T4 connects selection, system appearance, preview and first paint to the admitted theme catalog. [Requirements and verification](theme-packs-requirements.md).

## M10: personal theme authoring

T5 completed in the same dedicated worktree. The native macOS editor exported a personal theme derived from Fjord. Two clean recipient profiles reproduced the saved paint without installing Fjord. Native captures, exported folders and browser measurements are under `.local/t5-proof/`. See the [requirements ledger](theme-packs-requirements.md) for scope and verification limits.

## M11: author tools

`pkg/theme/cli` in the SDK owns the author commands. The standalone `ov-theme` imports it directly. Until the host upgrades its published SDK pin, its development and ui-next CLIs build a generated snapshot in `internal/themeauthor`. The stable/nightly desktop helper excludes the author tooling and embedded gallery.

To refresh the host from the matching SDK checkout:

```sh
pnpm --filter @omniviewdev/kit run generate
node packages/kit/scripts/sync-theme-author.mjs "$SDK_CHECKOUT"
node packages/kit/scripts/sync-theme-author.mjs "$SDK_CHECKOUT" --check
```

The synchronizer carries the current kit compiler into the SDK and mirrors SDK sources and embedded assets into the host. `packages/kit/scripts/theme-cli-parity.mjs` accepts paths to the built host and standalone binaries and compares their output. The [requirements ledger](theme-packs-requirements.md) records verification and release boundaries.

## M12: registry distribution

Worktree: `../worktrees/theme-packs-plan` (`wip/theme-packs-plan`), with the matching dedicated marketplace, registry CLI and SDK checkouts listed above. Scope: theme publication, transient preview, private registry credentials and installation integrity. No legacy UI, paid-plugin entitlement or production deployment.

2026-12-12: Started an isolated PostgreSQL database, object store, validation queue and signing API. Submitted the SDK Windward example for all six targets, plus separate executable, script and contrast-error controls. Submission alone is not admission; verification outcomes belong in the [requirements ledger](theme-packs-requirements.md).

2026-12-12: Verified signed publication, unattended admission, executable/script/contrast rejection, window-only preview, private Keychain install and unsigned local provenance. Independently verified gallery bytes against the selected platform release. Refused changed archive bytes, changed PNG bytes and stale source selections. The [requirements ledger](theme-packs-requirements.md) records platform and release limits. The packaged Linux worker ran nonroot with Chromium sandboxed and networking disabled during its render proof.

## Dev tools

- [Author instructions](../theme-packs.md) and [portable source fixture](../../../ui-next/plugins/fixture/theme-pack).
- Local smoke used isolated host profiles, Playwright Chromium/WebKit, and the marketplace API, signing, queue worker, database and object store. The isolated registry was removed after verification.
- `bin/arctic-1.0.0.tar.gz` in the host worktree is the verified example artifact; its SHA-256 is `9f9035287cbb8487b39b067d67eb7b005fd8cc151593b177d23530ad352a7042`.
