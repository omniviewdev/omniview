// The edges of a view (docs/ui-next/decisions.md R21): the shell's real parts around invented content (ui-next/shell/probes/view-edges-fixture.tsx), in WebKit and Chromium at 1000, 1440, 1568 and 1920 px, with short and with long content,
// with the app's own scrollbar and with one that the system draws over the content. The content stands as far from the right edge as from the left, to 0.5 px, and at the same place whether it scrolls or not; the lane of the bar lies within the
// right inset; the rows of the sidebar's lists keep their 6 px. It builds its own fixture, so it does not read PROBE_DIST. THE SECONDS ARE ESTIMATES.
export const units = [
  {
    id: 'view-edges',
    name: 'Probe that every view stands as far from its right edge as from its left, whether it scrolls or not',
    script: 'ui-next/shell/probes/view-edges-probe.mjs',
    env: { REPORT: '$RUNNER_TEMP/view-edges-probe.json' },
    seconds: 150,
  },
  // Each control is one change to the page before it is read, and passes only when the assertion that it is named for sees it: a body with a gutter of its own, and a plugin's own scroller that the page host did not find (`inset`), a bar with no lane kept (`still`), a lane as wide as the system's bar
  // (`lane`), and the lane of a view on a list of rows (`rows`).
  {
    id: 'view-edges-controls',
    name: 'Probe that the probe of the edges sees a view whose edges are wrong',
    script: 'ui-next/shell/probes/view-edges-probe.mjs',
    plants: 'page',
    controls: ['padded-body', 'own-unfound', 'late-bar', 'system-bar', 'wide-row-lane'],
    seconds: 60,
  },
];
