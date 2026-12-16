# Run visuals · local component experiment

Goal: test reusable activity, pipeline, timeline and graph feedback in the desktop design lab. Worktree `/Users/joshuapare/Repos/omniviewdev/worktrees/helm-lab/host`, branch `wip/run-visuals`, based on `main` at `61de38264`. This research is not an accepted tracker row or a public release.

## Progress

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

## Review evidence, not release clearance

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

## Dev tools

The adjacent private UI Next lab builds against this worktree. Its Playwright tour exercises the public Kit entry in Chromium and WebKit. No installed provider or native window is implied.

The lab's `ui/bench/run.mjs [kit-dist]` bundles the public production entry and measures warmed synchronous updates, forced layout, frame intervals, focus continuity and simultaneous animation counts. `ui/bench/replay.mjs [lab-dist]` uses the running page's real replay controls and wall clock. Compare runs serially on the same machine. Neither is a host CI probe or a native frame-rate guarantee.
