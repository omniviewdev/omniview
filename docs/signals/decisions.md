# Signals: decisions

The open questions of the telemetry frame plan ("09 Telemetry frame implementation plan", section "Open questions"), with
the state each one has on the day S0 was built. "Decided" means Joshua answered it. "Proposed" means the plan's own
proposal stands and nothing waits on it being confirmed, except where the row says so. "With Joshua" means it is still
undecided: S0 records the proposal and builds nothing on it.

| # | Question | State | Answer |
|---|----------|-------|--------|
| 1 | Name the capability "signals" or use "telemetry"? | Proposed | "signals". Renaming `internal/telemetry`, the SDK's `pkg/telemetry`, the runtime's `src/telemetry` and a settings category costs more than it saves, and "signals" is OpenTelemetry's own word. |
| 2 | Columnar JSON or Apache Arrow to the window? | Proposed | Columnar JSON with grid and delta time encoding. Wails carries text, so Arrow would travel as base64. The window-JSON rows of [budgets.md](budgets.md) are the numbers that decide whether to revisit. |
| 3 | Which chart library for `TimeSeriesChart`? | Proposed | uPlot, wrapped by the kit so the library never reaches plugin code. |
| 4 | The Grafana builtin switches to signals in S5, before the flip; the old UI loses Grafana-sourced metrics until then. | Proposed | Accept it. Only development builds run the old UI now. Two implementations in the builtin are ruled out by the no-compat rule. |
| 5 | Severity detection at the provider or in the host? | **With Joshua** (proposed) | In the SDK's log reader, with `DetectSeverity` reading the first 256 bytes and a level key anywhere. S0 builds nothing on it: `DetectSeverity` does not exist, so its row in [budgets.md](budgets.md) is "not measurable". |
| 6 | Should Kubernetes warning events outlive the cluster's hour? | Proposed | Yes, as the graph plan's work: the k8s plugin feeds warning events into graph history through its existing ingest. Signals adds no recorder or store. |
| 7 | Do logs need a server-side text filter for the window? | Proposed | Only for agents and headless reads (`omniview/signals.logs.read.v1`). The window keeps its bounded client search (MNR-L4). |
| 8 | One frame per series, or a long layout with many series? | Proposed | One frame per series for series; the "numeric long" layout for current values. |
| 9 | How much may an agent ask for? | Proposed | 24 hours for metrics and events, 1 hour for logs; a log tail of 200 by default and 2,000 at most per page, with a cursor; a step that keeps a series under 64 points in the default rendering. |
| 10 | Do traces belong in the frame? | Proposed | Not now. A trace kind can be added later as type version 1.1. |
| 11 | Where does the poller live when two windows ask for one series at different steps? | Proposed | One poller per step. The hub serves a coarser step from a finer poller only when the source opted in to range reuse. |
| 12 | Where does the datasource settings screen go in ui-next? | Proposed | Wherever the UI placements plan puts plugin settings (its U9 `Category.Page` entry). |
| 13 | What replaces the legacy node, namespace and cluster Prometheus panels? | Proposed | Owner recipes, added only when a new UI view draws them. |
| 14 | May a plugin's UI still feed the logs panel directly? | Proposed | No. A plugin serves a logs stream from its backend so search, agents and checks see the same lines through one path. |
| 15 | How do stream payloads reach the window? | **With Joshua** (proposed) | A small notice event (session, seq, size) goes out as now; only the owning window fetches the payload, encoded once, from a host asset handler. Payloads of 8 KiB or less stay inline. The proposal is gated by an A/B run of the logs comparison suite, so S0 builds the suite and nothing on the proposal. The host-to-window rows in [budgets.md](budgets.md) hold the per-window cost it rests on. |
| 16 | Should the kit's log buffer get the runtime's 32 Mi character cap? | **With Joshua** (proposed) | Yes: the kit's ring caps at 100,000 lines only, so long lines can hold a large amount of memory in the window. S0 builds nothing on it. |
| 17 | Is the caller an `invocation.Principal` with six kinds, read through `access.Reach`? | Decided Dec 14 (Joshua) | Yes. Signals keeps no caller, scope or policy type of its own (decision D2). |
| 18 | Do the four agent reads take the ids `omniview/signals.<verb>.v1`? | Decided Dec 14 (Joshua) | Yes. MCP names `omniview_signals_catalog`, `omniview_signals_query`, `omniview_signals_logs_read`, `omniview_signals_events_list` (decision D1). |
| 19 | Is the frame's severity scale the one vocabulary for log and event severity across the plans? | Decided Dec 14 (Joshua) | Yes. The scale (trace, debug, info, warning, error, fatal) is the only stored severity; the placements plan's `Severity` stays a drawing type over the theme's status roles and the kit's `formatSeverity` maps one onto the other. |

## The listeners of the per-line plugin log event

The pluginlog manager emits one Wails event per plugin process log line, named `plugin/process/log`
(`backend/pkg/plugin/events.go:101`, `EventProcessLog`, registered at `events.go:39`). It is emitted from
`backend/pkg/plugin/manager.go:671-672` through `pluginLogMgr.OnEmit`, and only while a window has subscribed
(`PluginLogManager.Subscribe`, a reference count per plugin). The audit gateway lets the remote browser receive it
(`internal/auditgate/policy.json:530`, `docs/development-audit-gateway.md:78,125`). The OpenTelemetry sink
(`OnRemote`) is separate and does not use the event.

| Where | Listener | Notes |
|-------|----------|-------|
| old `ui/` | `ui/features/pluginlogs/wailsBridge.ts:13`, `Events.On('plugin/process/log', ...)` | Started by `initPluginLogBridge()` at `ui/App.tsx:13-14`. Re-emits on `pluginLogChannel` (`ui/features/pluginlogs/events.ts`, `onPluginLog`). |
| old `ui/` | `ui/providers/BottomDrawer/containers/LogViewer/sources/pluginLogSource.ts:35`, the `onPluginLog` subscriber | The only consumer of the channel: the bottom drawer's plugin log viewer. |
| ui-next | none | No `Events.On`, `windowService.on` or runtime hook listens for it. `packages/omniviewdev-runtime/src/bindings/events/index.ts:199` exports the generated name constant `PluginProcessLog`, and `api.ts:43` exports the `PluginLogManager` service, with no importer in `ui-next/`, `packages/kit/src` or `packages/omniviewdev-runtime/src`. |
| Kubernetes plugin (`feature/ui-next`) | none | No reference. |

Consequence for S7 and S10: the event cannot be deleted while old `ui/` is shipped, because its bottom drawer still
listens. S7 leaves the event, its registration and the `Subscribe` reference count alone; the deletion belongs to the
old-app removal (S10), together with `ui/features/pluginlogs`.
