# NS-H4: delivery of the per-connection setting table to the plugin

Branch `settings/h4-connection-overrides-delivery`, on `origin/main` after H3 (PR #904). Worktree `~/Repos/omniviewdev/worktrees/ns-h4`. Plan: `~/Notes/omniview/node-shell-connection-settings-plan.md`, section B and rows H3 to H5. Go only: `backend/pkg/plugin/settings/overrides.go` (265 lines), 5 lines in `controller.go`, and the store's clean-up (`PatchOverrides` and `ClearConnectionOverrides` deleted with their tests; `ReplaceOverrides` encodes and puts without reading what it replaces: +6 −36). 240 product lines net, the limit; 685 test lines in `overrides_test.go` (17 tests) and 8 fewer in the store's. Nothing is bound to Wails; H5 owns the contract and the UI.

## Entry points

On the `Controller` interface. One lock per plugin (a `semaphore.Weighted`: a caller that waits honours its context) is held from the load of the stored table to the store of the plugin's echo; another plugin does not wait.

- `ChangeOverrides(ctx, pluginID, OverrideChange{Connection, Patch, Clear}) (ConnectionView, error)`. `Patch` is `ApplyOverridePatch`'s (a setting ID to a value, `nil` clears it; several are one change); `Clear` drops every override of the connection instead.
- `ConnectionSettings(pluginID, connection) (ConnectionView, error)`: the read. It uses the schema the plugin declared when it hydrated and the stored table, takes no lock and never calls the plugin, so a hung plugin cannot hold it.
- `ResetOverrides(ctx, pluginID) error`: the one way out of an unreadable table (below).

`ConnectionView{Settings, Running, InSync, Withheld}`; each of `Settings` is `ConnectionSetting{ID, Label, Type, Inherited, Value}` (overridable settings, in ID order; `Inherited` is the plugin-level value, saved or declared or default; `Value` the connection's own, nil when none, in effect when set). The change and the read return the same type, built the same way from what the plugin holds; an error never comes with a view.

## What is sent, what is stored

1. The send is the stored table less what the plugin may not be given: entries of settings that are not overridable now, and entries a refusal named earlier in this delivery (the *withheld*).
2. The plugin's echo is stored only if it holds exactly the entries that were sent: the same connection and setting keys (a connection left with nothing is ignored; values may differ, the plugin normalizes). Otherwise `persist` returns a fixed-text error, the SDK aborts the commit, and both sides keep the table they had. What is stored is the whole table with the sent entries replaced by the echo; the withheld ones stay as they were.
3. **Withheld entries are never dropped** (the plan's R3, drop at hydration, is reversed). An entry leaves the store only when the person clears or edits it: a plugin version that stops declaring a setting overridable, or whose validator refuses an old value, keeps the person's value and gets it back when a later version accepts it. The view hides withheld entries (`Value` nil) and counts them in `Withheld` (all connections of the plugin).
4. A refusal names at most 16 fields. Those that belong to the change (its connection, its settings) become the caller's `*pkgsettings.ValidationError`: `Violations` sorted by `Field` (the setting ID, empty for the connection ID itself), `Err` built from them, never the gRPC text; nothing is stored. Those that name other stored entries are withheld and the table is sent again, up to 8 more times; a plugin that still refuses fails the change with a fixed-text error and the store untouched. A plugin that refuses everything leaves the stored table as it was, byte for byte.
5. The stream can break between the store of the echo and the plugin's ack (`Uncertain`). Inside the lock the identical table is sent once more (it is whole, so a repeat is harmless); if that is not certain either, or the plugin took the table without applying it, there is no error: the view says `InSync: false`, and the next change or start converges.

| Outcome | Returned | Stored |
|---|---|---|
| Accepted | the view from the echo, `InSync: true` | the echo, and the withheld entries as they were |
| The plugin refuses what the change asked for | `*pkgsettings.ValidationError` | nothing |
| It still refuses stored entries after 8 more sends | fixed-text error | nothing |
| The echo does not match what was sent | `persist`'s fixed-text error (the SDK aborts) | nothing |
| Uncertain after the second send, or not applied | the view with `InSync: false`, no error | the echo |
| Not running: never started, starting, stopped | `apperror.PluginNotFound`, never "unsupported" | nothing |
| It died but is still registered | its gRPC status (`Unavailable`), never "unsupported" | nothing |
| It holds no table: older SDK (Unimplemented), a client that cannot commit, or nothing overridable declared (no call is made) | `sdksettings.ErrOverridesUnsupported` | nothing |
| A setting that is not overridable | `settingsstore.ErrNotOverridable` | nothing |
| The stored table is unreadable | `settingsstore.ErrOverridesCorrupt` | nothing, until `ResetOverrides` |
| Over a limit (1024 connections, 256-byte IDs) | `settingsstore.ErrOverridesLimit` | nothing |
| The caller's context ends, waiting or sending | its error | nothing |

**Not running: refuse.** A plugin that is not running cannot say what is overridable or validate a value; a value stored for it would be unchecked. The refusal leaves the store untouched and the person's earlier values come back at the next start. A plugin is not running until it has hydrated, so a change during a start is refused too. `ConnectionSettings` still answers for a plugin that is stopped, from the last schema it declared (`Running: false`, `InSync: false`); for one that never hydrated in the session it returns `PluginNotFound`.

**The plugin is looked up after the lock.** A change that waited through a reload is applied to the plugin as it is then, or fails with `PluginNotFound` if it is gone; it is never sent to a client that has been replaced.

## Resend at hydration

`hydratePlugin` ends with `resendOverrides`. It runs at the end of every hydration that completes: a start, a reload, and a hydration retried after an early return (a nil schema, a failed load or push: `tryHydrate` runs the same function on the next plugin-scope snapshot). An early return sends nothing, and the retry's completion does. At a start it is before the other capability controllers start (settings hydrate first in `loader.go`), so no shell runs before the table is there. It is an empty `ChangeOverrides`, with the same lock and the same withholding; a plugin that declares nothing overridable gets no call; a plugin that does gets the table even when it is empty. A send that fails is logged once (the plugin ID and the error, no connection ID or value) and is not retried until the next change or start; the view says `InSync: false` until then. An unreadable table is reported the same way and left as it is.

## Reset

`ResetOverrides` is `ReplaceOverrides(plugin, nil)` under the lock, then an empty table to the plugin if it runs and declares something overridable (`InSync` is false until that succeeds). Nothing else writes over an unreadable entry: not a start, not a change; they report `ErrOverridesCorrupt`.

## What H5 binds

- Add `ChangeOverrides`, `ConnectionSettings` and `ResetOverrides` to `settingsservice.Plugins`, bound under a `connection` scope; emit `settings/changed` after a change and a reset.
- **Numbers.** `Value` and `Inherited` hold a `json.Number` for Integer and Float settings. Go writes it exactly, but the page's `JSON.parse` rounds beyond 2^53 and Wails decodes an incoming `map[string]any` into `float64`. So carry Integer and Float values as decimal strings both ways: out, from the `json.Number`'s string with the setting's `Type` saying it is a number; in, build `json.Number` from the string (or decode with `UseNumber`) before `OverrideChange.Patch`. The controller stores and sends what it is given, exact through the store and the SDK wire (2^53+1, tested).
- The new types have no `json` tags; H5 names the wire fields (the real-host probe showed the Go names).
- The field needs each setting's `Type` and `Label` (in `ConnectionSetting`), `Running` (changes while it is false return `PluginNotFound`), `InSync` (say a change is stored but not confirmed in the plugin), and `Withheld` (a count of kept values the plugin does not use, over all connections; a label, not a list).
- Map `*pkgsettings.ValidationError` (its `Description` is the SDK's fixed text, `invalid value`; call `Validate` for the plugin validator's message), `sdksettings.ErrOverridesUnsupported`, `apperror.PluginNotFound`, `settingsstore.ErrOverridesCorrupt` (offer `ResetOverrides`), `ErrOverridesLimit`, `ErrNotOverridable`, the context's error, and the other errors (fixed text, or the plugin's gRPC status) to the contract's failures.

## Real host

Host built from this tree's product files (`OMNIVIEW_UI=next task build:server`) plus a throwaway bound probe (`H4Probe`: `Change`, `Clear`, `View`, `Reset`) and a store tool (`h4plant`: plant, dump, hash, corrupt a stopped host's table), in a detached worktree (`ns-h4-proof`, deleted after the run). Plugin: `omniview-plugin-kubernetes` `feature/ui-next` 086c111c (`hack/package.sh`, darwin_arm64, SDK v0.28.0), and a binary of it whose text validator accepts only its two defaults (plugin-level hydration validates the defaults, so one that refused those could not start). kind v0.30.0, node v1.35.0, a control plane and a worker; two kube contexts `ctx-a` and `ctx-b` are connections A and B; a private HOME, port 17441. A change is a call of the probe through `/wails/runtime`; the shell is Playwright 1.64.1's Chromium (headless, 1440x900) through the real UI (landing row, Nodes, Node page, Node shell, the confirmation, Open shell); the proof is `kubectl get pod -A -l omniview/node-shell=true` (namespace and image) while the tab is open; every Pod is gone after the tab closes.

| Case | How | Result |
|---|---|---|
| Baseline | nothing set | `InSync: true, Running: true, Withheld: 0`; A `kube-system busybox:1.37.0` |
| **T3** override set | `Change(A, {node_shell_image: busybox:1.36.1})`; shell on A, then B | A `busybox:1.36.1`; B `busybox:1.37.0` |
| T3b several settings | image and `node_shell_namespace: kube-public` in one change; then the namespace `null` | A `kube-public busybox:1.36.1`; then `kube-system busybox:1.36.1` |
| **T4** cleared | `{node_shell_image: null}` | A `busybox:1.37.0` |
| **T5** restart | A set again; `ReloadPlugin`; then the host stopped and started on the same HOME | A `busybox:1.36.1` after each, no action; B `busybox:1.37.0` |
| Not running | plugin disabled: `Change`, then `View` | `omniview:plugin/not-found`; the view says `Running: false, InSync: false` and shows A's `1.36.1`; the refused change was not stored (A `1.36.1` after the restart) |
| **T6** refused | `{node_shell_image: http://x/y}`; `{image: busybox:1.36.1, node_shell_namespace: NOT A NAMESPACE}` | `[{node_shell_image, invalid value}]`, then `[{node_shell_namespace, invalid value}]`; the view and A unchanged |
| Clear the connection | `Clear(A)` | A `busybox:1.37.0` |
| Stale entries at start, real plugin | planted while stopped: A valid; B an image the plugin refuses and a setting it does not declare; a connection not listed | A `1.36.1`, `Withheld: 2`; B the default `1.37.0`; the table is the planted one, byte for byte (221 bytes, same sha256), and no log line |
| A validator that refuses all but the defaults | A image and namespace, B image planted (174 bytes); strict binary swapped in; start; two refused changes | `Withheld: 3`; A's shell runs the defaults; both changes report their violations; the table has the same sha256 after the start and after both |
| An accepted change beside withheld entries | `{node_shell_image: busybox:1.37.0}` (a default) on the strict plugin | stored: A image `1.37.0`, A's namespace `kube-public` and B's image `1.36.1` intact |
| The entries get back | the normal binary again, restart | A `kube-public busybox:1.37.0` (its namespace entry is back, the image is the edit); B `kube-system busybox:1.36.1` |
| Unreadable table | `h4plant corrupt` (11 bytes), start, `View`, `Change`, stop | both fail; one warning at each start (`stored connection settings are unreadable`, plugin ID only); the 11 bytes untouched (same sha256) |
| **Reset** | `Reset`, `View`, `Change(A, 1.36.1)` | no error; `InSync: true`; A `1.36.1` |
| Control: no resend | a host without the call at the end of `hydratePlugin`; the store holds A `1.36.1` | after the start A runs `busybox:1.37.0` and the view says in sync (the control has no unsynced mark); `1.36.1` after any change; with the host as built, `1.36.1` after the start, no action |

The only lines the controller wrote about connection settings in the whole run are the two warnings of the unreadable-table case. Screenshots of the terminal's first line (K2) with the image: `~/Notes/omniview/landing-shots/2026-12-01_NS-H4r_node-shell-{A-override,B-default,A-after-restart,A-entries-back}-chromium.png`. Not driven: the confirmation shows no image (K5), WebKit and the native app, Windows, a plugin from an older SDK (unit-tested with a fake), a real broken stream (unit-tested over a real SDK server with an interceptor that fails the ack), a hung plugin (unit-tested), the disabled-then-enabled plugin (`SetPluginEnabled(true)` does not start a plugin; the restart proofs use `ReloadPlugin` and the host).

## Verified

Gates (the final tree): `go build ./...`, `go vet ./...` and `GOOS=windows go vet` on the settings packages; `go test -race -count=1` on `backend/pkg/plugin/settings`, `internal/settings/...` and `backend/pkg/settings/...`; changed-lines golangci-lint v2.15.0: 0 issues; `task check:bindings-check`: nothing bound changed.

Tests (17 here, one per behaviour, a real SDK server behind gRPC where the wire matters, the host's real store): set, clear and clear-connection with 2^53+1 exact; a refusal names only the change's own fields, sorted, with no text of another entry; stale and refused entries are withheld, not dropped, and counted; a plugin that refuses every stored value leaves the table as it was (3 entries, and 150 that the rounds do not cover); a plugin that stops declaring a setting keeps the entry and gets it back; an echo that does not match is not stored (an extra setting, an extra connection, a connection with nothing, a different entry, an empty echo; a normalized value is); a stream cut between echo and ack is sent once more and says when it is not in sync; a table stored but not applied; a send that may not have arrived at start is said, and the view keeps saying it; two changes serialise, a waiting caller leaves with its context, another plugin and the read do not wait; a change that waited through a reload is applied to the new plugin; nothing is stored for a crashed, older, empty, non-committing or starting plugin or a non-overridable setting; a stopped plugin's view; an unreadable table at start and the reset; start and a hydration retry send the table, a plugin that declares nothing is not called and not warned about, an entry of a setting it does not allow is not sent; a store limit fails the change and the caller's context reaches the plugin. The store's tests keep the whole-table operations, exact numbers, limits, refusals, an unreadable entry never reset, and uninstall.

Mutants: 48, each applied to the product code and run against these tests; all killed. No lock; one lock for every plugin; the lock ignoring its context; the plugin looked up before the lock; the caller's context not forwarded; no echo check, or by count only; a persist error swallowed; uncertain taken for in sync, not sent again, or sent until certain; a stored-but-not-applied table taken for in sync; no send at start, to a plugin that declares nothing, no mark of an unsynced start, no warning; withheld entries dropped, all entries sent, an entry of a setting that is not overridable sent, a refused entry or connection not withheld, refusals not remembered between rounds or not published, the rounds uncapped, off by one either way; every violation the change's own; the raw refusal in the error; violations unsorted; the view saying running, in sync, not counting what is withheld, showing refused entries, taking the plugin-level value from the schema; an unreadable table not an error in the view, hidden in a change, replaced at start; a reset that skips the lock, the plugin or the unsynced mark, or calls a plugin that declares nothing; a plugin that cannot commit, or that declares nothing, not refused; a plugin that is starting taken for running; clear doing nothing; the echo not what is stored.

## Against the plan

- R3 (entries for settings that are not overridable, or that the plugin refuses, are dropped at hydration) is reversed: they are kept and withheld, so a downgrade, an upgrade or a stricter validator never costs the person a value. The plan's H4 row (a `connection` scope, `GetSnapshot`, `Commit`, `Validate`, the event, bindings) is H5's.
- The refusal reaches the host as a gRPC `InvalidArgument` status with a `BadRequest` detail, not as a `*settings.ValidationError`; the host reads the detail and builds the error from the change's own fields. Its reason is the SDK's fixed text, never the validator's own message (K's `Invalid image`).
- A plugin that is not running refuses a change (the plan allowed storing it for later): see above.
- One type, `ConnectionView`, for the result of a change and the read; there is no `OverrideResult` and no `Dropped`.

## Dev tools

Kept in `~/Notes/omniview/ns-h4-proof/`, not in the repository: `h4probe.go.txt` (the probe binding; its registration is the one line of `main.go.probe.patch`), `h4plant-main.go.txt`, `strict-validator.patch` (the plugin's one-line change for the strict binary), `run.mjs` (one Node shell through the UI, with kubectl), `step.mjs` and `call.mjs` (bound calls through `/wails/runtime`), `proof.sh`, `proof2.sh` and `proof3.sh` (the run above, with `proof.log`, `proof2.log`, `proof3.log`), `mutants.py` (the 48 mutants, `mutants.out`), `kind.yaml`. The probe, the strict binary and the mutants ran in scratch copies; the tree is as committed.
