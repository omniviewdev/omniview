// The kit's BrandMark part: the owner's artwork of a brand, in the version for the theme, on the real ui-next parts page (the examples `Mark`, `Sizes` and `WithoutMark`), in WebKit and Chromium at 1440 x 900 and
// 1280 x 800, in all nine themes: one version drawn at a time, the blue one in the three light themes and the white one in the six dark ones (read from the image the page draws), decoded and laid out, 16 px in a tile of
// 16 or 20 and 20 px in a tile of 24, a glyph and no image for a kind with no mark, and no error on the page. It reads the ui-next build the shard makes (DIST).

export const units = [
  {
    id: 'brand-mark',
    name: 'Probe the brand mark part on the parts page',
    script: 'packages/kit/probes/brand-mark-probe.mjs',
    env: { DIST: '$PROBE_DIST', REPORT: '$RUNNER_TEMP/brand-mark-probe.json' },
    seconds: 15,
  },

  // The negative controls of the brand mark probe: each plants one fault in the page after it loaded (a light theme that draws the version for a dark one, an image stretched past the size of a glyph) and the fault
  // trips the one assertion it is named for and no other. With that assertion removed (ASSERTION_OFF=says) nothing is left (exit 1, NOT DETECTED). Chromium and WebKit at 1440 x 900.
  {
    id: 'brand-mark-controls',
    name: 'Probe that the brand mark probe sees a mark that is wrong',
    script: 'packages/kit/probes/brand-mark-probe.mjs',
    env: { DIST: '$PROBE_DIST' },
    controls: ['light-shows-dark-version', 'image-stretched'],
    plants: 'page',
    seconds: 30,
  },
];
