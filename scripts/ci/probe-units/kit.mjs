// The kit's parts on the real `ui-next` page: tokens, counts, keyboard, accessibility with axe-core and the geometry of each part. It reads the ui-next
// build the shard makes. It has no negative controls.
export const units = [
  {
    id: 'kit',
    name: 'Probe the parts in a real engine: tokens, counts, keyboard, accessibility and their geometry',
    script: 'packages/kit/probes/kit-probe.mjs',
    env: { DIST: '$PROBE_DIST', REPORT: '$RUNNER_TEMP/kit-probe.json' },
    seconds: 185,
  },
];
