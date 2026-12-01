# EX · Extension points: remove consent, then finish the system

The index of the track (AGENTS rule 12): one row for each stage, then every open item once, then what was not run. Tracker row: KL-rest ([`KL-rest.md`](KL-rest.md) holds the row's release gate). What extension points are: the [author guide](../slices/extension-api-v1.md) and the [host reference](../slices/extension-runtime-v1.md); running a plugin in the development workspace: [`development-workspaces.md`](../../development-workspaces.md#a-linked-plugin-in-the-new-ui-omniview_uinext).

## Goal

Host #805 (`ed2f5b68c`) put UI extension points on `main`, unreleased, with a per-binding profile consent, pinned packages and contracts, and signed-registry installs only. The owner ruled on 2026-11-29 (A28, [`decisions.md`](../decisions.md)):

> "This should not have friction for users. Do not require them to approve extension point contributions. The permission should happen at install/update time, and using bad extensions is on them for now. There shouldn't be signing or per-point approval. In dev mode especially there should be no friction."

The track removed consent and pins, made every installed, enabled, running, non-builtin plugin with a UI a source whatever its origin, fenced by generation, then added debugging, menus, commands, a contribution's access to its own backend (A29) and owner adoption. Plugin install integrity is unchanged: the registry signature check and the extracted-archive digest check (`backend/pkg/plugin/utils.go:101-126`) apply to a plugin downloaded from the registry, and a plugin installed from a local file or by the development workspace's archive runtime has neither (`backend/pkg/plugin/installer.go:421`). AGENTS rule 9 has the A28 exception. Nothing is released; Gate 5 (native performance and release) is not run.

## Stages

SHAs are merge commits on `main`; "limits" are open-item numbers below. A stage's note holds only what a maintainer still needs: its decisions, its non-obvious limits and how it was verified.

| Stage | What | PR · merge | Limits |
|---|---|---|---|
| EX0 | A28 and A29 recorded in `decisions.md`; the A28 exception in AGENTS rule 9; the extension docs say what is on `main`. Docs only. | #844 · `a7c30bf12` | |
| EX1 | Consent removed: `backend/extensionpolicy`, its Wails service, event, bindings and audit entries deleted; the authority joins every compatible installed edge. Its note is deleted: the exit test is below, the rest is in git history (`5558b962b`). | #845 · `5558b962b` | 33 |
| [EX2](EX2.md) | Every installed plugin is a source; the fence is a per-load generation, not pins. The install receipt, archive observer, Go JS parser, extra manifest decoders, read fingerprints and pinned page route deleted. | #848 · `a16ea0c85` | 3, 25 |
| [EX2b](EX2b.md) | A plugin served by its Vite dev server loads in the new UI and is a source; an edit mints a new generation. | #859 · `2d17b9ab7` | 21, 23 |
| [EX2c](EX2c.md) | One command, `OMNIVIEW_UI=next task dev SERVER=true`, with the kit in the build graph and the link evidence derived by `up`. | #864 · `c5a465f90` | 5, 8, 24 |
| [EX2d](EX2d.md) | The workspace composes a plugin that vendors its packages as tarballs (two layers: a strict archive reader and a post-install lock oracle). | #867 · `41e4e2424` | 24 |
| [EX3](EX3.md) | Conformance pair `fixture-x-owner` and `fixture-y-peer` and the `extensions` seam phase (scenario x). | #850 · `cf711dd02` | 28 |
| [EX4](EX4.md) | Failures and refusals attributed to `<plugin>/<offer>`, one catalogue, timings, Problems; per-contributor limits at a point. | #853 · `90e6c5190` | 11, 14 |
| [EX5a](EX5a.md) | Recovery switches in host settings (`extensions`: `enabled`, `disabled`), applied with no reload. | #857 · `858b666fa` | 16, 21, 36 |
| [EX5b](EX5b.md) | Extensions page, slot overlay (`Mod+Shift+E`), Plugins-page card. | #865 · `01c4922d6` | 9, 10, 15 |
| [EX6](EX6.md) | Facts may be lists; every binding may test a fact (`equals`, `includes`); the sidebar's three-state facts. | #854 · `c83304b54` | 17 |
| [EX7a](EX7a.md) | Header menus on detail and overview pages; overview outlets; one menu helper. | #852 · `cf7471bb8` | 29 |
| [EX7b](EX7b.md) | List-row and custom-page menus (`rowOutlet`, `extensions.menu`). | #858 · `e5f9b26a6` | 19 |
| [EX7c](EX7c.md) | A contributed tab on a list row (`rowDetail`, `tabPoints`). | #862 · `e7edb56ca` | 18 |
| [EX8](EX8.md) | The `command` menu action, asked first in the host's dialog, started once and then independent of its page. | #863 · `19fc3c621` | 2, 12, 13 |
| [EX9](EX9.md) | A contribution reads its own plugin's backend through a runtime copy bound to its plugin ID. | #860 · `fba66b251` | 22 |
| [EX10](EX10.md) | The kit can be published to npm beside the runtime and the Vite plugin, gated until licensing is settled. | #861 · `80190051d` | 26 |
| [EX11](EX11.md) | Docs consolidation: the author guide, the host reference, this index, the open items. | #871 · `c594aabcd` | |
| [EX11 tests](EX11-tests.md) | The seam's controls audited, the unit tests held to their mutants, the dead code and the fixed waits (#872 · `f20cab13c`); then the units: tests of the menus, commands and toasts consolidated, and three small code items (`warmOnPage` removed, the `CommandContextV1` comment, five stale citations): this PR. The one change of behaviour: a section point that carries `warmOnPage`, accepted before with its value ignored, is now refused by the types, the packager and the decoder; no release had the option. | #872 · `f20cab13c`; #873 | |
| [EX12](EX12.md) | A related read verifies every neighbour it cites: 129 Gets, 8 in flight per connection, a 5 s memo. | #866 · `e919d65e7` | 27 |
| [EX13](EX13.md) | Confirmations name the object; over-limit offers say so; overview sections may leave facts out; the packager's sentence. | #868 · `e15d03418` | 11, 29, 32 |
| [EX14](EX14.md) | A header menu that closed by itself, a notice that "vanished", an information notice with no subject, CI teardown noise. | #869 · `a2c4f4297` | 1, 4, 20 |
| K-pin | The host's Pods cluster check pins the Kubernetes plugin's `feature/ui-next` head: `KUBERNETES_PLUGIN_REF` moves from `2ae3524f` to `d4fbb9b8`, the head after K2b-2 (it also holds the plugin's SDK v0.24.0 upgrade, #294, and compact lists, #295). The check now also lets a cancelled `ResolveTarget` through (`CANCELLABLE_READS` in `scripts/ui-next-pods/unavailable.mjs`: `Enumerate` and `ResolveTarget`, still status 422 and code CANCELLED): the page's own abort of a query, which EX12 had not covered when it narrowed the allowance to `Enumerate`. | #870 · `f91573a8a` | |
| K-pin 2 | `KUBERNETES_PLUGIN_REF` moves from `d4fbb9b8` to `3153eb7cc3c9c315243dc8d9815f85e6dca87ca1` (#321, the head of `feature/ui-next`: the landing's connection management LK1 to LK17, #300 to #319, and the re-vendor of host `8e4416abc`, #320); `pin.mjs` against it: "pin ok" (`ui/vendor/HOST_COMMIT` is `8e4416abc`, the host's main). The first full local run since #885 removed `CANCELLABLE_READS`: kind v0.30.0, Chromium, all six steps exit 0, no refused request in the unavailable-group check. No line of the check changed. | this PR | |

## Exit tests

What ran when each stage finished and what it showed; the dated steps are in each stage's note. All runs are on macOS arm64. "The seam" is phase `extensions` of `ui-next/plugins/e2e/seam.check.mjs` against a host built with `OMNIVIEW_UI=next task build:server`, started from a clean environment (`env -i`), in Chromium and WebKit.

| Stage | Date | What ran | Result |
|---|---|---|---|
| EX0 | 2026-11-29 | Nothing: docs only. | No code changed. |
| EX1 | 2026-11-29 | Go build, vet and `GOOS=windows go vet` of the touched packages; their tests with `-race`, with and without `-short`; `-race -count=20` stress; changed-lines lint (golangci-lint v2.15.0); both tsc projects; `pnpm test`; seam phases `healthy` and `process` in Chromium. | All ok: `pnpm test` 514 files, 11,923 tests; `healthy` 6.3 s and `process` 52.3 s PASS. Not run: WebKit, the other phases, the kit probes, the cluster check. |
| EX2 | 2026-11-29 | Go build, vet and `GOOS=windows go vet`; full `-race` tests and `-race -count=5` stress of the touched packages; the review's reinstall stress; both tsc projects, kit `verify`, `pnpm test`. | All ok: `pnpm test` 514 files, 11,928 tests; stress 485 s and 385 s. No real host (EX3 is that proof). |
| EX2b | 2026-11-29 | The real host in server mode with three dev-linked throwaway plugins, Chromium; then the supervisor (`workspace create`, `up`); Go tests under `-race`; the preset's tests. | Page, edit, build error and its recovery, extension compile error and the native origin all as specified; an edit visible in 316 to 882 ms (median 602); the preset's edit tests 25 of 25 whole-file runs under six CPU burners. |
| EX2c | 2026-11-29 | The real supervisor on a fresh collection: `OMNIVIEW_UI=next task dev SERVER=true` twice across `task workspace:down`; Go gates (gofmt, build, vet, `GOOS=windows go vet`, the new tests `-race` ×3); kit `verify`, both tsc projects, `pnpm lint`. | Ready in 1 min 27 s both times; gates ok; the kit's build is byte-identical to `origin/main`'s (253 files). |
| EX2d | 2026-11-29 to 30 | A real cold run with the Kubernetes plugin; Go gates on the final code (`3ed62d3b2`); the strict reader over the 216 vendored tarballs found on the machine. | Ready; `CheckInstalled` passed on the real lock; the reader accepts 214 and refuses the two packed with a 120-byte name and all five leaking archives of the second review. Not run: TypeScript gates (none changed), the seam. |
| EX3 | 2026-11-29 | The seam, 6 runs in each engine, and its 15 controls (each also with its assertion removed); the same phase on a host built before EX2 (`e83183caf`); the packager's test. | 12 of 12 runs pass (8.1 to 8.8 s); 15 of 15 controls detected and each passes undetected when removed; the phase fails before EX2 in both engines; packager test 10 of 10. |
| EX4 | 2026-11-29 | tsc, eslint, `lint:ui-policy`, `lint:css`, kit `verify`; `pnpm test`; the seam. | Clean; 518 files, 12,030 tests; the seam passes in WebKit (8.7 s) and Chromium (7.0 s). |
| EX5a | 2026-11-29 | Go build and vet in both flavours (untagged and `-tags ui_next`); tsc, kit `verify`, `pnpm lint`; 76 guard mutants; seam phases `extensions` and `settings`. | Ok; 76 of 76 mutants killed; Chromium 12.7 s and 58.2 s, WebKit 14.7 s and 76.0 s. |
| EX5b | 2026-11-29 | The page and overlay drawn in Chromium and WebKit at 1440×900 and 1280×800 against the real host; the seam; 28 mutants; tsc, `pnpm lint`, kit `verify`; `go test -short ./backend/pkg/plugin/`; changed-lines lint. | The seam passes in WebKit (21.2 s) and Chromium (19.8 s); 28 of 28 killed; lint 0 errors; 0 issues. |
| EX6 | 2026-11-29 | tsc, eslint, runtime `vitest` and `api:check`, the packager's tests, `pnpm test`, `seam-shards.mjs check`, the CI scripts' tests, the seam and its controls. | Runtime 1,086 passed (one file needs CI's `C02_ERROR_CORPUS`); `pnpm test` 518 files, 12,065 tests; CI scripts 83 of 83; the seam passes in WebKit (9.2 s) and Chromium (8.1 s) with 23 of 23 controls in each. |
| EX7a | 2026-11-29 | tsc, eslint, kit `refresh` and `verify`, mutants, the seam. | Kit 126 files, 3,143 tests; the seam passes in both engines with all 18 controls detected (after review round 2). |
| EX7b | 2026-11-29 | tsc, eslint, kit `verify`, `pnpm test`, `seam-shards.mjs check`, the CI scripts' tests, the seam; a cost probe of a 5,000-row list against `origin/main`. | 520 files, 12,114 tests; 83 of 83; the seam passes in WebKit (8.9 s) and Chromium (8.3 s) with 30 controls detected; a list with no contribution draws one commit, as before. |
| EX7c | 2026-11-29 | tsc, `pnpm lint`, kit `verify`, `pnpm test`, the seam and its controls. | 525 files, 12,261 tests (one wall-clock test, `palette/perf.test.ts`, failed once at load 34 and passed on rerun); the seam passes in WebKit (15.8 s) and Chromium (13.9 s). |
| EX8 | 2026-11-29 | `pnpm lint`, tsc (app, test, kit), `lint:ui-policy`, `lint:css`, kit `verify`, `pnpm test`, the packager's tests, the seam, and each of the 14 command controls with its assertion removed (28 runs). | Lint 0 errors; 527 files, 12,397 tests (the runtime package's one failing file needs CI's `C02_ERROR_CORPUS`); packager 78 passed; the seam exits 0 in both engines; 28 of 28 removals reported as they must be (`command-danger` in WebKit failed once at a high load and passed on rerun). |
| EX9 | 2026-11-29 | tsc, eslint, kit `verify`, `pnpm test`, the packager's tests, `seam-shards.mjs check`, Go build and vet of the fixture, changed-lines lint, the seam and its controls; 18 mutants of the binding. | 523 files, 12,148 tests (a first run failed one wall-clock test of `xtermEngine.test.ts` under load; the file passes alone); packager 52 passed; the seam passes in WebKit (17.4 s) and Chromium (13.6 s), 68 of 68 controls; lint 0 issues; 18 of 18 mutants killed. |
| EX10 | 2026-11-29 | `pnpm pack`; `npm publish --dry-run`; a scratch consumer (`npm install`, `import`, tsc 7.0.2); `actionlint` and `yamllint`; the workflow's shell steps with the network stubbed. | 198 files, 452 kB; the dry run stops at the login; 81 exports, `/examples` refused, the import type-checks. No real publish. |
| EX11 | 2026-11-30 | A link and anchor check of every touched file; `scripts/check-tracked-outputs.mjs`; `scripts/ci/changes.test.mjs`. | All passed; no code changed. |
| EX11 tests | 2026-11-30 | The 183 stage mutants and the 103 toast-layer mutants before and after; the 722 operator mutants of the menu and command files before, and after only the 99 the removed tests had killed (the other 623 checked against the before-matrix, not run again); both tsc projects, `pnpm lint`, `vitest run ui-next/plugins`, the runtime's `ui/extensions` tests, `api:check`, the packager's tests, the kit's `verify`, a link and anchor check, `scripts/check-tracked-outputs.mjs`; before the rebase also root `pnpm test` on a cold cache, the CI scripts' tests, `task packages`, `build:server` and the seam in both engines. | The 183 list: 178 killed and the same 5 survivors before and after; the 99 operator mutants run again all killed; 115 files, 3,109 tests; kit 130 files, 3,164 tests; cold suite 537 files, 12,543 tests; the seam passes in Chromium (22.4 s) and WebKit (22.9 s). The 1.2 target is not met (1.30). |
| EX12 | 2026-11-29 | The real host (kind v1.35, server mode, Chromium) before and after; Go gates (gofmt, build, vet, `GOOS=windows go vet`); `go test -race` of the new tests (×3) and of `resource` and `extensionread` without `-short`; two mutation runs (12 faults). | A Service of 10 Pods: complete, 22 rows (was partial, 14); 60 Pods: complete, 122 rows; gates ok; every fault caught. |
| EX13 | 2026-11-30 | The seam; the runtime's `vitest` and `api:check`; tsc, `pnpm lint`, kit `verify`; the shipped Kubernetes plugin UI at `a862f0486` type-checked, built and tested against this tree. | The seam passes in WebKit (20.2 s) and Chromium (19.6 s); runtime 62 files, 1,118 tests; lint 0 errors; the plugin type-checks, builds and tests. |
| EX14 | 2026-11-30 | The plugin's harness on a private kind cluster (5 runs before, 4 after); the seam, and the seam with the kit's scroll rule taken out; kit tests with mutants; `vitest run ui-next/plugins`; the whole suite on a cold transform cache. | The menu closed in 5 of 5 runs before and 0 of 4 after; the seam passes in WebKit (21.0 s) and Chromium (19.8 s) and fails at `menu-scroll` with the rule removed; 115 files, 3,134 tests; cold suite 537 files, 12,570 tests, exit 0. |
| K-pin | 2026-11-30 | The Pods workflow run locally (kind v0.30.0, kubectl v1.35.0, Chromium); the shipped plugin UI at the pin type-checked (six projects), built with `check-bundle` and tested; the dispatched Linux workflow. | Contract tests 171, `pin.mjs` "pin ok", parity 14 of 14; plugin 136 files, 5,045 tests; the Linux run failed in the unavailable-group check on a cancelled `ResolveTarget` 422, fixed in the same PR (five local runs passed afterwards). |
| K1, K2a, K2b-1, K2b-2 | — | Recorded in the plugin repository's PRs (#296 to #299), not in this repository. | |

## The Kubernetes plugin

The first real owner adopted the points in the plugin repository `omniview-plugin-kubernetes`, branch `feature/ui-next`; its PRs are that repository's, and the host's Pods check pins its head (K-pin above). Eleven points in all. The contract package `@omniviewdev/kubernetes-extension-points` 1.1.0 is **not published**: the owner runs the publish (open item 35).

| Stage | What | PR · merge |
|---|---|---|
| K1 | The plugin declares four extension points: Deployment and Service tabs, sidebar tools, Pod terminal actions. | #296 · `0b697fd7` |
| K2a | Pod extension points: tabs, actions, overview and row-to-tab. | #297 · `a862f048` |
| K2b-1 | Deployment and Service action points, identity facts, named confirmations. | #298 · `354a28da` |
| K2b-2 | Connection and cluster extension points with closed-vocabulary facts. | #299 · `d4fbb9b8` |

## Open items

Each once. Kind: **defect** (wrong and fixable), **limit** (known, accepted for now), **decision** (chosen, or waiting for the owner). Items 6, 7 and 34, found by EX11, were closed by its tests half ([`EX11-tests.md`](EX11-tests.md), step 6); numbers are not reused, so the table has gaps at 6, 7 and 34 and 33 items are open. Item 36 was added in the review of the PR.

| # | Item | Where | Kind | Stage |
|---|---|---|---|---|
| 1 | `clearBundle` calls `void import('../loader/importBundle').then(…)` with no rejection handler: a failed chunk load is an unhandled rejection in production. | `ui-next/plugins/host/pluginStore.ts:84` | defect | EX14 |
| 2 | INV1 residue: after an events-socket reconnect in server mode the host refuses the window's activity session (422 "activity session unavailable") until the next heartbeat. A WebKit seam control failed on it once in EX8 and once in EX14 under load; the allow-list is not widened. `backend-catalog.md` B-79. | `backend/pkg/activity/frontend.go:104-105` | defect | EX8, EX14 |
| 3 | A commit-uncertain archive publication ends with the candidate running and its source hidden, and no inventory event tells the window: contributions are absent until a later event or a restart. | `backend/pkg/plugin/archive_transaction.go:409` | defect | EX2 |
| 4 | An `openView` item reads Active for a point whose only surface cannot offer it (a page with no sidebar); only the wording changed. | `ui-next/plugins/host/extensionAuthority.ts:1396` | defect | EX14 |
| 5 | A launch with no link evidence that reaches `Manager.Start` is not refused there: a mutant that skipped the derivation waited for minutes. Not investigated; `up` derives, so the one-command path cannot reach it. | `internal/devworkspace/launch.go:151` | defect (unconfirmed) | EX2c |
| 8 | `process_start_failed` is in the dev server's refusal list and nothing produces it. | `backend/pkg/plugin/devserver/vite_remote.go:97` | defect (dead) | EX2c |
| 9 | Install- or update-time disclosure (A28: "the permission should happen at install/update time") is not built. It needs a summary in the registry's version record (`PluginVersion`, `registry@v0.3.1/types.go:40-52`), the last admitted manifest persisted per plugin, and an install and update flow in the next shell (`ui-next/shell/plugins-page/README.md`). | `ui-next/shell/plugins-page/ExtensionsCard.tsx` | decision | EX5b |
| 10 | The Extensions card and page cannot say what a plugin that is not running would add (its manifest is not read), only why; reading it needs a native fact (about 100 lines of Go, binding and TypeScript). | `ui-next/plugins/host/extensionWindow.ts:15-33`, `ExtensionsCard.tsx:21-26` | limit | EX5b |
| 11 | Caps across contributors (4 tabs or cards, 12 items, 16 leaves) are not modelled in the catalogue: an offer only such a cap leaves out stays Active. | `ui-next/plugins/host/extensionAuthority.ts:203`, `extensionLimit.ts` | limit | EX4, EX13 |
| 12 | A command's backend calls are fenced per load, not per run: after the deadline, a turned-off offer or a lost connection a call its code still makes is refused only once its load is withdrawn; a command that wants to stop must watch `signal`. | `ui-next/plugins/host/extensionRuntime.ts:117-121` | limit | EX8 |
| 13 | A terminal's single outlet: a menu opened there before a command has started ends it silently. A command has no entry in the activity centre (its progress is `Running…`). | `ui-next/plugins/host/terminalExtensionMenu.ts` | limit | EX8 |
| 14 | Problems has one row for each incompatible offer; many offers of one plugin are noisy. | `ui-next/plugins/host/conditions.ts` | limit | EX4, EX5b |
| 15 | The Extensions page shows a contributor's backend-call counts as of the last time it was built, not live: a call tells nobody. | `ui-next/plugins/host/extensionAuthority.ts:436` | limit | EX5b, EX9 |
| 16 | Settings: the startup override is not said by Settings' toggle (it carries no plugin facts); the `disabled` list is never pruned (at most 1,024 IDs and 64 KiB); a write replaces the whole list with no compare-and-set. | `internal/settings/extensions.go:11-13` | limit | EX5a |
| 17 | A restored conditional view shows the leaf's label while its page says "View unavailable" (`describeView` has no lease; the same for an entry past its contributor's limit); a hook that answers `undefined` for ever leaves a restored tab loading for ever; an owner switch draws the group one render later. | `ui-next/shell/core/tabs/plugins.ts:60` | limit | EX6 |
| 18 | A card or row of a custom page gets no tab; `rowDetail` is not asked again while a menu is open; the "not available" notice is also told for a not-found, denied or failed page. | `ui-next/plugins/host/pageMenus.ts` | limit | EX7c |
| 19 | A row's facts are asked again on every `rows` change while its menu is open (one scan of the rows per update). | `ui-next/plugins/host/pageMenus.ts:235` | limit | EX7b |
| 20 | A refresh withdraws the scope and closes an open menu (a retained object's facts must not be placed); a plugin that wants menus to survive a refresh must keep its placement through it. | `ui-next/plugins/host/detailScope.ts:213` | decision | EX14 |
| 21 | A mounted contributed view that an edit or an update replaced needs Retry; turning an offer back on does not remount its view. | `ui-next/plugins/host/ExtensionView.tsx:132-142` | decision | EX2b, EX5a |
| 22 | The runtime copy: a frozen hook result would throw on a wrapped member (none of the six hooks returns one); a hook's `error` or `phase` is not counted as failed; a log stream cannot be aborted per demand; `ListConnections` takes no signal. | `ui-next/plugins/host/extensionRuntime.ts:68-95` | limit | EX9 |
| 23 | Dev mode: no Fast Refresh; a killed dev server says nothing until the plugin's next load; a link whose dev server never answers is not offered; a dev server that is not the preset's is polled every 750 ms for ever. | `backend/pkg/plugin/extension_dev.go:29-36`, `packages/omniviewdev-vite-plugin/src/extensions/dev.ts` | limit | EX2b |
| 24 | Dev workspace: `workspace link` and `refresh` do not derive the link evidence; the cause of a failed `up` is unreachable once the host is gone (an `omniview-dev` issue); a flavour switch keeps the plan; the vendoring refusals and residual risks (`EX2d.md`). | `cmd/omniview-dev/workspace_commands.go:419`, `internal/devcompose/vendored.go:804` | limit | EX2c, EX2d |
| 25 | Under A28 an in-place edit of a page file within a generation, and a hard link between two plugins' assets, are not detected (no digest). | `backend/pkg/plugin/extension_inventory.go:281` | decision | EX2 |
| 26 | Kit npm publication is gated on licences (N16): A9 says the runtime and the Vite plugin are Apache-2.0 and their `package.json` files say AGPL-3.0-only; npm's trusted publisher must allow `npm publish` and the first publish may need a token (E404 risk); kit `dist` carries the examples' CSS and TS2834 declarations. | `.github/workflows/npm-publish.yml` (`NPM_PUBLISH_KIT`), [`LICENSING.md`](../../../LICENSING.md) | decision | EX10 |
| 27 | The plugin SDK's `Getter` takes one reference per call, so verifying N cited objects costs N Gets; `UNAUTHORIZED` makes coverage partial (expired credentials look partial, not hidden). Backend catalog, TANGENTIAL. | `backend/pkg/plugin/resource/extension_read_lookup.go` (`fetch`) | limit | EX12 |
| 28 | The `seconds` of seam units `extensions` (20) and `controls-extensions` (25) are laptop figures from before EX4 to EX14; set them from the first nightly. | `scripts/ci/seam-units.mjs:39,70` | limit | EX3 and later |
| 29 | Owner adoption: the Kubernetes plugin's `pod-overview` section declares no optional facts yet; a plugin built before EX7a must re-vendor the host packages and move `menuOutlet` to `view.headerMenuOutlet`. | the plugin repository | limit | EX7a, EX13 |
| 30 | R10: plugins are trusted code in the host realm; a hostile plugin is not contained and a contributor can reach whatever a script in that realm can. | [`decisions.md`](../decisions.md) R10; [security model](../slices/extension-runtime-v1.md#security-model) | decision | |
| 31 | The legacy extension registry is still not shared with a new-UI bundle. | `packages/omniviewdev-runtime/src/extensions/`, `ui-next/plugins/loader/specifiers.ts` | decision | KL-rest |
| 32 | An overview section whose required fact is unknown is listed and says "Information unavailable.", not absent: absence would need the placement to read the presence of every requested fact at listing. Recorded for the lead. | `ui-next/plugins/host/DetailScalar.tsx:136` | decision | EX13 |
| 33 | An existing profile's `ui-extensions/policy.v1.json` from before EX1 is inert and is not removed or migrated. | none (nothing reads it) | limit | EX1 |
| 35 | The contract package `@omniviewdev/kubernetes-extension-points` 1.1.0, which carries the Kubernetes plugin's eleven points, is not published (the owner runs the publish). Until then the plugin carries it as a vendored tarball and no other plugin can depend on it by version. | `omniview-plugin-kubernetes`, `ui/vendor/` on `feature/ui-next` | decision (owner action) | K1 to K2b-2 |
| 36 | A host that takes more than 1.5 s to answer the window's read of the extension settings leaves every offer placed, a turned-off one included, until the answer arrives; it is then withdrawn. A contributor that hangs at load is not held back by its switch in that window until then. | `ui-next/plugins/host/extensionSettings.ts:15`, `ui-next/plugins/host/PluginHostScreen.tsx:157-165` | limit | EX5a |

## Not run

One matrix for every stage's "not verified". Every stage ran in server mode in Chromium (the seam adds WebKit); nothing was run on the native window.

| Not run | Stages |
|---|---|
| The native window (WKWebView), including a Settings window of its own | every stage with code (EX2b to EX14) |
| Windows: only `GOOS=windows go vet` of the Go changes; the probe's cancellation tests are POSIX only; reserved names, junctions and FIFO tests skip where the platform cannot make them; the path rules refuse backslashes and were not exercised | EX1, EX2, EX2b, EX2c, EX2d, EX3, EX5a, EX7a to EX9, EX12 to EX14 |
| Linux and the CI image (GNU `tar`, its Node and Playwright browsers) | EX2 to EX3, EX5a to EX9, EX13, EX14 |
| A contributor installed from the registry (the seam installs from a local archive) | EX5b, EX7a to EX9 |
| The Kubernetes plugin as an owner, before the plugin's own harness ran it in Chromium on a kind cluster (EX13, EX14; WebKit not run there) | EX5a, EX6, EX7a to EX9 |
| The other seam phases, the kit probes, the cluster check and the full `pnpm lint` | EX1, EX4, EX5b, EX7a, EX7b, EX13, EX14 |
| The `seconds` of the extension seam units on a runner | EX3, EX5b, EX7b, EX7c, EX13 |
| A real publish, and `vars.NPM_PUBLISH_KIT` inside the reusable workflow | EX10 |
| A real slow plugin against the evidence deadline margin; a Service with 128 or more Pods; a live shell closing; the memo across two windows or a connection stop | EX12 |
| A long-delayed copy in WebKit; the terminal surface and the connection-lost fence of a command on the real host | EX8 |
| The terminal's slot mark, a dev-served source's mark, the light themes and a keyboard walk of the page and legend | EX5b |
| A person's wheel or trackpad; CI's own cold cache (the cold runs are local) | EX14 |
| The supervisor with `--mcp`, SIGINT, a registry that stalls after `HEAD`, a credentialed proxy or TLS interception; `--plugin-runtime archive` over a tarball install, `workspace refresh` with an edited tarball | EX2c, EX2d |
