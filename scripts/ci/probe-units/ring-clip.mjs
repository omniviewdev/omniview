// Focus rings on the real pages: every focusable element of the kit's parts page (from the ui-next build the shard makes) and the shell's host fixture (a list page and the
// empty window, built into the shard's BUILD_CACHE), focused with the keyboard's modality, in WebKit and Chromium at 1440 x 900 and 1280 x 800: no ring is cut by a box that clips it, none is covered by a positioned sibling, no scroll
// region draws one, and none surrounds most of the viewport. One unit walks the fixtures' and Settings' pages, three each walk a third of the parts page. The seconds are a laptop's page times, to be set from the first nightly run.
export const units = [
  {
    id: 'ring-clip-pages',
    name: 'Probe that no focus ring is cut, covered or drawn around a region on the shell and Settings pages',
    script: 'packages/kit/probes/ring-clip-probe.mjs',
    env: { ONLY: 'list,home,settings', REPORT: '$RUNNER_TEMP/ring-clip-pages-probe.json' },
    seconds: 100,
  },
  // A share in one engine is a unit: in both, a share took up to 578 s on the runner, over what a shard holds.
  ...['a', 'b', 'c'].flatMap((share) =>
    [
      ['webkit', 'WebKit', 350],
      ['chromium', 'Chromium', 240],
    ].map(([engine, words, seconds]) => ({
      id: `ring-clip-parts-${share}-${engine}`,
      name: `Probe that no focus ring is cut, covered or drawn around a region on the parts page (share ${share}, ${words})`,
      script: `packages/kit/probes/ring-clip-parts-${share}-probe.mjs`,
      env: {
        ENGINES: engine,
        DIST: '$PROBE_DIST',
        REPORT: `$RUNNER_TEMP/ring-clip-parts-${share}-${engine}-probe.json`,
      },
      seconds,
    })),
  ),

  // The negative controls: each plants one box of its own over the parts page (a focused button in a clip with no padding, a positioned sibling over a ring's edge, a scroll region that draws a ring, a ring around 80% of the viewport),
  // walks only what it planted, and trips the one assertion it is named for and no other; with ASSERTION_OFF=says the same fault passes undetected. WebKit and Chromium at 1440 x 900.
  {
    id: 'ring-clip-controls',
    name: 'Probe that the ring-clip probe sees a ring that is cut, covered, on a region or too large',
    script: 'packages/kit/probes/ring-clip-probe.mjs',
    env: { DIST: '$PROBE_DIST' },
    controls: ['clip-zero-gutter', 'covered-ring', 'scroll-region-ring', 'huge-ring'],
    plants: 'page',
    seconds: 20,
  },
];
