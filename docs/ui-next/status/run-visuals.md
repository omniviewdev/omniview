# Run visuals · shared Kit review

Goal: reusable activity, pipeline, timeline and graph feedback for the desktop. Worktree `/Users/joshuapare/Repos/omniviewdev/worktrees/helm-lab/host`, branch `wip/kit-live-runs`, based on `main` at `d31b2e23f`. The earlier experiment remains on `wip/run-visuals`. This review is not an accepted tracker row or a public release.

## PR preparation · 2026-12-16

Current Kit source `a3af3628dd`. Older samples below identify their own builds before rebasing. Start in the reference at Pipeline → Live playground or in `?screen=parts&part=Pipeline`.

- Selection holds the committed cursor even when another observation arrives in the same React batch. A saved fold stays open for its focused descendant until focus leaves. An untouched flow refits its current bounds, not a list of IDs. Manual zoom wins. At 816 px of actual graph width both engines kept stages A through F in frame, with the last centre at 762 px.
- A completed pulse cannot replay when motion returns. The host uses the same freshness for the credentials list, bindings, referenced states and both inspectors. In the production shell fixture the inspector showed two active indicators, then none after reconnect, then two after refresh. The lease word did not change. This used the in-memory service, not a live provider.
- The whole-page busy check used to sample 1800 ms after navigation. Observing the loader instead exposed an additional problem. At load 6.75/6.68/5.99, WebKit 1440 took 2728 ms after registration; the timer fired at 1770 ms, but React committed at 3326 ms. Profiling at 5.75/6.51/5.98 found offscreen editor layout reads taking 451 and 434 ms. The existing example stage now reserves those frames without mounting the editors until near the screen. It keeps sessions on scroll-back. No change to production editor code or the timing limits.
- `ONLY=busy FONT_DELAY_MS=40` on the full production parts page passed both engines at 1440×900, 1280×800 and 1030×720 (load 7.88/5.99/5.76). The probe checks the initial busy state, timing, actual rotation inside the fixed viewport and motion overrides. Deliberately early, late and paused loaders each failed in Chromium (4.63/5.36/5.54). Both engines retained edits and frame size on return to the gallery and loaded the isolated editor (5.13/5.55/5.61).
- Five-pass graph selection through layout: Chromium/WebKit hub median 0.128/0.235 ms, p95 0.141/0.265 ms. No remounts or restarts. The 4× browser replay delivered 112/113 frames, p95 16.9/19 ms, none above 25 ms and no active animation left. Loads 4.33/5.24/5.48 and 4.30/5.22/5.48.
- Passed: 976 affected Kit cases, 487 affected host cases, additional staged-example and guard checks (444 cases, overlapping), gallery tests, scoped lint and styles, both host TypeScript projects, Kit types, build, generated entry, API and distribution checks, runtime API and packed consumer. The reference generated 1198 documents and typechecked 944 bundles; 77 targeted reference tests, site, thumbnails and Storybook passed. Verified the interactive example in both engines, both gallery and reference at 1440 and 1280. Loads 3.81/4.84/5.36 (credentials), 4.41/5.28/5.50 (playground), 5.08/5.42/5.55 (six-stage flow).

### Baseline findings and limits

- On an archived `d31b2e23f` and the candidate, WebKit’s reserved 8 px scrollbar explains the apparent end-pin drift. Against the scrollport, errors were 0, −0.20 and 0 px at 1440, 1280 and 1024. Focus clearance, scroll position, edge and padding matched. At 1024 the 918 px header wraps the search 36 px below the strip in WebKit only; at 1064 it fits. Identical across builds (8.70/6.00/5.76).
- Sampled secondary borders, danger ink, empty programmatic text selection and the deliberate missing-image fallback matched current main in both engines. Both WebKit pages logged a ResizeObserver warning (3.78/5.02/5.40). The old recordings predate palette, text-selection and baseline changes. The earlier atom run also reported real text contrast failures on tinted chips. No reference, tolerance or allow-list was changed. These samples are not a new unfiltered run.
- No public PR, tracker assignment, CI review, native WKWebView qualification, complete repository suite or full seam run. The earlier unfiltered parity gates have not been cleared. Before publication, agree on admission with the lead and run the remaining repository checks.

## Progress

- 2026-12-16 · Rebased on `d31b2e23f` for PR preparation. The earlier paired gallery failure lists are preserved below. At load 5.36/4.96/4.77 the 1280 WebKit gallery loaded at 106 ms, set six one-second timers at 521–524 ms, delivered its first refresh observation at 992 ms, then committed the loader at 1653 ms. Waiting 1800 ms from page load mixes unrelated startup work with the command's own clock. Next: gate the measurement on the loader, retain the timing bounds and check real motion.

- 2026-12-16 · Rebased the shared promotion branch `wip/kit-live-runs` onto `origin/main` at `97b50e95a` in the same dedicated worktree. Original `wip/run-visuals` retained as the comparison. Load 4.30/5.13/5.46. Next: isolate selection work, exercise the public API in a data-driven example and check admission.

