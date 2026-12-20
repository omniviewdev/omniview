// The kit's Tree on the real `ui-next` parts page, in WebKit and Chromium at 1440 x 900 and 1280 x 800: indent, gutter, row height in both densities, edge-to-edge selection and a window of ten thousand rows
// (docs/ui-next/status/settings-k3.md). It reads the ui-next build the shard makes. It has no negative controls.
export const units = [
  {
    id: 'tree',
    name: 'Probe the kit Tree geometry in both engines',
    script: 'packages/kit/probes/tree-probe.mjs',
    env: { DIST: '$PROBE_DIST', REPORT: '$RUNNER_TEMP/tree-probe.json' },
    seconds: 60,
  },
];
