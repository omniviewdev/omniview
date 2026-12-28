// The Plugins page (PL1) in WebKit and Chromium at 1440 x 900 and 1280 x 800: its colours follow the theme, axe finds nothing, the keyboard does what it must, and what the page costs.
export const units = [
  {
    id: 'plugins-page',
    name: 'Probe the Plugins page: its theme colours, axe and keyboard',
    script: 'ui-next/shell/probes/plugins-page-probe.mjs',
    env: {
      FONT_DELAY_MS: '40',
      SECTIONS: 'tokens,a11y,keyboard',
      REPORT: '$RUNNER_TEMP/plugins-page-probe.json',
    },
    seconds: 155,
  },

  // What the page costs, in counts: a list of 200 plugins mounts in one commit and one batch of DOM changes; one event for one plugin renders one row in one commit and changes no node outside it; the command that opens the page has the list
  // in the document in its first commit and by the first animation frame, in one batch; and an idle page makes no commit, timer, frame or DOM change in 3 s. WebKit and Chromium at 1440 x 900.
  {
    id: 'plugins-page-perf',
    name: 'Probe what the Plugins page costs',
    script: 'ui-next/shell/probes/plugins-page-perf-probe.mjs',
    env: { FONT_DELAY_MS: '40', REPORT: '$RUNNER_TEMP/plugins-page-perf-probe.json' },
    seconds: 160,
  },

  // The negative controls of the tokens, axe and the keyboard: a colour of its own that does not follow a light theme, a button with no name, a second Tab stop in the list, and a focus that is not given back when the confirm closes.
  {
    id: 'plugins-page-controls-page',
    name: 'Probe that the Plugins page probe sees a page whose colours, names and keys are wrong',
    script: 'ui-next/shell/probes/plugins-page-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['pinned-lane', 'no-name', 'extra-stop', 'focus-lost'],
    plants: 'page',
    seconds: 65,
  },

  // The negative controls of the page's cost (all counts): a second commit after the list came in, one commit that renders two rows, a page with no seed whose list comes when the host answers (the commits and the animation frame the list is
  // in the document at), a second burned in the keydown of the command (the catastrophe's bound on milliseconds, the only one), and a timer kept while the page is on screen. Each runs the part it perturbs.
  {
    id: 'plugins-page-controls-perf',
    name: 'Probe that the Plugins page cost probe sees a page that costs too much',
    script: 'ui-next/shell/probes/plugins-page-perf-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: ['late-change', 'second-row', 'late-list', 'slow-open', 'idle-timer'],
    plants: 'page',
    seconds: 155,
  },
];
