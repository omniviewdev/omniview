# Page replacement

2026-12-20 — Goal: reduce foreground work between first meaningful data and the visible page, without speculative reads or retained stale content. Worktree `../worktrees/resource-click`, branch `wip/page-replacement`, based on host [#1459](https://github.com/omniviewdev/omniview/pull/1459). Upstream changes: [SDK #186](https://github.com/omniviewdev/plugin-sdk/pull/186), [Kubernetes #460](https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/460).

Preserve HSH-52 and MNR-K1: keep the old page through the first settle or original deadline, keep staged content inert, release subscriptions on hide, and retain focus and scroll behavior. Separate shell handoff from provider and delivery timing. Prior eager table mounting and absolute frame experiments were discarded.

2026-12-21 — The context changed on every transition to held, invalidating a departing page even when its inputs were unchanged. Give each layer a stable callback gated before layout effects. A production Shell with an 80-row, eight-column kit table opening a four-row detail rerendered the outgoing page in 16/16 trials before and 0/16 after (Chromium 4×, alternating builds, one warmup per run). No reliable wall-time win in this small fixture. Focus, inert staging and removal passed in Chromium and WebKit. PageHost, render counts and PluginHost: 113 tests passed. Next: separate teardown from incoming layout on live views; do not defer subscription cleanup.

## Live replacement, 2026-12-21

A 4× Pod trace took 127 ms from first Pull response to the next frame callback. The table read started at 32 ms and forced 11.5 ms of style and layout. Another 38 ms passed before the old layer's removal, which itself took 4 ms. Focus forced another 18 ms of style and layout. The remaining time included reveal, effects, and the wait for the frame. Across five held replacements the gap before removal was 28–42 ms. CPU samples in that gap included React render and commit, Wails calls from pinned actions and graph enrichment, and timer teardown. The trace adds overhead; those costs are not independent timers.

Keep the hold in the page island, not the whole shell. Once the lazy Relationships chunk was loaded it mounted in the detail commit. Give the primary content a paint opportunity before starting that section, cancelling pending work when its object leaves. Do not delay cleanup of existing subscriptions. No speculative requests or retained resource data.

Production server, SDK v0.55.2, kind-kind, same Kubernetes binary and UI assets, GOMAXPROCS=2 per server, Chromium 1440×900 at 4×. A serial ABBA run was slower (71 → 97 ms Pull to frame; click to Pull also moved from 67.5 to 92 ms). To reduce drift, alternate adjacent clicks on the same row across two isolated hosts, reverse the order each round, verify served bundle hashes and plugin bytes. Four rounds of four Pods and four Deployments each. First Pull after Open to first frame callback with a shown non-relationship detail section: 77.5 → 69 ms median, 6.5 ms median paired saving, faster in 23/32 pairs. Click to frame: 150 → 137.5 ms, 6.5 ms median paired saving. Catalog calls between Pull and frame: 28/32 → 0/32. No sampled skeleton or held layer left behind in paired trials. Focus was inside the shown layer in 31/32 candidate checks versus 32/32 baseline; the miss did not recur in the 16-pair focus-instrumented run. This is not a guarantee of presentation or a native WebKit result.

`ovperf local snapshot --min-samples 1` returned no binding or interaction data. Add paired comparisons by opaque navigation ID, distinguish initial detail reads from pinned actions and graph enrichment, and record hold expiry, staged layout, old-layer removal, focus, and presented frames. A Pull may include other views; correlate by view ID before attributing it to a detail.

## Staged detail and focus transfer

Keep the route header and pending timer mounted while the live source settles. Present the latest view in the commit that removes the held page, before entry focus. Deferring only the overview left a third layout: Chromium's stack trace showed `removeChild` flushing the changed chrome as the focused list left.

Matched production builds, same Kubernetes plugin, 4× Chromium CPU throttling, `GOMAXPROCS=2`, alternating order. In eight traced Pod and Deployment pairs, staged table measurements fell from eight to zero. Median layout passes before the DOM observer fell from two to one, focus from 10.0 to 0.85 ms, and style plus layout through the next frame callback from 16.7 to 12.5 ms. Both builds still did two layouts overall: the new second pass lays out the mounted rows before paint, not during focus.

In 16 separate untraced pairs, first Pull to shown DOM improved by a paired median of 10 ms (15 wins). First Pull to the next animation frame had a paired median gain of 4 ms (nine wins), but both marginal medians were 51.5 ms. Click to frame was inconclusive (104 vs 121 ms; paired median gain 2 ms). No loading flash, missed focus or lingering held layer in those trials. Pod and Deployment screenshot pairs matched pixel for pixel.

For ovperf, split forced layout by initiating stack (focused subtree removal, geometry read, focus) from normal prepaint layout. A DOM marker alone overstates the gain when rows still need layout. Measure presentation separately from the next animation frame callback.

## First-commit table rows

When one visible row plus overscan covers the list, draw the sorted rows directly without spacers. Keep observing the viewport so a burst of rows can switch to windowing in one commit. Start with unconstrained leading pins so width-only fitting can reuse the body. A narrower container can still change the pins. When the head and tail samples already cover all rows, skip ranking the same text again.

Production Shell detail fixture, three tables, seven rows, 1440×900 Chromium at 4× CPU. This isolates rendering, not Kubernetes or transport. In eight alternating traced pairs the first geometry read saw 0 → 7 rows. The later layout touched 131 → 58 objects, but the first touched 169 → 251. The browser still made three layouts through two frame callbacks. Exact column fitting needs the container and the rendered font; the change removes the late row mount, not every sizing pass. Screenshots matched pixel for pixel.

In 24 alternating pairs without geometry instrumentation, synchronous ready-to-commit time was 71.65 → 72.35 ms (median paired saving 3.2 ms). Paired renderer task time through the second frame callback fell by a median 9.44 ms. A separate instrumented run was slower to the first frame. No reliable click-latency claim. The detail probe reported the same 138 deviations in 294 checks before and after, including mock geometry differences and `/wails/custom.js` missing from the standalone server.

`ovperf sli --list` exposes frame and interaction times, not row commit counts. Capture rows present at the first geometry read, rows mounted later, and per-layout dirty object counts in local diagnostics. Split row mounts from column sizing and font changes.

## First-layout column fit

While the loading panel is mounted, a ResizeObserver reads empty tracks using the overview's own flex rules. The table uses the slot width and font to fit its first render, then checks both against its actual region before paint. No resource reads, retained data, or waiting for a measurement. A page that starts ready or beats the observer uses the existing measurement path.

Same production detail fixture, 1440×900 Chromium at 4× CPU, 24 alternating pairs after warmup. Median layouts through two frame callbacks fell from three to two (fewer in 23 pairs). Ready to first frame callback fell from 48.5 to 43.7 ms, a paired median saving of 5.3 ms (17 wins). Renderer task time fell from 69.2 to 60.6 ms, a paired saving of 10.3 ms. These intervals start after loading-panel setup, not at a Kubernetes click or actual presentation.

Eight separate trace pairs showed the 58-object correction pass in every baseline and no candidate. All three tables started at their final 760 px rather than 729, 641 and 463 px. The later 67-object layout still appeared in seven candidate traces; Chromium reported font invalidations. Record initial versus corrected widths, slot availability and font readiness separately in ovperf to distinguish these cases.

Chromium and WebKit matched baseline widths, heights and pins for ready, loading-to-ready, wrapped, narrowed and restored panes. Loading screenshots in both engines and the Chromium ready screenshot matched pixel for pixel. Both builds had the same 138 detail-probe failures out of 294 checks.

## Font activation: fixture versus application

The previous fixture omitted the three font preloads in `ui-next/index.html`. The first monospace identifier activated JetBrains Mono. Without preload, all eight Chromium traces showed two layouts and 65 font-related invalidations; with the application preloads, all eight already showed one layout and zero font invalidations. The second layout was a fixture artifact, not evidence that a running Kubernetes view paid it.

Preloading fetches the bytes but does not activate the face. Activate it without blocking shell startup, and give the page fixture the application's preload links. With identical preloads, the reveal started a font loading cycle in 8/8 baseline traces and 0/8 after the change. Chromium and WebKit passed the new guard at both widths only with early activation. Both fetched Mono once, and the detail remained usable with the font delayed or unavailable.

At 4× CPU across 24 paired reveals, median renderer task time through two frame callbacks went from 47.75 to 45.91 ms. Ready to first callback went from 38.0 to 38.5 ms. No demonstrated latency win. Layout count stayed at one, and screenshots matched. For ovperf, record whether a face was fetched, active or still loading at navigation; a `loading` event alone does not imply another layout.
