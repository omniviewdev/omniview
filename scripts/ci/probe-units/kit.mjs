// The kit's parts on the real `ui-next` page: tokens, counts, keyboard, accessibility with axe-core and the geometry of each part. It reads the ui-next
// build the shard makes. It has no negative controls.
export const units = [
  {
    id: 'kit-webkit',
    name: 'Probe the parts in a real engine: tokens, counts, keyboard, accessibility and their geometry (WebKit)',
    script: 'packages/kit/probes/kit-probe.mjs',
    env: { ENGINES: 'webkit', DIST: '$PROBE_DIST', REPORT: '$RUNNER_TEMP/kit-webkit-probe.json' },
    seconds: 300,
  },
  {
    id: 'kit-chromium',
    name: 'Probe the parts in a real engine: tokens, counts, keyboard, accessibility and their geometry (Chromium)',
    script: 'packages/kit/probes/kit-probe.mjs',
    env: { ENGINES: 'chromium', DIST: '$PROBE_DIST', REPORT: '$RUNNER_TEMP/kit-chromium-probe.json' },
    seconds: 300,
  },
];
