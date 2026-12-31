// The kit's parts on the real `ui-next` page: tokens, counts, keyboard, accessibility with axe-core and the geometry of each part. It reads the ui-next
// build the shard makes. Its negative controls are of the view frame's gaps.
export const units = [
  {
    id: 'kit-webkit-1440',
    name: 'Probe the parts in a real engine: tokens, counts, keyboard, accessibility and their geometry (WebKit, 1440x900)',
    script: 'packages/kit/probes/kit-probe.mjs',
    env: {
      ENGINES: 'webkit',
      VIEWPORTS: '1440x900',
      DIST: '$PROBE_DIST',
      REPORT: '$RUNNER_TEMP/kit-webkit-1440-probe.json',
    },
    seconds: 420,
  },
  {
    id: 'kit-webkit-1030',
    name: 'Probe the parts in a real engine: tokens, counts, keyboard, accessibility and their geometry (WebKit, 1030x720)',
    script: 'packages/kit/probes/kit-probe.mjs',
    env: {
      ENGINES: 'webkit',
      VIEWPORTS: '1030x720',
      DIST: '$PROBE_DIST',
      REPORT: '$RUNNER_TEMP/kit-webkit-1030-probe.json',
    },
    seconds: 300,
  },
  {
    id: 'kit-chromium',
    name: 'Probe the parts in a real engine: tokens, counts, keyboard, accessibility and their geometry (Chromium)',
    script: 'packages/kit/probes/kit-probe.mjs',
    env: {
      ENGINES: 'chromium',
      DIST: '$PROBE_DIST',
      REPORT: '$RUNNER_TEMP/kit-chromium-probe.json',
    },
    seconds: 300,
  },
  {
    id: 'kit-controls',
    name: "Probe that the kit probe sees the view frame's gaps and the color of a cut name go wrong",
    script: 'packages/kit/probes/kit-probe.mjs',
    env: { DIST: '$PROBE_DIST' },
    controls: ['fill-gap', 'strip-padding', 'bottom-inset', 'cut-name-color'],
    plants: 'page',
    seconds: 20,
  },
];