- 2026-12-16 · Inspected existing motion, status roles, graph time and timeline labels. Next: test active versus static evidence, interaction and reduced motion. No production feed attached.
- 2026-12-16 · Shared icon motion between busy commands, badges, plugin indicators and status words. Progress can be held still on historical surfaces. Next: integrate the phase path, graph and timing selection.
- 2026-12-16 · Replaced the lab's hand-drawn phase bands and duplicate timing tree with controlled Kit parts. The inspector, tree, lanes and graph share one observation prefix. Next: browser proof for pause, interrupted coverage, live changes and motion preferences.
- 2026-12-16 · Extracted a keyboard-navigable PipelineTree with hidden issue counts. Kit refresh and API check, typecheck, scoped ESLint and Stylelint, and 936 focused tests passed. Chromium and WebKit exercised timing, activation, motion preferences, pause, convergence, failure and stale observations. Next gate: independent provider and real host evidence, not release of this experiment.

- 2026-12-16 · Mainline preparation on the same branch, `origin/main` unchanged at `61de38264`. Production baseline `e565b8f215`, load averages 2.89/2.90/3.10 before profiling. Target bounded work for one-row changes, preserved keyboard focus, motion that stops on pause and no activity at rest. Compare the same fixtures in both engines before proposing publication.

- 2026-12-16 · Production comparison fixture, pre-change load 3.90/3.36/3.20; real-clock replay 2.40/3.01/3.08. Parallel bursts started 24 independent loaders and 80 graph arcs. Both engines retained focus and kept pace on the small replay. Reduce work, not the number of reported stages.
- 2026-12-16 · Mainline review found two missing public guides and lost motion intent at the quick-view boundary. Added guides and search terms, kept snapshots and passive glyphs still, and limited simultaneous motion independently of the underlying values. Next: focused verification and measured comparison.

- 2026-12-16 · The first pass cut state-only work but made changed second lines slower. Reuse a box only if it is equivalent at every level that shows the line; grow, remove and refit normally otherwise. Loads for the first pass and its replay were 3.04/3.29/3.20 and 3.12/3.30/3.21; final comparison 6.67/4.23/3.55 and 6.45/4.22/3.56. Measured runtime revision `5c0828ee9d` versus `e565b8f215`; subsequent edits affect only examples and guides.
- 2026-12-16 · The production parts gallery clipped the new examples in one narrow cell. Gave the dependency view a full row and the outline an inspector frame. Both engines now show all labels at 1440×900 and 1280×800. Captured the parts and the generated reference in the private design notes.

## First-pass evidence, superseded by PR preparation

Times are median ms/update including a forced layout read. Each workload used 16 warm-up updates followed by 24 groups of four; immutable, unchanged records were shared. The numbers do not measure paint or a native webview. JavaScript and CSS together cost 13,221 more gzip bytes than the main build, excluding the development examples.

| Update | Chromium before | Chromium after | WebKit before | WebKit after |
| --- | ---: | ---: | ---: | ---: |
| 24 stages, elapsed | 0.093 | 0.048 | 0.305 | 0.270 |
| 80 tree rows, child elapsed | 0.155 | 0.029 | 0.175 | 0.065 |
| 80 timing rows, span and playhead | 0.566 | 0.226 | 0.600 | 0.390 |
| 80 graph nodes, one activity | 0.510 | 0.078 | 0.635 | 0.120 |
| Same graph, fitting second line | 0.476 | 0.074 | 0.570 | 0.120 |
| Same graph, selection | 0.159 | 0.181 | 0.315 | 0.320 |

Selection remains a measured tradeoff. The real-clock preview retained all stage buttons with no interval above 25 ms in either engine over the sampled 1.9 s. Concurrent infinite animations fell from 24 to 3 in the pipeline and from 80 to 3 in the graph. Paused, reduced and finished runs had none. This is a per-view policy, not an application-wide scheduler.

- Passed: Kit build, generated entry and API checks, types, scoped lint and styles, 949 component tests and 34 vocabulary tests. The caller set passed 361 tests and the parts page passed 125. The packed runtime consumer and runtime API checks passed.
- Passed: the production reference generated and typechecked 942 example bundles, 38 focused reference tests passed, and the site, 127 routes, 238 thumbnails and Storybook built. The private scenario tour covered both engines and desktop sizes. The delayed-font baseline probe passed (load 8.49/6.10/4.59).
- Not green: the unfiltered delayed-font parts probe reported 348 differences (load 5.03/4.04/3.51). A separate archived `61de38264` build reproduced the sampled border, danger ink, empty copied names, missing example image and WebKit busy timing failure. The focused WebKit busy probe passed on this branch (loads 14.99/9.44/6.20 and 13.38/9.28/6.18; paired page checks 12.55/9.18/6.16). Do not assign all differences to main: lane and sticky-column reports have not been independently classified. No reference or tolerance was changed.
- Before publication: agree on the tracker row, inspect graph selection and compare the remaining probe failures on the intended CI platform. Run the full repository and Kit gates in rule 17, including the seam check. Use a real, independent provider in a native host to qualify observation, recovery and notifications separately. No tracker row, pull request or release has been opened.

