# Status: PERF-list (why a resource list loads slowly in the new UI, measured with wkperf)

- Agent: LoadLabPerfProfile. Part of the stale-data investigation (`fix/list-stale-data-indicator`): the page must not lose its rows while it is stale, and a list of a 1,000-Pod cluster must arrive sooner.
- Worktree: host `~/Repos/omniviewdev/workspaces/stale-data-20261207/omniview`, branch `fix/list-stale-data-indicator` (`origin/main` `fbd850768`). Builds and runs of the profiled app were made in scratch copies under `/tmp` (`/tmp/perf-host`, `/tmp/perf-k8s`, `/tmp/perf-run`), never in the shared trees.
- Plugin: `~/Repos/omniviewdev/workspaces/stale-data-20261207/kubernetes`, `origin/feature/ui-next` `97a6b4f2`, built read-only from `git archive`.
- Report with the numbers, commands and evidence: `~/Repos/omniviewdev/workspaces/stale-data-20261207/evidence/perf-report.md`.

## Does the new UI have what wkperf needs?

No. Nothing of it is on `main`: the opt-in profiling probe (the `OMNIVIEW_WKPERF_*` controls, the trace and Go listener, the native macOS Inspector bridge and the page probe) lives on the unmerged branch `feat/wkperf-native-capture` (three commits on `149936b08`, 275 commits behind `main`), and that branch wired only `ui/main.tsx` and an older `ui-next/main.tsx`. The old shell's own perf hook (`ui/features/perf/startup.ts`, `DiagnosticsClient.ReportStartupReady`) feeds `scripts/perf/coldstart.sh`, which the new UI does not call; it is not what wkperf reads.

What wkperf reads from the host, and where it comes from now:

