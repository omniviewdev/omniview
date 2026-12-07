# Reactive settings: subsystems react to setting changes

Owner's symptom: changing the Kubernetes `kubeconfigs` setting did not re-run connection discovery. Nothing in the SDK or the host let a subsystem react to a setting change.

## Findings

- Plugin settings are stored by the host (`internal/settings/store`) and committed to the running plugin through the settings stream (`Service.Commit` -> `settings.controller.CommitSettings` -> plugin `CommitSettings`). The plugin kept its values in its provider, where only `RegisterChangeHandler(category, fn)` existed: one handler per category, no old values, no key filter, nothing for the host.
- Discovery ran in two places only: once when the plugin started (`LoadConnections`) and on a file event of the watch (`WatchConnections`, which read `kubeconfigs` once and never again). The Kubernetes setting also said `RequiresRestart`.
- The window already follows `<plugin>/connection/sync`; it needed nothing.

## What changed

- SDK (plugin-sdk PR "feat(settings): reactive settings, subscriptions and declared effects"): `Provider.Subscribe`, `settings.Watch`, a debounced ordered notifier, `Setting.Effects`, `EffectConnectionDiscovery`; docs in `docs/reactive-settings.md`.
- Host: `settings.Reactive` (`Subscribe`, `SubscribeEffect`) on the plugin settings controller. Each run of a plugin is a generation. A commit records the values it persisted, then publishes the difference between the values in effect and the values subscribers last saw, under one lock, so commits that return out of order still end on the final value; a commit of an ended generation records and publishes nothing. The values handed to a plugin at start are a baseline (set before the plugin is marked hydrated) and tell nobody. `settingseffects.Wire` runs the effects; `connections.discovery` calls the new `RediscoverConnections`, which loads the connections again, publishes them and emits `<plugin>/connection/sync`; a failed discovery keeps the retained inventory listed and tells the windows. The handlers of a plugin end, and are awaited, when it stops.
- Kubernetes plugin: `kubeconfigs` declares `EffectConnectionDiscovery` and no longer says `RequiresRestart`; the file watch subscribes before it reads the setting, follows it, and sends a snapshot when it changes, so a host from before the effect rediscovers too.

## Backend catalog

| Class | Where | What | Evidence | Interim in the UI |
|---|---|---|---|---|
| WIRE | plugin SDK `proto/v1/settings/settings.proto` | Two optional fields: `Setting.effects = 14` and `SettingsValues.baseline = 3`. Backward compatible both ways (a plugin on the previous SDK declares no effects; a previous host sends no baseline flag and the plugin tells its subscribers once at start). Contract tests: `pkg/v1/settings/reactive_wire_test.go`. Batch with the next cohort bump (B-13): the descriptor digest gate must see these fields. | plugin-sdk PR "feat(settings): reactive settings, subscriptions and declared effects" | none needed |

## Measured (native WebKit, dev workspace, real kubeconfig `~/.kube/config` plus a second file with one context)

- Connection list after the Enter key in Settings until the row is on screen, 10 changes (5 adds, 5 removes), median 388 ms, range 299 to 483 ms. This includes the MCP round trip of the click (about 40 ms), the 100 ms debounce, the discovery call and the window's own 100 ms coalescing.
- Related changes: 10 changes gave 10 `kubernetes/connection/sync` events, one each.
- Unrelated changes (Shell, Node shell image): 2 commits gave 2 `settings/changed` events and 0 `kubernetes/connection/sync` events.
- A connected connection whose kubeconfig path is removed is retired and leaves the list; the other connections stay as they were.
