// The kit's Chip, Status, MissingValue, KindTile, QuickFilters (with RovingGroup) and MiddleEllipsis in WebKit and Chromium at 1440 x 900 and 1030 x 720: element counts, no write to <html> or <body>, the accessibility tree, axe-core,
// and at 1440 x 900 the roving keyboard traces and axe in the nine themes. It reads the ui-next build the shard makes. It has no negative controls.
export const units = [
  {
    id: 'bc',
    name: 'Probe the element counts, root writes, keyboard traces and accessibility of the chip, status, missing value, kind tile, quick filters and middle ellipsis',
    script: 'packages/kit/probes/kit-probe-bc.mjs',
    env: { DIST: '$PROBE_DIST', REPORT: '$RUNNER_TEMP/bc-probe.json' },
    seconds: 200,
  },
];
