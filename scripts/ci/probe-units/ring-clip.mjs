// Focus rings on the real pages (docs/ui-next/status/ux-layout.md): every focusable element of the kit's parts page (from the ui-next build the shard makes) and the shell's host fixture (a list page and the
// empty window, built into the shard's BUILD_CACHE), focused with the keyboard's modality, in WebKit and Chromium at 1440 x 900 and 1280 x 800: no ring is cut by a box that clips it, none is covered by a positioned sibling, no scroll
// region draws one, and none surrounds most of the viewport. The seconds are an estimate until the first nightly run.
export const units = [
  {
    id: 'ring-clip',
    name: 'Probe that no focus ring is cut, covered or drawn around a region',
    script: 'packages/kit/probes/ring-clip-probe.mjs',
    env: { DIST: '$PROBE_DIST', REPORT: '$RUNNER_TEMP/ring-clip-probe.json' },
    seconds: 240,
  },

  // The negative controls: each plants one box of its own over the parts page (a focused button in a clip with no padding, a positioned sibling over a ring's edge, a scroll region that draws a ring, a ring around 80% of the viewport),
  // walks only what it planted, and trips the one assertion it is named for and no other; with ASSERTION_OFF=says the same fault passes undetected. WebKit and Chromium at 1440 x 900.
  {
    id: 'ring-clip-controls',
    name: 'Probe that the ring-clip probe sees a ring that is cut, covered, on a region or too large',
    script: 'packages/kit/probes/ring-clip-probe.mjs',
    env: { DIST: '$PROBE_DIST' },
    controls: ['clip-zero-gutter', 'covered-ring', 'scroll-region-ring', 'huge-ring'],
    plants: 'page',
    seconds: 60,
  },
];