## Shared selection and library review

- 2026-12-16 · On eight changes between two non-centre nodes the earlier build replaced the running arc and its animation eight times in each browser. With stable bodies and a foreground label layer the count was zero. Five hub-selection passes: median 0.178 → 0.133 ms Chromium and 0.325 → 0.250 ms WebKit (loads 14.49/7.88/6.38 and 11.69/7.74/6.38). Next: check the same workloads after integration.
- 2026-12-16 · Kept cursor ownership outside the widgets. An optional selection hook pairs with FollowLive. Selection waits to scroll while keyboard focus stays in another part of the outline. The guides distinguish selection, playback and observation. Next: exercise these contracts through the public entry.

- 2026-12-16 · Added the runnable Follow Selection example and an opt-in Live Playground to the existing development entry. The same data drives Pipeline, PipelineTree, Timeline and GraphCanvas; only the example interprets dependencies and simulates time. Edge labels now use the drawn positions for picking. Next: test the packed entry and the built gallery in both engines.

### Pre-rebase comparison · 2026-12-16

- Review `cb5b81825a`. In Kit → Pipeline start with Follow Selection, then open Live Playground. It stays unmounted until requested. The component reference, Storybook and host gallery use the same examples. The public hook has no clock or provider subscription. A plugin supplies current identity, state and time.
- `pnpm build`, generated entry, distribution, API, TypeScript, scoped ESLint and Stylelint passed. 973 cases in 44 Kit files, 34 vocabulary cases and 486 host and gallery cases passed. Reference build and Storybook passed; 77 focused docs tests, 944 example bundles, 127 routes and 238 thumbnails. Both browsers exercised the reference and gallery at 1440 and 1280, including invalid edits, branches, editor recovery, pin/follow, pause and reduced motion. Both passed the 17-screen consumer tour.
- Production 80-node graph, five passes, medians through layout, Chromium/WebKit: hub 0.171/0.335 ms before, 0.135/0.255 ms after; leaf 0.124/0.210 to 0.090/0.140 ms. No animation replacements in eight selections per engine. Loads before 10.63/9.46/7.77, after 8.35/7.83/7.24. Production 4× playback at 1440 (load 8.82/7.91/7.26): p95 frame intervals 17.1/18 ms, 112/113 frames, none above 25 ms or running after completion. Browser measurements, not native or GPU timings.
- The unfiltered delayed-font probe on archived `97b50e95a` and on `992373a7c5` before the icon geometry fix reported 347 failures each (loads 8.63/7.38/6.29 and 7.05/7.11/6.56). Comparing multisets after normalizing server ports, 344 matched, including the lane and pinned columns. The other lines were WebKit busy observations: two timestamp differences and a spin versus reduced-motion failure. Final whole-gallery busy probe missed the 1280 WebKit transition again. The isolated Button passes both engines and all four motion policies. Keep the whole-page timing issue open.
- `kit-probe-bc.mjs` found a rotating 16 px viewport measuring up to 22.56 px. The artwork now rotates inside it. The busy probe checks that artwork, with unchanged timings. Four angle samples preserve left, top and dimensions while transforms change. Pre-fix full atom run: 546 distinct deviations (load 7.18/8.68/7.60). Post-fix scope `ONLY='^status-progress$|^Status/InProgress$'` across both engines and default sizes: no geometry differences; still red for cursor, alignment, Solarized paints (14 distinct) and example image errors. No baseline or tolerance changes.
- Admission pending: tracker assignment, baseline parity decision, full CI including Kit verification, remaining seam checks and review. No native qualification or public PR.

## Dev tools

- Reproduce the focused timing proof from the host root after building Kit: `OMNIVIEW_UI=next FONT_DELAY_MS=40 ONLY=busy VIEWPORTS=1440x900,1280x800,1030x720 node packages/kit/probes/kit-probe.mjs`. No part filter is set. Use `REPORT` to retain the per-viewport timestamps. The diagnostic browser sessions used `packages/kit/probes/serve.mjs`, both Playwright engines and `ui-next/shell/probes/credentials-build.mjs` with the filled fixture. Temporary fault copies ran only in isolation.

The adjacent private UI Next lab builds against this worktree. Its Playwright tour exercises the public Kit entry in Chromium and WebKit. No installed provider or native window is implied.

The lab's `ui/bench/run.mjs [kit-dist]` bundles the public production entry and measures warmed synchronous updates, forced layout, frame intervals, focus continuity and simultaneous animation counts. `ui/bench/replay.mjs [lab-dist]` uses the running page's real replay controls and wall clock. Compare runs serially on the same machine. Neither is a host CI probe or a native frame-rate guarantee.
