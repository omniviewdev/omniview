// Text selection in the new UI, in WebKit and Chromium at 1440 x 900 and 1280 x 800: dragging the bottom panel's splitter or a pane sash selects nothing, a real drag across chrome (the sidebar, the tab, the page's title and table rows, the
// status bar, the panel's header) selects no text, a word in a search field still selects, and, once the fixture draws one, text that carries `data-ov-selectable` still selects (until then that assertion says it was skipped). It builds its own
// fixtures, so it does not read PROBE_DIST. It has no negative controls: a control needs a clean run, and the run is red in WebKit until the change this probe accompanies.
export const units = [
  {
    id: 'selection',
    name: 'Probe that a resize handle selects no text, that chrome is not selectable and that inputs and opted-in text are',
    script: 'ui-next/shell/probes/selection-probe.mjs',
    env: { REPORT: '$RUNNER_TEMP/selection-probe.json' },
    // An estimate, not a runner's number: 55 s measured on a laptop under load, 7 s of it the build of the fixtures. Set it from the first nightly run's shard summary.
    seconds: 60,
  },
];
