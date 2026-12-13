# Native WKWebView profiling of the new UI's Pods list: the BEFORE rig and its smoke capture

Worktree `/Users/joshuapare/Repos/omniviewdev/worktrees/ui-next-table-columns`, branch `ui-next-table-columns`, host base `9b0c1155b` (`origin/main`). Written 2026-12-13.
This file sits in `bench/table/results/`, which is git-ignored. The committed part of the rig is `bench/table/native/` (the headers of its files carry the same recipe).

## 1. Result

- Native profiling of the real WKWebView works end to end: a dev-profile Omniview bundle of the new UI with the profiling probe, the Kubernetes plugin built from `origin/feature/ui-next`, a kind cluster with 535 Pods, `wkperf-wails record --webkit --script`, and a workload that opens Pods, scrolls it vertically (5 s) and horizontally (5 s) and sweeps the native window width (re-plans the table's widths).
- It did **not** work as shipped. The probe's Inspector bridge lost the recorder's socket about 25 s into every recording (the failure `docs/ui-next/status/FLK.md` and `PERF-list.md` met and left "not investigated"). Root cause found (section 5, F1): WebKit's own Inspector frontend turns on the **Screenshots** instrument, and the page then spends most of its main thread encoding a PNG at every composite. A patch of 28 added lines (code and comment) to the bridge's frontend script (`bench/table/native/inspector-no-screenshots.patch`, applied to the tree for the build only) removes it. With it: three recordings completed (exit 0, `webkit_workload: covered`; 25.5 s each in the last two).
- The same finding says the "WebContent about 90 % CPU in step windows is the recorder's own cost" [INFERENCE in FLK.md] was right and has a cause: 90.1 % of WebContent in the first 24 s with Screenshots, 71.9 % on an idle page, against 18.6 % with them off while scrolling and resizing. **Every native wkperf number taken before this patch (FLK M1, PERF-list) was taken with that load on.**
- One smoke capture proves the recipe (section 4). It is n = 1: not a measurement, no spread.

## 2. What was used

| | |
|---|---|
| Machine | Apple M5 Max (18 cores), macOS 27.0.1 (26A434), display 5120 x 1440 at devicePixelRatio 1; window at start 1919 x 1079; shared with other agents |
| Host | worktree HEAD `9b0c1155b`; built at 14:31 with `inspector-no-screenshots.patch` in the tree for the build only; the tree then held only `bench/` and `docs/` changes of other agents (no `packages/`, `ui-next/` or Go change): `/tmp/ntc/host-build-tree.txt` (for this binary rebuilt by hand from the build log's closing `git status`; `stage.sh build` writes it itself from now on), copied into every capture's `run/provenance.json`. Binary sha-256 `d94fa464d85e...`. First build (no patch) 1 min 18.8 s, patched rebuild 48.4 s. React is the production build; the host bundle is not minified (`vite build --minify false --mode development`), the plugin's bundle is minified |
| Plugin | `origin/feature/ui-next` = `ce3e20e77b7bf85dc94d195163565f0d930ba215` ("Re-vendor host packs at f05022a6e (#394)"), version 0.21.2, plugin-sdk v0.41.0, `hack/package.sh` for `darwin_arm64` in a scratch directory from `git archive` (21 s). `~/Repos/omniviewdev/worktrees/native-k8s` is clean (ignored build outputs only) but detached at `63113e8c`, **one commit behind** `origin/feature/ui-next`; it was only read, never built in or edited |
| Cluster | kind `ov-resource-visual-fixture` (context `kind-ov-resource-visual-fixture`, Kubernetes v1.34.0, one node, up 9 days): 535 Pods: 504 `Pending` and 8 `PerfWaiting` in `fixture-perf`, 8 in `kube-system`, 15 others `Running`. Static: no churn during a capture. The bench corpus cluster `ui1a3-table` (5,025 Pods) existed at 14:00 and was deleted by BaselineBench after its export (gone by 14:08); `kind-kind` has 20 Pods; the load lab is stopped |
| Tools | `wkperf v0.7.1-0.20261123200125-47a8bf2d8967` and `wkperf-wails` (repo `c13708e`, vendored engine) built into `/tmp/perf-tools/bin` (1.2 s and 2.6 s) |
| Go / Node / pnpm / task | go1.27.4, v26.12.0, 12.14.0, 3.45.5 |

## 3. Recipe

Everything runs from the worktree root. State lives in `/tmp/ntc` (stage) and `/tmp/n` (the app's HOME, replaced on every run).

```sh
cd /Users/joshuapare/Repos/omniviewdev/worktrees/ui-next-table-columns

# 1. the recorders (seconds, once)
mkdir -p /tmp/perf-tools/bin
(cd ~/Repos/omniviewdev/wkperf       && GOWORK=off GOTOOLCHAIN=local go build -o /tmp/perf-tools/bin/wkperf .)
(cd ~/Repos/omniviewdev/wkperf-wails && GOWORK=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go build -mod=vendor -o /tmp/perf-tools/bin/wkperf-wails ./cmd/wkperf-wails)

# 2. the profiling host: `OMNIVIEW_WKPERF=1 OMNIVIEW_UI=next task darwin:build DEV=true EXTRA_TAGS=wkperf` (= `task build:wkperf UI=next`), with the bridge patch in the tree for
#    the build only, and the files the build regenerates discarded afterwards (about 1 to 1.5 min; the one step to repeat after a change to the kit or the host UI)
bench/table/native/stage.sh build

# 3. the rest of the stage (about 20 s): dev-profile bundle from bin/Omniview, the plugin from PLUGIN_REF, the HOME template (owner marker, plugin, artifact evidence, kubeconfig)
KIND_CLUSTER=ov-resource-visual-fixture bench/table/native/stage.sh all
#    defaults: PLUGIN_REPO=~/Repos/omniviewdev/worktrees/native-k8s  PLUGIN_REF=origin/feature/ui-next  NTC_STAGE=/tmp/ntc   (KUBECONFIG_FILE=<file> instead of KIND_CLUSTER for any kubeconfig)
#    after a change to the kit only:  stage.sh build && stage.sh bundle && stage.sh provenance

# 4. one capture (about 45 s). Read `uptime` first; the app opens a window in front, resizes it, and must stay visible: do not touch the machine
uptime
bench/table/native/run.sh <tag> --duration 40         # -> bench/table/results/<tag>/ ; the tag must be new

# 5. read it
cat bench/table/results/<tag>/phases.txt              # phase windows, the page's own frame numbers, the Timeline's numbers per window
cat bench/table/results/<tag>/analyze-brief.txt       # wkperf analyze --ai=false --brief --max-bytes 8000 of the whole recording
node bench/table/native/phases.mjs bench/table/results/<tag> --analyze      # wkperf analyze --brief of every phase window -> phase-<name>.txt
/tmp/perf-tools/bin/wkperf query bench/table/results/<tag>/webkit.json metrics 'cadence.composite.*' --from 5.91 --to 10.93 --format json
/tmp/perf-tools/bin/wkperf analyze bench/table/results/<tag>/webkit.json --ai=false --brief --sourcemap /tmp/ntc/home-template/.omniview-dev/profiles/<uuid>/state/plugins/kubernetes/assets   # names in the plugin's bundle

# 6. trying a workload on a live app (no recorder): the app alone with the Inspector's script switch on, then evaluate scripts in its page
bench/table/native/run.sh --hold                                       # prints the pid and the endpoint file
node bench/table/native/evalpage.mjs /tmp/ntc/run/inspector.url bench/table/native/pods.wkperf.js     # the same wrapper as --script; prints what the script returns
kill <pid>                                                             # the recorded pid only

# 7. clean up when the work is done
id=$(jq -r .workspaceID /tmp/ntc/ws/workspace.json)       # read the id before /tmp/ntc goes
rm -rf /tmp/ntc /tmp/n ~/Library/WebKit/dev.omniview.workspace.$id ~/Library/Caches/dev.omniview.workspace.$id
```

What `stage.sh` / `run.sh` do that a manual run needs (each was a failure before it was handled):

| Need | How it is met |
|---|---|
| A development profile: `OMNIVIEW_WORKSPACE_FILE` to a `workspace.json` (schema 1, kind `development`, one `omniview` repository). Without one a `-dev` build refuses to start | `ensure_workspace` writes it once (UUID kept, so the bundle id `dev.omniview.workspace.<uuid>` and WebKit's store identity are stable across rebuilds) |
| `development profile namespace is not owned by this workspace` | `<HOME>/.omniview-dev/profiles/<uuid>/.workspace-owner.json` `{"schemaVersion":1,"workspaceID":"<uuid>"}` (0600, directory 0700) |
| `plugin kubernetes has no trusted fixed-SDK artifact evidence` | `<profile>/runtime/artifacts/kubernetes.json`, schema 4 published-SDK record: `sdk` = plugin-sdk module, the plugin's declared version and the two checksums from the plugin's `go.sum` (the host admits only the checksums it reviewed: `internal/devsdk/policy.go` has v0.41.0), `capability: state-root-v1`, and the sha-256 of the installed `bin/plugin`. Written with `jq` and `shasum`; no scratch Go tool is needed |
| The plugin installed as its archive lays it out | `tar -xzf kubernetes-darwin_arm64.tar.gz -C <profile>/state/plugins/kubernetes` |
| A `.app` bundle with the workspace's bundle id | `build/darwin/create-dev-bundle.mjs` `createDevBundle()` (renders `Info.dev.plist`, ad-hoc signs), imported directly; a `ditto` copy of the bundle runs too (`NTC_APP`) |
| `bind: invalid argument`, the plugin "did not start" | the HOME must be **very short**: the plugin socket is `<HOME>/.omniview-dev/profiles/<uuid>/runtime/tmp/plugin<up to 10 digits>` (103 bytes at most) and macOS resolves `/tmp` to `/private/tmp`: `/tmp/n` is the longest that always fits (`/tmp/ntch` failed on the first try). `run.sh` checks the worst case and refuses a longer HOME; it never removes a HOME without its `.ntc-home` marker |
| State that survives between runs | HOME is rebuilt from the template on every run; WebKit's store of the bundle id (local storage, IndexedDB) is under the real `~/Library/WebKit/dev.omniview.workspace.<uuid>` whatever HOME is, so `run.sh` removes that and the matching `~/Library/Caches` directory too (only those two, named for this workspace's own id) |
| `task build:wkperf` leaves the tree dirty | it regenerates `build/darwin/icons.icns`, `build/windows/icon.ico`, deletes `dist/.gitkeep`, rewrites three runtime bindings (`events/index.ts`, `eventcreate.ts`, `eventdata.d.ts`) and adds `internal/wkperf/` bindings; `stage.sh build` restores exactly those paths, and only if they were clean when it started |
| The recorder lost the Inspector socket 25 s in | the bridge patch (F1) |

## 4. The workload and the smoke capture

`bench/table/native/pods.wkperf.js`: an async function body (the recorder wraps it in `(async () => { ... })()` and gives it 60 s). `run.sh` puts `const NTC = { connection }` in front of it. Its phases, on the 535-Pod list (28 px rows, 15,005 px of scroll height, 40 rows mounted):

| Phase | What it does |
|---|---|
| prelude | presses the plugin's row, its connection, the Workloads group, then Pods (a person's four presses) |
| `open` | the press on Pods until its first rows are in the DOM |
| `vscroll` | 2 s warm-up, then 5 s of the table's scroll region at 1,200 px/s (the table bench's W0 and budget B2), a write of `scrollTop` in every animation frame; turns round at the ends |
| `hscroll` | the window made 1100 px wide through the Wails runtime's `Window.SetSize` (a `fetch` of `/wails/runtime`, object 6 method 33; `Size` is 37; checked against `node_modules/@wailsio/runtime/dist/window.js`): the table (minimum 1,364 px) then scrolls sideways by 600 px; 1.5 s warm-up, then 5 s at 600 px/s |
| `sweep` | the window width from 1100 up to the starting 1919 and back in 32 px steps (53 native resizes), each step: `SetSize`, wait until `innerWidth` shows it, two frames, 60 ms. The closest native analogue of a column-edge drag: every step re-plans every column width |

Marks (`window.__omniviewWKPerf.mark`, numbers only, at most 8 per mark) and Timeline windows are listed in the script's header. Per phase the script keeps its own frame statistics (`ntc.<phase>.stats`: frames, p50/p95/p99/max between animation frames, frames over 20 ms, "frame work" as in the table bench, pixels travelled; the sweep adds step latencies) from its own `requestAnimationFrame` loop, so a capture whose Timeline export is lost still has numbers. Each measured window is also a `console.profile('ntc.<phase>')` pair, the one thing the recorder keeps as an interval marker.

### Smoke capture `bench/table/results/native-smoke/`

`bench/table/native/run.sh native-smoke --duration 40`, 2026-12-13 14:40:20, `uptime` before: load averages 6.14 6.88 8.96; after (14:41): 7.54 7.17 8.97. Recorder exit 0, `webkit_workload: covered`, recording 25.5 s, `webkit.json` 10 MB. Ran beside BaselineBench's `base15-webkit-w0` timing run (see section 7).

Phase windows and the page's own numbers (ms between animation frames, from the script's loop):