| Need | Source | State before this row |
|---|---|---|
| WebKit Timelines of the real WKWebView | the native Inspector bridge (`wkperf_inspector_darwin.{go,m}`, `wkperf_inspector_frontend.js`), development profile on a cgo desktop build only | absent |
| Go CPU, heap, goroutine, trace of the host | the probe's loopback listener (`OMNIVIEW_WKPERF_READY`; bearer token; `internal/wkperf/capture.go`); the host's own pprof (`developer.pprof_enabled`) exists on `main` and is not what the recorder attaches to | listener absent; own pprof present, no page shows it in the new UI (the old footer's `HostProfilingIndicator` does) |
| The page's marks and Wails call stages | `internal/wkperf/boot.js` (injected into the HTML) + `ui-next/perf/wkperf.tsx` | absent |
| MCP | not needed: `wkperf mcp` and `wkperf-wails investigate --stdio` are read-only servers over recordings; the host's MCP relay (`internal/mcprelay`, `ui/hooks/mcp`) is the AI-tools relay and has nothing to do with profiling | n/a |

Ported: the three commits, merged by hand into current `main` (`main.go`, the audit policy and `ui-next/main.tsx` conflicted; the rest applied). The page's side moved into the new tree (`ui-next/perf/wkperf.tsx`) instead of a shared `internal/wkperf/client.ts`, so `ui-next/` stays under its own lint, the React Compiler gate and the tree boundary; the old shell is not touched. The recorder, the listener, the profiling binding, the page hook and the bridge are compiled only by the profiling build (`task build:wkperf`: the `wkperf` Go tag, `OMNIVIEW_WKPERF=1` for the frontend; the bridge also needs `darwin && cgo && !production && !server`); every other build carries inert stubs. `OMNIVIEW_WKPERF_*` is consumed by the statement after `shellenv.RememberLaunchEnvironment()`, which stays the first statement of `main` (`main_launch_environment_test.go`), and before anything starts a child. The launch record keeps the controls and no terminal inherits them from it: `OMNIVIEW_*` is host-private (`shellenv.HostPrivate`; `TestTerminalEnvironmentDropsTheProfilingControlsTheLaunchRecordHolds`).

## Result

Surface: the real native window (macOS 27.0.1 arm64, WKWebView), the Kubernetes plugin from `feature/ui-next`, the 1,029-Pod load lab. **Not** the old shell, not server mode.

- The probe works end to end on that surface (8 s capture: `webkit.json`, `events.ndjson` marks, Go profiles; `wkperf analyze` reads it).
- Recordings of list loads under load failed: the recorder lost the Inspector socket 21 to 26 s after the script started in 3 of 3 runs (machine load 63 to 139; cause not found, see the report). No WebKit timings of a list load exist yet.
- Measured, and clean of the load: a revisit of a list completes in 16 to 23 ms and shows the stale banner for 9 to 15 ms; opening Deployments delivers 10,602,624 bytes in 5 events for 1,002 objects against 6,029,837 bytes of API JSON; the host spent 8.1 s of CPU in a 150 s run and the plugin 0.53 s in 80 s; `JSON.parse` of the payload is about 14 ms.
- Cold loads (17 to 40 s to rows) are not attributable: the lab's API server answered `/readyz` in 6 to 10 s while the Docker VM ran at 1,600 % CPU. No performance fix was made.

## Log

- 2026-12-07: read AGENTS.md, `wkperf`, `wkperf-wails`, `wkperf-omniview` docs and code; found the probe is not on `main`.
- 2026-12-07: ported the probe to current `main` in a scratch copy: `go test ./internal/wkperf ./internal/instance ./internal/auditgate` and the root audit tests pass, `node --test internal/wkperf/boot.test.mjs` passes, `task bindings` regenerates only `internal/wkperf/{index,models,service}.ts`, `tsc -p tsconfig.app.json`, eslint on `ui-next/perf` and `ui-next/main.tsx` clean; the root package also compiled with `-tags server,ui_next`.
- 2026-12-07: ran the real surface: native macOS dev build (`-tags ui_next`, no `production`), the Kubernetes plugin from `feature/ui-next` installed, a development profile (hand-made workspace manifest, `.workspace-owner.json` and trusted artifact evidence), `wkperf-wails record --webkit --duration 8s`: `webkit.json`, `events.ndjson` (marks `js.react.render.request` 136 ms, `js.react.layout.commit` 142 ms, `js.paint.first-contentful-paint` 224 ms), Go profiles.
- 2026-12-07: the load lab was down (11 containers `Exited (137)`); started with `docker start` on the lead's instruction and left running; it took about 15 minutes to settle.
- 2026-12-07: three launched recordings of the connect-and-switch workload (`evidence/perf-harness/workload-switch.js`) lost the Inspector socket; the marks, the Go profiles and the IPC spy gave the numbers in the report.

## Backend catalog

- WIRE, plugin SDK + plugin + host: the list snapshot carries whole objects. `backend/pkg/plugin/resource/source_view.go:826` (`emitLoop`) emits them; 1,002 Deployments are 10.6 MB, 1.76 times the API's JSON. Interim in the UI: none. A list representation of the table's fields would cut it by an order of magnitude; the detail page reads the full object.
- TANGENTIAL, runtime: `Catalog` (152 KB) is fetched on every page open (`packages/omniviewdev-runtime/src/hooks/resource/useResourceTypes.ts`); cache by catalog revision.
- TANGENTIAL, plugin SDK: `wireBudget.walkFields` re-walks every received message (0.56 s of the host's 8.1 s); with `sourceSession.receive` (1.83 s) and large-buffer allocation it is the host's remaining load cost (`docs/performance-profiling-2026-11-02.md`, "Further profile-backed candidates").

## Dev tools

- `wkperf` v0.7.1 and `wkperf-wails` (private companion, `~/Repos/omniviewdev/wkperf-wails`, `go build -mod=vendor ./cmd/wkperf-wails`), built into `/tmp/perf-tools/bin`.
- `evidence/perf-harness/`: `evalpage.mjs` (evaluates JavaScript in the profiled page through the native bridge; needs `OMNIVIEW_WKPERF_INSPECTOR_ALLOW_SCRIPT=1`), `workload-switch.js` (connect, then Pods, Deployments, ReplicaSets and back, with marks), `spy.js` (counts and sizes Wails calls and events), `switch.js`, `run-capture.sh` (a recorded run with the plugin's pprof beside it), `call-ids.json` (Wails method ID to name), `perfartifact.main.go.txt` (records the artifact evidence a development profile needs for a plugin), `workspace.json.example`.
- A hand-made development profile: `workspace.json` (schema 1, development profile, one `omniview` repository entry), `<HOME>/.omniview-dev/profiles/<uuid>/.workspace-owner.json` (`{"schemaVersion":1,"workspaceID":"<uuid>"}`, mode 0600, directory 0700: without it the host exits `development profile namespace is not owned by this workspace`), the plugin archive unpacked into `<HOME>/.omniview-dev/profiles/<uuid>/state/plugins/kubernetes` plus the trusted artifact evidence (without it: `plugin kubernetes has no trusted fixed-SDK artifact evidence`), a dev bundle from `build/darwin/Info.dev.plist`, and a short HOME (`/tmp/h`: the plugin's unix socket path must stay under 104 characters).

## Not verified

- The Windows and Linux stubs were not built.
- golangci-lint on the changed lines, `pnpm lint:ui-policy`, `pnpm test`, the kit `verify`, the CI probes and the host cluster check (`scripts/ui-next-pods`) were not run.
- No WebKit timings of a list load; no cold-start attribution; no after-measurement (no fix).
