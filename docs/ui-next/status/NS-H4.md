# NS-H4: delivery of the per-connection setting table to the plugin

Branch `settings/h4-connection-overrides-delivery`, on `settings/h3-connection-overrides-store` (PR #904, cb102fba5). Worktree `~/Repos/omniviewdev/worktrees/ns-h4`. Plan: `~/Notes/omniview/node-shell-connection-settings-plan.md`, section B and rows H3 to H5. Go only, in `backend/pkg/plugin/settings`: `overrides.go` (172 lines) and 5 lines in `controller.go`; 177 product lines against the limit of 180, and 385 test lines. Nothing is bound to Wails; H5 owns the contract and the UI.

## The entry point

`(*controller).ChangeOverrides(ctx, pluginID, OverrideChange{Connection, Patch, Clear}) (OverrideResult, error)`, on the `Controller` interface. `Patch` is `ApplyOverridePatch`'s: a setting ID to a value, or `nil` to clear it; several at once are one change. `Clear` drops every override of the connection instead. One lock per plugin is held from `LoadOverrides` to the store of the plugin's echo: `LoadOverrides`, `ApplyOverridePatch` or the clear, `CommitOverrides(proposal, persist = ReplaceOverrides(echo))`. A change of another plugin does not wait.

| Outcome | Returned | Stored |
|---|---|---|
| Accepted | `OverrideResult{CommitResult, Settings, Dropped}`; `Settings` is the connection's view built from the plugin's echo | the echo |
| Uncertain (the ack was lost after the store) | no error; `Applied: false, Uncertain: true`, as the plugin-level commit reports it | the echo; sent again at the next change or start |
| The plugin refuses what the change asked for | `*pkgsettings.ValidationError`; `Violations` hold `{Field: setting ID, Description: the plugin's reason}`, `Field` empty for the connection ID itself | nothing |
| The plugin refuses stored entries the change did not ask for | accepted after they are dropped and the table is sent again (until accepted: a refusal names at most 16); `Dropped` and one log line with the count | the echo without them |
| The plugin holds no table: it declares nothing overridable (no call is made) or answers Unimplemented | `sdksettings.ErrOverridesUnsupported` | nothing |
| The plugin is not running | `apperror.PluginNotFound` | nothing |
| A setting that is not overridable | `settingsstore.ErrNotOverridable` | nothing |
| The stored table is unreadable | `settingsstore.ErrOverridesCorrupt` | nothing, and never reset |

**Not running: refuse.** A plugin that is not running cannot say which settings are overridable or validate a value, so a value stored for later would be unchecked and would be dropped, with a count in a log, at the next start if the plugin refused it: the person would see a value that never takes effect. Plugin-level commits refuse the same way (`PluginNotFound`), the stored table is untouched, and the person's earlier values come back at the next start whatever happens to a new edit. A plugin that has started but is still hydrating takes the change: the code does not wait for hydration (not run).

The refusal reaches the host as a gRPC `InvalidArgument` status with a `BadRequest` detail, not as a `*settings.ValidationError`; the host reads the detail and builds the `ValidationError` itself. Its reason is the SDK's fixed text (`invalid value`, `invalid connection ID`, ...), never the plugin validator's own message (K's `Invalid image`): that message comes from the existing `ValidateSetting` (`Service.Validate`), which H5's field should call as the person types.

## Resend on start

`hydratePlugin` ends with `resendOverrides`: it runs after a start, a reload and a retried hydration, before the other capability controllers start, so no shell can run before the table is there. It does nothing for an empty store; otherwise it is an empty `ChangeOverrides`: the same lock, the same filter (settings that are overridable now), the same drop of refused entries, the same count in the log. A plugin that declares nothing overridable gets no call and its table stays (a downgrade and an upgrade keep the person's values; the plan's "dropped at hydration" for a removed flag is not done: the host cannot tell it from a downgrade). An unreadable table is reported with the controller's warning, the plugin runs without a table, and the entry is left as it is (no silent reset); a change or a read then returns `ErrOverridesCorrupt`.

## The read, and what is left alone

`ConnectionSettings(pluginID, connection) ([]ConnectionSetting, error)`, on the interface: each overridable setting, in order, with `Inherited` (the plugin-level value the plugin holds now), `Value` (the connection's own, nil when none: in effect when set). Connection removal keeps its entries inert, as the plan says; there is no pruning, and nothing in this change reads the connection list.

## What H5 binds

Add `ChangeOverrides` and `ConnectionSettings` to `settingsservice.Plugins` and bind them with a `connection` scope; give `ConnectionSetting`, `OverrideChange` and `OverrideResult` their `json` tags (there are none); call `Validate` for the field message; turn `*pkgsettings.ValidationError`, `ErrOverridesUnsupported`, `PluginNotFound` and `ErrOverridesCorrupt` into the contract's refusals (`CommitError.Validation` already holds for a `ValidationError`); report `Applied: false` as the plugin-level commit does; emit `settings/changed` after a change.

## Real host

Host built from this commit (`OMNIVIEW_UI=next task build:server`) plus a throwaway bound probe (`H4Probe`: `Change`, `Clear`, `View`, `Connections`), in a detached worktree of the host (`ns-h4-proof`, deleted after the run); plugin from `omniview-plugin-kubernetes` `feature/ui-next` 086c111c (`hack/package.sh`, darwin_arm64, SDK v0.28.0); kind v0.30.0, node v1.35.0, one control plane and one worker, two kube contexts `ctx-a` and `ctx-b` = connections A and B; private HOME and port 17441. The change is a call of the probe through `/wails/runtime`; the shell is Playwright 1.64.1's Chromium (headless, 1440x900) through the real UI (landing row, Nodes, Node page, Node shell, the confirmation, Open shell); the proof is `kubectl get pod -A -l omniview/node-shell=true`. The cluster, the host's HOME and the plugin worktree were deleted after the run.

| Case | How | Pod image read back |
|---|---|---|
| Baseline | nothing set | A `kube-system busybox:1.37.0` |
| **T3** override set | `Change(A, {node_shell_image: busybox:1.36.1})`; shell on A, then on B | A `busybox:1.36.1`; B `busybox:1.37.0` |
| T3b several settings | `{image, node_shell_namespace: kube-public}` in one change; then `{namespace: null}` | A `kube-public busybox:1.36.1`; then `kube-system busybox:1.36.1` |
| **T4** cleared | `{node_shell_image: null}` | A `busybox:1.37.0` |
| **T5** restart | A set again; `ReloadPlugin`; then the host stopped and started on the same HOME | A `busybox:1.36.1` after each; B `busybox:1.37.0` |
| Not running | plugin disabled: `Change` and `View` | `omniview:plugin/not-found`; after the host restart A is still `1.36.1`: the refused change was not stored |
| **T6** refused | `{node_shell_image: http://x/y}`; `{image: busybox:1.36.1, node_shell_namespace: NOT A NAMESPACE}` | `Violations [{node_shell_image, invalid value}]`, `[{node_shell_namespace, invalid value}]`; `View` unchanged; A `busybox:1.36.1` |
| Clear the connection | `Clear(A)` | A `busybox:1.37.0` |
| Stale entries at start | store planted while the host is stopped: A valid; B an image the plugin refuses and a setting it does not declare; a connection that is not listed | A `1.36.1`, B `1.37.0`; the start logs `dropped stored connection settings that the plugin no longer accepts {"plugin": "kubernetes", "count": 2}`; the store holds A and the unlisted connection |
| Control: no resend | a host binary without the call in `hydratePlugin` | A `busybox:1.37.0` after the restart while the store holds `1.36.1`; `1.36.1` after any change (the whole table is sent); `1.36.1` again with the resend |

Every shell's Pod is gone after its tab closes, and the terminal's first line (K2) names the image: screenshots in `~/Notes/omniview/landing-shots/2026-12-01_NS-H4_node-shell-{A-override,B-default,A-after-restart}-chromium.png`. The proof run's logs hold no line of the controller that names a connection ID or a value (the only line they hold is the count above). Not driven: the confirmation shows no image (K5), WebKit and the native app, Windows, a plugin from SDK v0.26 (no per-connection settings: unit-tested with a fake that declares nothing), the disabled-then-enabled plugin (`SetPluginEnabled(true)` does not start a plugin; the restart proofs use `ReloadPlugin` and the host).

## Verified

`go build ./...`, `go vet ./...` and `GOOS=windows go vet` on the settings packages pass; `go test -race -count=1` on `backend/pkg/plugin/settings`, `internal/settings/...` and `backend/pkg/settings/...` pass (the new tests six times under `-race`, no flake); `go test -short` on `backend/pkg/plugin/...`, `internal/devcontrol/...` and `internal/builtinplugins/...`; changed-lines golangci-lint v2.15.0 (recipe in `N24-L2.md`): 0 issues. `task check:bindings-check`: nothing bound changed.

Tests (9, one real SDK server, gRPC, client and provider in process, the host's real store): set, clear and clear-connection with 2^53+1 exact through the wire; the refusal names the setting and the connection; 40 stored entries the plugin no longer accepts (more than a refusal names) are dropped and counted, with no ID or value in a log; nothing is stored for a stopped plugin, one that declares nothing, one answering Unimplemented, a non-overridable setting; an unreadable table at start and at change; the plugin's echo, not the proposal, is stored and shown, and an uncertain commit is kept; two changes of a plugin serialise and are built on each other while another plugin does not wait; start sends the table (stale and refused entries dropped, a plugin with nothing to override or an empty store gets no call); a restarted plugin gets the table again.

Mutants: 24, each applied to the product code and run against the new tests; all killed. No lock; one lock for every plugin; the proposal stored for the echo; the view built from the proposal; no filter on overridable settings (the 16-offender cap); a refusal not reported (for the change, for its connection, for one of its settings); stale entries never dropped; resent once instead of until accepted; no resend at start; a plugin with nothing to override called; an empty table sent; an unreadable table skipped, replaced by an empty one, or not reported; the view hiding the connection's value or showing the default as the plugin-level value; an unreadable store not an error in the read; a connection ID in a log; clear doing nothing; uncertain taken for applied; the change stored before the plugin validated it; the drops not counted.

## Against the plan

- The plan's H4 row (a `connection` scope, `GetSnapshot`, `Commit`, `Validate`, the event, bindings) is not built here: this slice is delivery and the Go read, as assigned; those are H5's.
- H3's notes say to drop the entries `ValidationError.Violations` names; on the host side the refusal is a gRPC status (above).
- The plan's start path checks each entry with `ValidateSetting` and drops the invalid ones once; a refusal names at most 16, so the host drops what it names and sends again until the plugin accepts.
- The plan's "entries for settings that are not overridable are dropped at hydration" holds while the plugin declares at least one overridable setting; a plugin that declares none keeps its table.
- A plugin whose `ListSettings` does not answer reads as one with nothing to override (`ErrOverridesUnsupported`), as `hydratePlugin`'s nil schema is a failure there.

## Dev tools

Kept in `~/Notes/omniview/ns-h4-proof/`, not in the repository: `h4probe.go.txt` (the probe binding, one line added to `main.go` in `main.go.probe.patch`), `h4plant-main.go.txt` (plants or dumps the table of a stopped host's store), `run.mjs` (one Node shell through the UI, with kubectl), `step.mjs` and `call.mjs` (bound calls through `/wails/runtime`), `proof.sh` and `proof2.sh` (the run above, logs in `proof.log` and `proof2.log`), `mutants.py` (the 24 mutants, `mutants.out`), `kind.yaml`. The mutants and the probe ran in scratch copies; the tree is as committed.
