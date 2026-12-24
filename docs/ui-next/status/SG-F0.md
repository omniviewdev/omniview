# Smart Graph F0 — GraphCanvas baseline

Goal: measure current flow and candidate renderers, remove the unused layers layout, and establish six shared examples. Keep rings unchanged.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/f0` · `wip/smart-graph-f0` · base `edbd582dee2386265660d86aaf156fd103ad73b0` from `origin/main`.

## Progress

- 2026-12-16 — Opened the isolated worktree. Next: fixtures, bench, renderer comparison and layers migration. Reference webview timings are not yet established.
- 2026-12-16 — Removed the centred chain layout, updated the consumer guide and added a scenario selector to GraphCanvas examples. Next: run the shared fixtures and verify the revision-pinned reference. G9 #1296 remains open; F1 stays gated.
- 2026-12-16 — Created native profiling workspace `sg-profile`, SDK v0.47.0. The managed preflight needs protocol evidence; the separate profiling build uses `task build:wkperf UI=next`. Compare synthetic workloads separately from product measurements.

- 2026-12-16 — Benchmarked six graphs both ways (load 6.37 / 8.39 / 7.64). Recorded a native synthetic renderer comparison (load 7.58 / 8.39 / 7.46) and browser screenshot probes. The first recording had partial profiler overlap and was excluded. HTML with SVG lines is provisional; Windows and Linux webviews remain unmeasured.
- 2026-12-16 — Verified the pinned reference at `508c19aaf5` after the `19cda1345d` cutover. Passed 212 focused tests, 12 bench cases, 40 site checks, both typechecks, lint, Kit build, API checks and the 127-route build. WebKit and Chromium passed 30 scenario runs, including keyboard direction changes, graph/list membership and full screen. Search found the new example. The managed workspace passed the pinned SDK protocol probe and native preflight.
- 2026-12-16 — Archived the trial outside the worktrees and removed the page. Next: quiet reference run, Windows WebView2 and Linux WebKitGTK evidence, final renderer decision, cross-repository check and review. No PR yet. Do not start F1 ahead of G9 and step 4.

- 2026-12-16 — Checked 6,071 source and documentation files across 12 external repository snapshots. Helm `46f9708488` uses `flow` in `ui/src/Topology.tsx:430` and `ui/bench/render.tsx:61`. AWS `83d8e6d834` uses `flow` in `ui/src/resources/detail/views.tsx:50`. No retired layout caller found in those snapshots. Use dedicated native desktops for the remaining tests.

- 2026-12-16 — While G9 remains open, `f83dec44b6` improved flow, list parity coverage, connection announcements and active camera updates. `af12eb6720` moved gestures to one HTML transform. Native Mac drag: 24 → 0 active React commits and 24 → 1 browser layouts. Checked exact results on all 12 fixture layouts and 320 additional generated cases. See `docs/graph/budgets.md` and `DECISIONS.md`.
- 2026-12-16 — 238 focused tests, 12 benchmark cases, 40 reference tests, types, ESLint, Stylelint, API and both builds passed. The site at `af12eb6720` passed 30 scenario runs plus drag, list return and offscreen checks. Linux measurements later may use Apple virtualization only. Windows tuning deferred. Neither blocks independent Mac work. F1 still requires G9 and step 4.

- 2026-12-16 — Replayed all eight cases on macOS at load 7.27 / 8.62 / 7.40. On Ubuntu 24.04.5 arm64 under Apple Hypervisor, WebKitGTK 2.52.6 on llvmpipe showed all ten changed lines for SVG and Canvas 2D. WebGL2 had none in the WebKit snapshots. Checking the actual X11 frame separately. Sol camera review identified batched zoom and gesture ownership cases. Windows testing is explicitly excepted.
- 2026-12-16 — X11 presentation and WebKit snapshots agreed in every case. All three required renderers passed both sizes. Reject the extra WebGL2 trial: ten updated card markers but zero of ten expected changed segments at either size. Host load 12.49 / 8.98 / 7.82; Linux guest 0.00 / 0.08 / 0.07. Chose HTML cards with SVG lines at the 250-item cap. The drawing names, hub types and shared helpers needed next landed in #1279, #1286 and #1260. This does not sign off the upstream G9 plan.

- 2026-12-17 — [PR #1317](https://github.com/omniviewdev/omniview/pull/1317) at `3cdc1c8925`: 249 focused tests, Kit and site builds, diagnostics and both browser engines passed. 324 same-detail wheel events in 108 frames produced 108 transforms and no active React commits in WKWebView. [Go and UI gates passed](https://github.com/omniviewdev/omniview/actions/runs/49989452916). Addressing external review on input handoff, layout guard, frame cost and documentation before the final CI run.

## Dev tools

The Smart Graph tracker in the Roadmap 2026 vault indexes evidence and recovery steps. The synthetic trial is not part of the shipped Kit. On the reference machine, start from `~/Repos/omniviewdev/worktrees/smart-graph`. The [replay archive](../../../../artifacts/native/f0-replay.zip) contains `profile.js` (SHA-256 `b8a41e34dd29068e253edd1018c19bf90e8b398303885294271f43fe66562fab`) with the complete fixture and tokens. Keep personal profiles out of this run. Set `APP` to the staged profiling executable and `OUT` to a fresh directory.

```sh
unzip -p artifacts/native/f0-replay.zip profile.js > linux/profile.js
wkperf-wails record --webkit --presentation --script "$PWD/linux/profile.js" --mode cpu --duration 40s --startup-timeout 45s --out "$OUT" -- "$APP"
jq -r 'select(.stage | startswith("sg.")) | [.stage, .detail.first, .detail.frames, .detail.p95, .detail.error] | @tsv' "$OUT/events.ndjson"
```

The repeat's [events](../../../../artifacts/overnight/reference/events.ndjson) and [manifest](../../../../artifacts/overnight/reference/manifest.json) identify the measured intervals and profiler coverage. These links resolve inside the measurement workspace, not the public source tree.
`pnpm bench packages/kit/src/components/GraphCanvas/flow.bench.ts --run` measures the existing layout. `task build:wkperf UI=next`, `bench/table/native/stage.sh bundle` and `wkperf-wails record --webkit --presentation --script` ran the temporary synthetic workload with an empty profile. Native Timeline records were grouped by `console.profile` intervals. Playwright WebKit and Chromium compared screenshots at both viewports.
