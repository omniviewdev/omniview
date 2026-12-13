# TABS-SEG: segmented variant of the kit Tabs

Goal: `variant="segmented"` on `Tabs`: the faces in one well of the control height with a sliding thumb; first motion tokens.
Worktree: `../worktrees/tabs-segmented`. Branch: `feat/tabs-segmented`.

- 2026-12-13: red tests committed; variant, motion tokens (`--ov-duration-short` 150 ms, `--ov-easing-standard`, 0 ms under reduced motion), examples `Segmented` and `SegmentedBesideControls` done. Kit `verify` green.
- 2026-12-13: visual check on `/?screen=parts&part=Tabs` (dev server, Tern WebKit view): 28 px outside, same top and height as a `SegmentedControl` beside it at text sizes 80 to 110 (29.1 px for the control at 125 %, the strip stays 28); thumb within 0.2 px of the selected face; checked in void, light, solarized-light, high-contrast-dark, high-contrast-light.
- 2026-12-13: perf (load average 8 to 12): Chromium, 40 switches: 10 layouts per switch (one per transition frame) against 1.15 for plain; layout 0.94 ms and paint 2.1 ms per switch in total; 0 frames over 20 ms in either engine. WebKit frame p99 18 ms for both variants.
- Not run: kit probe, baseline probe, real host with real data (the variant is not used on a screen yet).

## Dev tools
- `/tmp/tabs-perf/bench.mjs`: Playwright bench, plain vs segmented, CDP metrics and trace in Chromium, frame gaps in WebKit, reduced-motion duration. Run from the worktree root against `OMNIVIEW_UI=next pnpm dev`.
