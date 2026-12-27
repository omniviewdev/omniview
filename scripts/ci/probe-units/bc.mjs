// The kit's Chip, Status, MissingValue, KindTile, QuickFilters (with RovingGroup) and MiddleEllipsis in WebKit and Chromium at 1440 x 900 and 1030 x 720: element counts, no write to <html> or <body>, the accessibility tree, axe-core,
// and at 1440 x 900 the roving keyboard traces and axe in the nine themes. It reads the ui-next build the shard makes. It has no negative controls.
export const units = [
  {
    id: 'bc-webkit-1440',
    name: 'Probe the element counts, root writes, keyboard traces and accessibility of the chip, status, missing value, kind tile, quick filters and middle ellipsis (WebKit, 1440 x 900)',
    script: 'packages/kit/probes/kit-probe-bc.mjs',
    env: { ENGINES: 'webkit', VIEWPORTS: '1440x900', DIST: '$PROBE_DIST', REPORT: '$RUNNER_TEMP/bc-webkit-1440-probe.json' },
    seconds: 390,
  },
  {
    id: 'bc-webkit-1030',
    name: 'Probe the element counts, root writes, keyboard traces and accessibility of the chip, status, missing value, kind tile, quick filters and middle ellipsis (WebKit, 1030 x 720)',
    script: 'packages/kit/probes/kit-probe-bc.mjs',
    env: { ENGINES: 'webkit', VIEWPORTS: '1030x720', DIST: '$PROBE_DIST', REPORT: '$RUNNER_TEMP/bc-webkit-1030-probe.json' },
    seconds: 240,
  },
  {
    id: 'bc-chromium',
    name: 'Probe the element counts, root writes, keyboard traces and accessibility of the chip, status, missing value, kind tile, quick filters and middle ellipsis (Chromium)',
    script: 'packages/kit/probes/kit-probe-bc.mjs',
    env: { ENGINES: 'chromium', DIST: '$PROBE_DIST', REPORT: '$RUNNER_TEMP/bc-chromium-probe.json' },
    seconds: 330,
  },
];