| phase | window (s from recording start) | frames | p50 | p95 | p99 | max | over 20 ms | frame work p95 | other |
|---|---|---:|---:|---:|---:|---:|---:|---:|---|
| open | 0.32 – 0.51 | | | | | | | | first rows after 184 ms (256 of 535 rows, 40 mounted); all 535 rows 446 ms after the press (dry run of the final script; the capture's script measured to "settled", 3,421 ms) |
| vscroll | 5.91 – 10.93 | 300 | 17 | 19 | 19 | 20 | 0 | 5 | 5,981 px travelled |
| hscroll | 14.10 – 19.11 | 300 | 17 | 19 | 19 | 19 | 0 | 2 | 2,975 px travelled |
| sweep | 19.27 – 24.03 | 285 | | 19 | | | 2 | | 53 steps; the page sees the new width after p95 11 ms; a step (call, width seen, two frames) p50 23, p95 39, max 41 ms |

The Timeline's own numbers for the same windows (`phases.mjs --metrics`, from `wkperf query metrics --from --to`):

| | open | vscroll | hscroll | sweep |
|---|---:|---:|---:|---:|
| composite events | 8 | 300 | 300 | 285 |
| composite cadence p50 / p95 / max ms | 14.3 / 17.0 / 17.2 | 16.8 / 21.2 / 24.3 | 16.5 / 19.0 / 19.3 | 16.4 / 18.9 / 25.1 |
| missed vsync ratio | 0 | 0 | 0 | 0 |
| frame time: Script / Style / Layout / Paint / Composite / Idle % | 46.0 / 5.7 / 3.7 / 2.2 / 5.4 / 37.0 | 10.7 / 0.9 / 1.3 / 2.2 / 5.0 / 79.9 | 6.1 / 0.0 / 0.0 / 0.0 / 2.6 / 91.3 | 2.6 / 2.9 / 1.4 / 2.7 / 4.9 / 85.5 |
| style recalcs: count / p95 ms | 11 / 6.04 | 81 / 0.90 | 2 / 0.31 | 175 / 4.93 |
| paints: count / p95 ms | 144 / 0.18 | 1,828 / 0.24 | 87 / 0.12 | 5,276 / 0.20 |
| forced layouts: count / total ms | 5 / 5.0 | 81 / 64.8 | 0 | 0 |
| animation frame callbacks: count / p95 ms | 18 / 5.01 | 302 / 2.79 | 302 / 0.77 | 392 / 0.15 |
| WebContent main thread, mean CPU % | | 20.9 | 9.2 | 15.0 |

Process samples of the run (`processes.json`, 1 s): mean CPU host 42.8 %, plugin 24.0 %, WebContent 12.4 %, GPU 3.9 %; peak RSS WebContent 419 MB, host 556 MB, plugin 190 MB. The host and plugin figures include the recorder's bridge and the 535-Pod snapshot at the start; the host's 50 % median is not explained here.

`wkperf analyze --ai=false --brief --max-bytes 8000` of the whole recording, verbatim (`analyze-brief.txt`):

```text
wkperf profile: wkperf WebKit recording

- Source: /Users/joshuapare/Repos/omniviewdev/worktrees/ui-next-table-columns/bench/table/results/native-smoke/webkit.json
- Active duration: 25.5388s. [metrics: recording.duration_sec]
- Untimed samples: 913 (913.0 ms): included in rankings, excluded from frame, task, trigger, window and periodic attribution.

Findings

- [LOW] hot-function: Sampled function concentration: (anonymous) (native[28]:200:22) (samples=511); impact 478.216ms (1.87251%); confidence medium; basis sampled; seen 1 of 1 runs (1 parsed). [metrics: findings.hot-function.impact_ms]
- [LOW] hot-module: Sampled module concentration: wails://localhost/assets/index-CFrZfRXw.js (samples=313); impact 288.385ms (1.12921%); confidence medium; basis sampled; seen 1 of 1 runs (1 parsed). [metrics: findings.hot-module.impact_ms]
- [LOW] deep-stack: Deep React fiber tree (~102 levels; commit traversal depth 211); impact 117.033ms (0.458255%); confidence medium; basis sampled; seen 1 of 1 runs (1 parsed). [metrics: findings.deep-stack.impact_ms]
- [LOW] forced-layout: Synchronous layout evidence; impact 97.3183ms (0.381061%); confidence medium; basis measured; seen 1 of 1 runs (1 parsed). [metrics: findings.forced-layout.impact_ms]
- [LOW] timer-storm: Timer storm; impact 45.8579ms (0.179562%); confidence medium; basis measured; seen 1 of 1 runs (1 parsed). [metrics: findings.timer-storm.impact_ms]

Reproduce values using the metric key after its operation; source, window, source maps and ownership URL rules apply throughout this report.

- Metrics: wkperf query '/Users/joshuapare/Repos/omniviewdev/worktrees/ui-next-table-columns/bench/table/results/native-smoke/webkit.json' metrics --format json
- Root cause: wkperf query '/Users/joshuapare/Repos/omniviewdev/worktrees/ui-next-table-columns/bench/table/results/native-smoke/webkit.json' rootcause --format json

Evidence facets: deep-stack

- Depth facets: max depth 217; commit frames 211; React fiber levels ~102; repeated commitMutationEffectsOnFiber (wails://localhost/assets/index-CFrZfRXw.js:89881:40) ×102

Hot path

Heaviest root-to-leaf prefix; sampled weight estimates cost, not measured script wall time.

- tick (native[28]:149:16): 535.766ms inclusive, 51.1257% share, 598 samples.
  Inclusive value: [rootcause: hot_path.node.n_98d7308917ede7f159cf40402c3feede63fde52c4981dc9879c9edf1eb93f8ee.total_ms]
- (anonymous) (native[28]:200:22): 479.216ms inclusive, 45.7294% share, 512 samples.
  Inclusive value: [rootcause: hot_path.node.n_7d2c5c3bfae03dd9b72c49d72adff948a411c66de99fb8782fe34e603c98fc1d.total_ms]
- Hot path stop: min-share.
- Competing branches: 1 of 1 shown.
  - fold (native[28]:183:14): 1ms inclusive, 0.0954% share, 1 samples.
    Inclusive value: [rootcause: hot_path.branch.n_a519f1d1052c2c56b166090f8a6a87a2115ffd0ce1e6c2c06b75dec8b376fecb.total_ms]
- Hot path terminal inclusive sampled time: 479.216 ms (duration-weighted sampler estimate). [rootcause: hot_path.total_ms]
- Hot path terminal supporting samples: 512 count (duration-weighted sampler estimate). [rootcause: hot_path.samples]
- Hot path depth: 2 frames (duration-weighted sampler estimate). [rootcause: hot_path.depth]
- Competing calling-context branches: 1 count (duration-weighted sampler estimate). [rootcause: hot_path.branches]

Owners and nearest non-framework frames

Ownership heuristic: name table + URL rules; bundled code without source maps may belong to a library. Attribution is context, not proof of causation.

- Owner app: 0ms, 0%, 0 samples.
- Owner framework: 134.868ms, 12.8699%, 145 samples.
- Owner native: 734.998ms, 70.1375%, 849 samples.
- Owner gc: 0ms, 0%, 0 samples.
- Owner unknown-bundled: 177.69ms, 16.9561%, 195 samples.
- Owner injected: 0.382333ms, 0.036484%, 1 samples.
- Nearest non-framework frame (anonymous) (wails://localhost/assets/index-CFrZfRXw.js:92073:31) [unknown-bundled]: 142ms total (0ms self, 78ms framework, 64ms native).
- Nearest non-framework frame (anonymous) (wails://localhost/assets/index-CFrZfRXw.js:9540:32) [unknown-bundled]: 40.8163ms total (0ms self, 0ms framework, 40.8163ms native).
- Nearest non-framework frame (anonymous) (user-script:1:70:43) [injected]: 25.0968ms total (0.382333ms self, 0ms framework, 24.7145ms native).
- Context attributions: 3 of 192 shown; inspect rootcause for remaining evidence.
- No non-framework frame on this stack: 561.503ms, 635 samples. No non-framework frame on these stacks; framework-only/native work has no captured scheduling application frame.

Hot functions

Top hotspots (self time)

| Function | Self ms | Inclusive ms | Self samples | Metric keys |
|---|---:|---:|---:|---|
| (anonymous) (native[28]:200:22) | 478.216 | 479.216 | 511 | functions.f_abf955e0ebd4d732ce2d1f7e80c8f3f8523910835e2be40712ed341206f1abd6.self_ms / functions.f_abf955e0ebd4d732ce2d1f7e80c8f3f8523910835e2be40712ed341206f1abd6.total_ms |
| requestAnimationFrame (native[4294967295]:-1:-1) | 54.9899 | 54.9899 | 82 | functions.f_82f8072fbe6d2abad7d93303e1a22dfb77ae45c438dbf9a57f50dacc78ba5098.self_ms / functions.f_82f8072fbe6d2abad7d93303e1a22dfb77ae45c438dbf9a57f50dacc78ba5098.total_ms |
| clearTimeout (native[4294967295]:-1:-1) | 29.2345 | 29.2345 | 41 | functions.f_a628f5ef87909e93f3438a2df94012aae309507e750a618ecf5837173d8e38f6.self_ms / functions.f_a628f5ef87909e93f3438a2df94012aae309507e750a618ecf5837173d8e38f6.total_ms |

3 of 10 ranked functions shown.
Inclusive ranking (overlapping; do not sum)

| Function | Self ms | Inclusive ms | Self samples | Metric keys |
|---|---:|---:|---:|---|
| tick (native[28]:149:16) | 0.60175 | 535.766 | 4 | functions.f_2e0f79a54c6d4bf488538d833abc633fe2c473c02140e67446e3d4176587f99d.self_ms / functions.f_2e0f79a54c6d4bf488538d833abc633fe2c473c02140e67446e3d4176587f99d.total_ms |
| (anonymous) (native[28]:200:22) | 478.216 | 479.216 | 511 | functions.f_abf955e0ebd4d732ce2d1f7e80c8f3f8523910835e2be40712ed341206f1abd6.self_ms / functions.f_abf955e0ebd4d732ce2d1f7e80c8f3f8523910835e2be40712ed341206f1abd6.total_ms |
| performWorkOnRoot (wails://localhost/assets/index-CFrZfRXw.js:90998:29) | 2 | 359.061 | 2 | functions.f_c2e5e6b9347075f2ff9419b3d3e35f4f14b5060d61d28ecfb8de50e24e7716cc.self_ms / functions.f_c2e5e6b9347075f2ff9419b3d3e35f4f14b5060d61d28ecfb8de50e24e7716cc.total_ms |

3 of 10 ranked functions shown.

Verification

- hot-function: decrease [metrics: findings.hot-function.impact_ms] toward roughly 382.572 ms. Aim for roughly 20% less measured or sampled cost in repeated equivalent captures.
- Verify window 16.5294–16.5304s: Inspect a timestamp sample of the implicated function/module; its weight is not an occupied time span.. Window flags: --from 16.529400792 --to 16.530400792000002
- hot-module: decrease [metrics: findings.hot-module.impact_ms] toward roughly 230.708 ms. Aim for roughly 20% less measured or sampled cost in repeated equivalent captures.
- Verify window 19.6349–19.6359s: Inspect a timestamp sample of the implicated function/module; its weight is not an occupied time span.. Window flags: --from 19.634886542 --to 19.635886542
- deep-stack: decrease [rootcause: deep-stack.self_ms] toward roughly 93.6262 ms. Rough target: reduce this specific sampled cost by about 20% in repeated equivalent captures; do not sum inclusive costs.

[truncated: use JSON for complete report]

Finding details

[truncated: use JSON for complete report]

[LOW] Sampled module concentration: wails://localhost/assets/index-CFrZfRXw.js (samples=313) — hot-module

[truncated: use JSON for complete report]

[LOW] Deep React fiber tree (~102 levels; commit traversal depth 211) — deep-stack

[truncated: use JSON for complete report]

Finding details: 3 of 5 shown; all finding identities appear above.
[truncated: 7752 of 9728 bytes shown; 4 blocks omitted; 0 recordings omitted]
[truncated: use JSON for complete report]
```

How to read it:

- `native[28]:...` frames are **the workload script itself** (`tick` is its animation-frame loop, `native[28]:200:22` its per-frame scroll write, 479 ms of self time in `native` = the layout flush a `scrollTop` write causes). The hot-function and `forced-layout` findings of a scroll phase are the driver's, not the table's. The app's own frames are the `wails://localhost/assets/index-*.js` ones (`performWorkOnRoot` 359 ms inclusive, `commitMutationEffectsOnFiber` repeated 102 deep).
- The sampled stacks are **untimed** (913 samples, 913 ms, none placed on the recording's clock): `wkperf` leaves them out of every window, so a per-phase `analyze` has layout, paint, composite and script-event numbers but no function ranking (`phase-vscroll.txt`: "samples=0"). Hot functions come from the whole recording; per-phase evidence is the Timeline's.
- The host bundle is not minified, so its names read; the plugin's is (`--sourcemap` of its `assets/` directory resolves it).

## 5. Findings: tool bugs and surprises

**F1. The Inspector bridge dies about 25 s into every recording: WebKit's Screenshots instrument (blocking; patched in the recipe).**

- Observed: `workload script Runtime.awaitPromise: read WebKit protocol: failed to read: failed to read frame payload: unexpected EOF`, recorder exit 1, no `webkit.json` (marks, CPU profile and process samples still written). At 24.4 s with the real workload at load 15.8 (`native-dev-0-screenshots-failed`), at 25.4 s with a script that only sleeps, load 8.8 (`native-dev-0-idle-screenshots-failed`), at 25.5 s with the generic `wkperf record --script` against a held app. Not load: an idle page fails the same.
- Cause, measured: a raw client on the bridge (held app, only `Timeline.enable` + `Timeline.start`) received `Screenshot` Timeline records: 435 in 8 s, up to 106 KB each (`data:image/png;base64,...`), 46.05 MB in all against about 0.14 MB for every other record of the same 8 s; and 436 `Composite` records on a page doing nothing (54 a second). With the stock frontend left alone the Timeline stream was 5.8 MB/s on average and bursty (174 MB by 30 s, 130 MB of it in one 5 s burst). WebKit's Web Inspector frontend (`/System/Library/PrivateFrameworks/WebInspectorUI.framework`) sends `Timeline.setInstruments` with `Screenshot` in its default timeline types unless its debuggable type is `page`; the bridge's frontend is the stock one [INFERENCE: it is a `web-page` debuggable, which would make the Screenshots instrument supported]. What is observed: removing `Screenshot` from that command ends all of it.
- Why the socket closes [INFERENCE]: the bridge's Go side holds at most 256 frames (`frames chan []byte`, 256) and 128 MiB queued (`wkperfInspectorQueueBytes`); a burst past either calls `fail`, which cancels the context and `CloseNow()`s the WebSocket in the middle of a frame, so the client reads a half frame. The cause is never logged (the app log has nothing), which is why FLK and PERF-list could not find it. A raw Node client survived 50 s and 70 s of the stock stream (with and without the recorder's CPU and Memory instruments), so the recorder's slower reader matters too.
- Cost beyond the failure: the Screenshot capture is a feedback loop on the page's main thread (each takes about 17 ms in the Timeline; the capture makes the page composite again). WebContent mean CPU over the first 24 s of a recording: **90.1 %** with a scrolling workload, **71.9 %** on an idle page, GPU 30.1 % / 16.5 %; with the patch 18.6 % and 6.5 % while scrolling and resizing. The in-page frame numbers of the same workload:

  | | Screenshots on (`native-dev-0-screenshots-failed`) | off (`native-smoke`) |
  |---|---|---|
  | vscroll frames in 5 s / p50 / p95 / over 20 ms | 210 / 23 ms / 49 ms / 108 | 300 / 17 ms / 19 ms / 0 |
  | vscroll frame work p95 | 46 ms | 5 ms |
  | sweep p95 / over 20 ms / step p95 | 50 ms / 91 of 276 / 42 ms | 19 ms / 2 of 285 / 39 ms |

- Fix: `bench/table/native/inspector-no-screenshots.patch` (28 added lines, `wkperf_inspector_frontend.js`): the frontend script wraps `InspectorFrontendHost.sendMessageToBackend` and takes `Screenshot` out of any `Timeline.setInstruments` (bare or inside a `Target.sendMessageToTarget` envelope). `stage.sh build` applies it, builds, and reverts it (`trap` on failure too); `NTC_KEEP_SCREENSHOTS=1` builds without it. Effect on the same idle page: 0 screenshots, 2 composites in 8 s, about 40 KB of Timeline in 8 s. The file is embedded in the binary, so a rebuild is what applies it. **A proper fix belongs in `wkperf_inspector_frontend.js` itself (and the bridge should log `context.Cause` when it closes); that is the owner's call and was not made.**

**F2. The recorder drops `console.timeStamp` labels** unless they start with `wkperf.clock.` (`vendor/github.com/omniviewdev/wkperf/internal/inspector/evidence.go` `addTimeline`), so `ntc.*` stamps never reach `webkit.json` (a first capture had none). `console.profile(label)` / `console.profileEnd(label)` are kept as interval markers (`console-profile-recorded`, with the end time): the script uses those, and `phases.mjs` reads them. A Timeline window is `--from`/`--to` of `wkperf analyze` and `wkperf query`, in seconds after `startTime` of the recording.

**F3. The first 913 sampled stacks are untimed, so the early phases have no function profile.** In `native-dev-1`, `native-dev-2`, `native-smoke` and a capture by the generic `wkperf record` (v0.7.1) the recording has 1,190 – 1,195 stack samples, of which exactly 913 carry timestamp 0 (`untimed_spans` 0 – 15.15 s; `Untimed samples: 913 (913.0 ms)`); the rest are timed and start at 13.6 – 13.8 s. `wkperf` leaves untimed samples out of every window: `open` and `vscroll` have `samples.count` 0 (`Too few profiler samples`), `hscroll` has 189 and `sweep` 70. The same 913 in four captures and in both recorders points at WebKit's sampler, not at the tool [INFERENCE; cause not found]. For a function ranking read the whole recording (it includes the 913), or put at least 14 s of activity ahead of the window of interest; the Timeline numbers (layout, paint, composite, script events) are timed in every window.

**F4. HOME length** (section 3): a `/tmp/ntch` HOME made the plugin socket path 105 bytes: `listen unix .../runtime/tmp/plugin160112239: bind: invalid argument`, plugin state `Failed`, with no hint in the UI beyond "did not start". The socket name has a random 9-10 digit suffix, so a HOME that works once can fail later.

**F5. The dev-profile launch needs hand-made files** (workspace manifest, owner marker, artifact evidence, bundle) that no documented command creates for a one-off native profile; `task dev:native-next` makes a feature-channel profile [INFERENCE: production kind], and the Inspector bridge starts only for `Kind == development` (`main.go:331`). The fixed-SDK evidence must carry the checksums the host reviewed for the plugin's SDK version; a plugin that moves to a new SDK release needs the host to have reviewed it first (`internal/devsdk/policy.go`).

**F6. Smaller things.** `wkperf-wails version` is not a command (`wkperf version` is). `task build:wkperf` leaves generated files in the tree (list in section 3). An `Omniview` window of another agent or the user does not matter, but this one takes the foreground and resizes: anything that covers it throttles animation frames. No `omniview-dev` CLI was used, so no `report_omniview_dev_issue` report was filed; the findings above are recorded here.

## 6. Limits

- The scroll is `scrollTop` written per animation frame: a page cannot make the wheel events of a person, so WebKit's async-scrolling path (a compositor that scrolls ahead of the main thread, blank rows) is not exercised, and the numbers are main-thread frame cost, not a scroll-smoothness claim. A write also flushes layout, which adds `forced-layout` events to the scroll phases (the driver reads nothing back inside a frame).
- Native resize is `Window.SetSize` per step, discrete, not AppKit's live-resize loop. It does exercise the table's whole width re-plan, once per step, with React and WebKit doing the same work a drag would.
- The Timeline and ScriptProfiler add overhead even without screenshots; a recording must be compared with a recording. The in-page frame numbers of a dry run (the app held, the Inspector connected, no recording; `run.sh --hold` + `evalpage.mjs`) were the same to the millisecond (p50 17, p95 19, p99 19, over 20 ms 0): the overhead is small now.
- The workload's DOM hooks: `[role=tree] [role=treeitem]` (sidebar), `[role=region][tabindex="0"][aria-label="Pods"]`, `table[aria-rowcount]`, `tbody tr[data-ov-index]`, buttons named after the plugin and the connection. A column chooser or header change that moves these needs the script updated, in both builds.
- 535 static Pods, one node, one machine and display (5120 x 1440 at dpr 1); a smoke capture, n = 1.

## 7. Run log and the timing slot

Machine load is recorded, not waited for. Times are local (CST), the 1-minute load average before then after the recorder:

| Run | Time | Load before -> after | Result |
|---|---|---|---|
| `native-dev-0-screenshots-failed` (the workload, stock bridge) | 14:17:20 – 14:18:22 | 15.78 -> 11.27 | exit 1, EOF at 24.4 s; marks, CPU profile, process samples kept |
| `native-dev-0-idle-screenshots-failed` (a 35 s sleep, stock bridge) | 14:20:33 – 14:21:15 | 8.83 -> 7.66 | exit 1, EOF at 25.4 s |
| `native-dev-1` (patched bridge) | 14:32:37 – 14:33:19 | 7.50 -> 9.94 | exit 0, 40.7 s recording (`--duration 50`); no phase markers in it (the first script used `console.timeStamp`) |
| `native-dev-2` | 14:36:11 – 14:36:37 | 6.84 -> 6.19 | exit 0, phases found, `--duration 40` |
| `native-smoke` (final) | 14:40:21 – 14:41:03 | 6.14 -> 7.54 | exit 0 |

Besides these, the app ran unrecorded: 14:11 – 14:13 and 14:15 (DOM exploration, plugin socket failure, a 27 s dry run of the workload at the 1-minute load of 41 that another agent's work made), 14:22 – 14:31 (raw Inspector probes while diagnosing F1, one 70 s and one 50 s), 14:32 (checking the patch), 14:44 – 14:47 (a clean-room test of `stage.sh all` in a second stage directory, a dry run of the last script edit, a test of a `ditto` copy of the bundle). Two recordings by the generic `wkperf record --endpoint ... --script` against a held app: the F1 check (a sleeping script, 14:24, 25.5 s, the same EOF) and the F3 check (the workload, 14:49, 26 s, load 4.97 at its start: completed, the same 913 untimed samples).

**BaselineBench's timing slot:** `bench/table/run.mjs` timed runs were going throughout (`base-chromium-w1` at 14:17, `base15-chromium-w0` 14:32 – 14:36, `base15-webkit-w0` at 14:40). Each recorded capture adds roughly 1.3 cores for 25 s (WebContent 12 %, host 43 %, plugin 24 %, recorder about the same) and the machine stayed far under its `--max-load 30`, but trials that overlap the windows above may carry extra noise; the `native-smoke` capture overlapped `base15-webkit-w0`.

## 8. Before / after

```sh
# BEFORE (this stage, base 9b0c1155b): keep the app and its provenance before rebuilding
ditto /tmp/ntc/app/Omniview.dev.app /tmp/ntc/app-before.app; cp /tmp/ntc/provenance.json /tmp/ntc/provenance-before.json
# AFTER a change: rebuild, restage the bundle, then alternate sides (3 pairs at least; never both apps at once)
bench/table/native/stage.sh build && bench/table/native/stage.sh bundle && bench/table/native/stage.sh provenance
for i in 1 2 3; do
  NTC_APP=/tmp/ntc/app-before.app NTC_PROVENANCE=/tmp/ntc/provenance-before.json bench/table/native/run.sh before-$i --duration 40
  bench/table/native/run.sh after-$i --duration 40
done
node bench/table/native/phases.mjs bench/table/results/before-1 --json --metrics    # per-phase numbers for a table
/tmp/perf-tools/bin/wkperf compare bench/table/results/before-1/ --vs bench/table/results/after-1/   # generic comparison of webkit.json files
```

Not run (no campaign in this phase). Compare per phase (`over20`, p95, composite cadence p95, style recalc p95 in the sweep, forced layouts excluded in scroll phases), not the whole recording. A column-resize drag has no native driver here: the sweep stands in for it until the table has a resize handle to press.

## 9. Files

| Path | What |
|---|---|
| `bench/table/native/pods.wkperf.js` | the workload (committed-ready; eslint-clean) |
| `bench/table/native/stage.sh` | `build`, `bundle`, `plugin`, `home`, `all`, `provenance` |
| `bench/table/native/run.sh` | one capture; `--hold` for a live app |
| `bench/table/native/phases.mjs` | phase windows, page numbers and Timeline numbers per phase; `--analyze`, `--metrics`, `--json` |
| `bench/table/native/evalpage.mjs` | run a script in the live page through the Inspector bridge |
| `bench/table/native/inspector-no-screenshots.patch` | the F1 patch of `wkperf_inspector_frontend.js` |
| `bench/table/results/native-smoke/` | the smoke capture: `webkit.json`, `events.ndjson` (marks), `cpu.pprof`, `heap.pprof`, `goroutine.pprof`, `processes.json`, `manifest.json`, `analyze-brief.txt`, `phases.txt`, `run/` (script as run, `env.txt`, `provenance.json`, recorder log) |
| `bench/table/results/native-dev-1/`, `native-dev-2/` | earlier successful captures of the earlier script versions (development, not evidence) |
| `bench/table/results/native-dev-0-screenshots-failed/`, `native-dev-0-idle-screenshots-failed/` | the F1 failures, with their marks and process samples |
| `/tmp/ntc/` | the stage: `app/Omniview.dev.app`, `home-template/`, `plugin/kubernetes.tar.gz`, `ws/workspace.json`, `provenance.json`, `host-build-tree.txt`, `build-host*.log` |
