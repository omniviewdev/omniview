# Status: PERF-list (why a resource list loads slowly in the new UI, measured with wkperf)

- Agent: LoadLabPerfProfile. Part of the stale-data investigation (`fix/list-stale-data-indicator`): the page must not lose its rows while it is stale, and a list of a 1,000-Pod cluster must arrive sooner.
- Worktree: host `~/Repos/omniviewdev/workspaces/stale-data-20261207/omniview`, branch `fix/list-stale-data-indicator` (`origin/main` `fbd850768`). Builds and runs of the profiled app were made in scratch copies under `/tmp` (`/tmp/perf-host`, `/tmp/perf-k8s`, `/tmp/perf-run`), never in the shared trees.
- Plugin: `~/Repos/omniviewdev/workspaces/stale-data-20261207/kubernetes`, `origin/feature/ui-next` `97a6b4f2`, built read-only from `git archive`.
- Report: `~/Repos/omniviewdev/workspaces/stale-data-20261207/evidence/perf-report.md`.

## Does the new UI have what wkperf needs?

No. Nothing of it is on `main`: the opt-in profiling probe (the `OMNIVIEW_WKPERF_*` controls, the trace and Go listener, the native macOS Inspector bridge and the page probe) lives on the unmerged branch `feat/wkperf-native-capture` (three commits on `149936b08`, 275 commits behind `main`), and that branch wired only `ui/main.tsx` and an older `ui-next/main.tsx`. The old shell's own perf hook (`ui/features/perf/startup.ts`, `DiagnosticsClient.ReportStartupReady`) feeds `scripts/perf/coldstart.sh`, which the new UI does not call; it is not what wkperf reads.

What wkperf reads from the host, and where it comes from now:

| Need | Source | State before this row |
|---|---|---|
| WebKit Timelines of the real WKWebView | the native Inspector bridge (`wkperf_inspector_darwin.{go,m}`, `wkperf_inspector_frontend.js`), development profile on a cgo desktop build only | absent |
| Go CPU, heap, goroutine, trace of the host | the probe's loopback listener (`OMNIVIEW_WKPERF_READY`; bearer token; `internal/wkperf/capture.go`); the host's own pprof (`developer.pprof_enabled`) exists on `main` and is not what the recorder attaches to | listener absent; own pprof present, no page shows it in the new UI (the old footer's `HostProfilingIndicator` does) |
| The page's marks and Wails call stages | `internal/wkperf/boot.js` (injected into the HTML) + `ui-next/perf/wkperf.tsx` | absent |
| MCP | not needed: `wkperf mcp` and `wkperf-wails investigate --stdio` are read-only servers over recordings; the host's MCP relay (`internal/mcprelay`, `ui/hooks/mcp`) is the AI-tools relay and has nothing to do with profiling | n/a |

Ported: the three commits, merged by hand into current `main` (`main.go`, the audit policy and `ui-next/main.tsx` conflicted; the rest applied). The page's side moved into the new tree (`ui-next/perf/wkperf.tsx`) instead of a shared `internal/wkperf/client.ts`, so `ui-next/` stays under its own lint, the React Compiler gate and the tree boundary; the old shell is not touched. The bridge is compiled only for `darwin && cgo && !production && !server`; production and server builds carry the stubs.

## Log

- 2026-12-07: read AGENTS.md, `wkperf`, `wkperf-wails`, `wkperf-omniview` docs and code; found the probe is not on `main`.
- 2026-12-07: ported the probe to current `main` in a scratch copy: `go test ./internal/wkperf ./internal/instance ./internal/auditgate` and the root audit tests pass, `node --test internal/wkperf/boot.test.mjs` passes, `task bindings` regenerates only `internal/wkperf/{index,models,service}.ts`, `tsc -p tsconfig.app.json`, eslint on `ui-next/perf` and `ui-next/main.tsx` clean.
- 2026-12-07: ran the real surface: native macOS dev build (`-tags ui_next`, no `production`), the Kubernetes plugin from `feature/ui-next` installed, a development profile (hand-made workspace manifest + `.workspace-owner.json`), `wkperf-wails record --webkit --duration 8s`: `webkit.json`, `events.ndjson` (marks `js.react.render.request` 136 ms, `js.react.layout.commit` 142 ms, `js.paint.first-contentful-paint` 224 ms), Go profiles; `wkperf analyze` reads it.

## Dev tools

- `wkperf` v0.7.1 and `wkperf-wails` (private companion, `~/Repos/omniviewdev/wkperf-wails`, `go build -mod=vendor ./cmd/wkperf-wails`), built into `/tmp/perf-tools/bin`.
- `/tmp/perf-run/evalpage.mjs`: evaluates JavaScript in the profiled page through the native bridge (needs `OMNIVIEW_WKPERF_INSPECTOR_ALLOW_SCRIPT=1`); used to find the page's controls and to read its results.
- A hand-made development profile: `workspace.json` (schema 1, development profile, one `omniview` repository entry), `<HOME>/.omniview-dev/profiles/<uuid>/.workspace-owner.json` (`{"schemaVersion":1,"workspaceID":"<uuid>"}`, mode 0600, directory 0700: without it the host exits `development profile namespace is not owned by this workspace`), the plugin archive unpacked into `<HOME>/.omniview-dev/profiles/<uuid>/state/plugins/kubernetes`, and a dev bundle from `build/darwin/Info.dev.plist`.

## Not verified

- The Windows and Linux stubs were not built; only the darwin cgo build and the `server`-tag compile of the root package were run.
