# EX · Extension points: remove consent, then finish the system

The index of the track (AGENTS rule 12): one row for each stage, then every open item once, then what was not run. Tracker row: KL-rest ([`KL-rest.md`](KL-rest.md) holds the row's release gate). What extension points are: the [author guide](../slices/extension-api-v1.md) and the [host reference](../slices/extension-runtime-v1.md); running a plugin in the development workspace: [`development-workspaces.md`](../../development-workspaces.md#a-linked-plugin-in-the-new-ui-omniview_uinext).

## Goal

Host #805 (`ed2f5b68c`) put UI extension points on `main`, unreleased, with a per-binding profile consent, pinned packages and contracts, and signed-registry installs only. The owner ruled on 2026-11-29 (A28, [`decisions.md`](../decisions.md)):

> "This should not have friction for users. Do not require them to approve extension point contributions. The permission should happen at install/update time, and using bad extensions is on them for now. There shouldn't be signing or per-point approval. In dev mode especially there should be no friction."

The track removed consent and pins, made every installed, enabled, running, non-builtin plugin with a UI a source whatever its origin, fenced by generation, then added debugging, menus, commands, a contribution's access to its own backend (A29) and owner adoption. Plugin install integrity (the registry signature check, the extracted-archive digest check) is unchanged. AGENTS rule 9 has the A28 exception. Nothing is released; Gate 5 (native performance and release) is not run.

## Stages

SHAs are merge commits on `main`; "limits" are open-item numbers below. A stage's note holds only what a maintainer still needs: its decisions, its non-obvious limits and how it was verified.

| Stage | What | PR · merge | Limits |
|---|---|---|---|
| EX0 | A28 and A29 recorded in `decisions.md`; the A28 exception in AGENTS rule 9; the extension docs say what is on `main`. Docs only. | #844 · `a7c30bf12` | |
| EX1 | Consent removed: `backend/extensionpolicy`, its Wails service, event, bindings and audit entries deleted; the authority joins every compatible installed edge. | #845 · `5558b962b` | 33 |
| [EX2](EX2.md) | Every installed plugin is a source; the fence is a per-load generation, not pins. The install receipt, archive observer, Go JS parser, extra manifest decoders, read fingerprints and pinned page route deleted. | #848 · `a16ea0c85` | 3, 25 |
| [EX2b](EX2b.md) | A plugin served by its Vite dev server loads in the new UI and is a source; an edit mints a new generation. | #859 · `2d17b9ab7` | 21, 23 |
| [EX2c](EX2c.md) | One command, `OMNIVIEW_UI=next task dev SERVER=true`, with the kit in the build graph and the link evidence derived by `up`. | #864 · `c5a465f90` | 5, 8, 24 |
| [EX2d](EX2d.md) | The workspace composes a plugin that vendors its packages as tarballs (two layers: a strict archive reader and a post-install lock oracle). | #867 · `41e4e2424` | 24 |
| [EX3](EX3.md) | Conformance pair `fixture-x-owner` and `fixture-y-peer` and the `extensions` seam phase (scenario x). | #850 · `cf711dd02` | 28 |
| [EX4](EX4.md) | Failures and refusals attributed to `<plugin>/<offer>`, one catalogue, timings, Problems; per-contributor limits at a point. | #853 · `90e6c5190` | 11, 14 |
| [EX5a](EX5a.md) | Recovery switches in host settings (`extensions`: `enabled`, `disabled`), applied with no reload. | #857 · `858b666fa` | 16, 21 |
| [EX5b](EX5b.md) | Extensions page, slot overlay (`Mod+Shift+E`), Plugins-page card. | #865 · `01c4922d6` | 9, 10, 15 |
| [EX6](EX6.md) | Facts may be lists; every binding may test a fact (`equals`, `includes`); the sidebar's three-state facts. | #854 · `c83304b54` | 17 |
| [EX7a](EX7a.md) | Header menus on detail and overview pages; overview outlets; one menu helper. | #852 · `cf7471bb8` | 29 |
| [EX7b](EX7b.md) | List-row and custom-page menus (`rowOutlet`, `extensions.menu`). | #858 · `e5f9b26a6` | 19 |
| [EX7c](EX7c.md) | A contributed tab on a list row (`rowDetail`, `tabPoints`). | #862 · `e7edb56ca` | 18 |
| [EX8](EX8.md) | The `command` menu action, asked first in the host's dialog, started once and then independent of its page. | #863 · `19fc3c621` | 2, 12, 13 |
| [EX9](EX9.md) | A contribution reads its own plugin's backend through a runtime copy bound to its plugin ID. | #860 · `fba66b251` | 22 |
| [EX10](EX10.md) | The kit can be published to npm beside the runtime and the Vite plugin, gated until licensing is settled. | #861 · `80190051d` | 26 |
| [EX11](EX11.md) | Docs consolidation: the author guide, the host reference, this index, the open items. | this PR | 6, 7, 34 |
| [EX12](EX12.md) | A related read verifies every neighbour it cites: 129 Gets, 8 in flight per connection, a 5 s memo. | #866 · `e919d65e7` | 27 |
| [EX13](EX13.md) | Confirmations name the object; over-limit offers say so; overview sections may leave facts out; the packager's sentence. | #868 · `e15d03418` | 11, 29, 32 |
| [EX14](EX14.md) | A header menu that closed by itself, a notice that "vanished", an information notice with no subject, CI teardown noise. | #869 · `a2c4f4297` | 1, 4, 20 |
| K-pin | The host's Pods cluster check pins the Kubernetes plugin's `feature/ui-next` head: `KUBERNETES_PLUGIN_REF` moves from `2ae3524f` to `d4fbb9b8`, the head after K2b-2 (it also holds the plugin's SDK v0.24.0 upgrade, #294, and compact lists, #295). The check now also lets a cancelled `ResolveTarget` through (`CANCELLABLE_READS` in `scripts/ui-next-pods/unavailable.mjs`: `Enumerate` and `ResolveTarget`, still status 422 and code CANCELLED): the page's own abort of a query, which EX12 had not covered when it narrowed the allowance to `Enumerate`. | #870 · `f91573a8a` | |

## The Kubernetes plugin

The first real owner adopted the points in the plugin repository `omniview-plugin-kubernetes`, branch `feature/ui-next`; its PRs are that repository's, and the host's Pods check pins its head (K-pin above). Eleven points in all. The contract package `@omniviewdev/kubernetes-extension-points` 1.1.0 is **not published**: the owner runs the publish (open item 35).

| Stage | What | PR · merge |
|---|---|---|
| K1 | The plugin declares four extension points: Deployment and Service tabs, sidebar tools, Pod terminal actions. | #296 · `0b697fd7` |
| K2a | Pod extension points: tabs, actions, overview and row-to-tab. | #297 · `a862f048` |
| K2b-1 | Deployment and Service action points, identity facts, named confirmations. | #298 · `354a28da` |
| K2b-2 | Connection and cluster extension points with closed-vocabulary facts. | #299 · `d4fbb9b8` |

## Open items

Each once. Kind: **defect** (wrong and fixable), **limit** (known, accepted for now), **decision** (chosen, or waiting for the owner). Items 6, 7 and 34 were found by EX11 and are code edits that this docs-only stage did not make; the lead routes them.

| # | Item | Where | Kind | Stage |
|---|---|---|---|---|
| 1 | `clearBundle` calls `void import('../loader/importBundle').then(…)` with no rejection handler: a failed chunk load is an unhandled rejection in production. | `ui-next/plugins/host/pluginStore.ts:84` | defect | EX14 |
| 2 | INV1 residue: after an events-socket reconnect in server mode the host refuses the window's activity session (422 "activity session unavailable") until the next heartbeat. A WebKit seam control failed on it once in EX8 and once in EX14 under load; the allow-list is not widened. `backend-catalog.md` B-79. | `backend/pkg/activity/frontend.go:104-105` | defect | EX8, EX14 |
| 3 | A commit-uncertain archive publication ends with the candidate running and its source hidden, and no inventory event tells the window: contributions are absent until a later event or a restart. | `backend/pkg/plugin/archive_transaction.go:409` | defect | EX2 |
| 4 | An `openView` item reads Active for a point whose only surface cannot offer it (a page with no sidebar); only the wording changed. | `ui-next/plugins/host/extensionAuthority.ts:1396` | defect | EX14 |
| 5 | A launch with no link evidence that reaches `Manager.Start` is not refused there: a mutant that skipped the derivation waited for minutes. Not investigated; `up` derives, so the one-command path cannot reach it. | `internal/devworkspace/launch.go:151` | defect (unconfirmed) | EX2c |
| 6 | The SDK's comment says a command's `signal` aborts when the page it was chosen in is no longer on screen or the owner's facts changed; since EX8 a started run depends on neither (four things stop it). It is the text an author sees on hover. | `packages/omniviewdev-runtime/src/ui/extensions/v1.ts:206` | defect (comment) | EX11 |
| 7 | `warmOnPage` is accepted by the SDK, the packager and the decoder and nothing reads it: no byte warming exists. Remove it, or build warming. | `packages/omniviewdev-runtime/src/ui/extensions/wire.ts:195-206`, `v1.ts:31` | decision | EX11 |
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
| 34 | Five code comments cite the old documents by name or section ("RT"): `extensionAuthority.ts:205` ("Visible fan-out"), `extensionDiagnostics.ts:30-34` ("Mark slow at 1 s", "at most 128 recent"), `slotSwitch.ts:56` and `useSlotsChord.ts:12` (`Mod+Shift+E`), `extensionRuntime.ts:120` (`extension-api-v1.md`, "Command"). They point at real files; name the host reference's "Bounds" and "Extensions page, slot overlay and Plugins card" and the author guide's "Commands" instead. | `ui-next/plugins/host/` (the five files) | defect (comment) | EX11 |
| 35 | The contract package `@omniviewdev/kubernetes-extension-points` 1.1.0, which carries the Kubernetes plugin's eleven points, is not published (the owner runs the publish). Until then the plugin carries it as a vendored tarball and no other plugin can depend on it by version. | `omniview-plugin-kubernetes`, `ui/vendor/` on `feature/ui-next` | decision (owner action) | K1 to K2b-2 |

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
