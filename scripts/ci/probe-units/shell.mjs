// The shell frame against the pinned mock reference (ui-next/shell/probes/mock-shell.json): the window, the top row, the rail, the sidebar, the island, the lane, the page and the status bar, at the reference's two viewports
// until the probe viewports switch (tracker row N23). It builds its own fixtures (the repository's `vite build` of ui-next/shell/probes/*.html, once for production and once for React's development build, which the commit
// counts read), so it does not read PROBE_DIST. Linux Chromium needs the hinting flag the kit probes use, which the probes pass themselves. It also reads the right region (LH4b: the kit's InspectorPanel beside the page, its landmark, focus
// and keys, the least window, axe) and a sidebar with more trees (panes-checks.mjs: the division, the drag, the keys, closing, F6, the collapsed column) at 1440 x 900 and 1280 x 800, whatever the frame's viewports are.
export const units = [
  {
    id: 'shell',
    name: 'Probe the shell frame against the pinned mock reference',
    script: 'ui-next/shell/probes/shell-probe.mjs',
    env: { REPORT: '$RUNNER_TEMP/shell-probe.json' },
    seconds: 130,
  },

  // The negative controls of the right region (inspector-checks.mjs), each a fault planted in the loaded page and seen by the assertion it is named for and by no other (exit 0 detected, 1 NOT DETECTED, 2 another assertion trips,
  // 3 the clean run trips it; ASSERTION_OFF=says takes the control's own assertion out and it must print NOT DETECTED): `inspector-overlay` (the region lies over the page's right edge and the page keeps its width: `inspector.beside`)
  // and `inspector-unfocused` (the focus is taken out of the region as soon as it is drawn: `inspector.focus`). The section of the right region only, at 1440 x 900, in WebKit AND Chromium (AGENTS rule 25): one process for each control
  // runs both engines, says each engine's verdict and exits with the first that is not 0. `seconds` is an estimate (about 5 s measured on a laptop with the shared build): set it from the first nightly run's shard summary.
  {
    id: 'shell-controls',
    name: 'Probe that the shell probe sees a right region that overlays the page and one that does not take the focus',
    script: 'ui-next/shell/probes/shell-probe.mjs',
    controls: ['inspector-overlay', 'inspector-unfocused'],
    plants: 'page',
    seconds: 15,
  },
];
