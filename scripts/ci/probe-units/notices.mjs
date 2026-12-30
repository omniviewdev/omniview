// The toast layer (O1b-1) and the notification centre (O1b-2): the real shell with its panel and its command palette and the real `Toasts`, bell and centre over the notices model (ui-next/shell/probes/notices-fixture.tsx).
// What each scene says (the centre's against the mock's words, mock-notice-centre.json), axe, the keyboard path (F6 reaches the toasts last, Tab, Escape and the focus given back), what a toast lives for and what holds it
// (a clock the probe drives), what a screen reader is told, what 50 notices in one tick cost, where the stack stands, and a closed centre that holds no listener, observer or timer; at 1440 x 900 and 1280 x 800 in both
// engines. It builds its own fixtures (production, and development for the commit counts), so it does not read PROBE_DIST.

export const units = [
  {
    id: 'notices-webkit',
    name: 'Probe the toasts and the notification centre: what they say, their keys, lifetimes, placement and costs (WebKit)',
    script: 'ui-next/shell/probes/notices-probe.mjs',
    env: {
      ENGINES: 'webkit',
      FONT_DELAY_MS: '40',
      REPORT: '$RUNNER_TEMP/notices-webkit-probe.json',
    },
    seconds: 370,
  },
  {
    id: 'notices-chromium',
    name: 'Probe the toasts and the notification centre: what they say, their keys, lifetimes, placement and costs (Chromium)',
    script: 'ui-next/shell/probes/notices-probe.mjs',
    env: {
      ENGINES: 'chromium',
      FONT_DELAY_MS: '40',
      REPORT: '$RUNNER_TEMP/notices-chromium-probe.json',
    },
    seconds: 255,
  },

  // The negative controls of the toast probe, each perturbs one measured value in the page after it loaded and passes only when the probe sees it, on the section that must (Chromium, 1440 x 900); with that assertion
  // dropped (ASSERTION_OFF) it is not detected. The toast layer's: a failure that is not an alert, a layer that is not live, an announcement made twice, a toast
  // that takes the focus, F6 that reaches the toasts first, a focus not given back, a failure that closes by itself, a pointer that does not hold the clock, a hold that outlives its toast, a stack drawn over the palette, a
  // timer left after the stack is empty, a control that moves, a stack that does not avoid a control, a toast over a control's centre, a hidden stack that is still an F6 stop.
  {
    id: 'notices-controls-toast',
    name: 'Probe that the toast probe sees a toast layer that is wrong',
    script: 'ui-next/shell/probes/notices-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: [
      'no-alert',
      'no-live',
      'told-twice',
      'steals-focus',
      'f6-first',
      'no-restore',
      'sticky-closes',
      'no-hold',
      'hover-stuck',
      'modal-leaks',
      'timer-left',
      'layout-shift',
      'no-avoid',
      'covers',
      'yield-stop',
      'yield-expires',
      'yield-drops-focus',
    ],
    plants: 'page',
    seconds: 110,
  },

  // The notification centre's: a bell dot that is a number, an unnamed dialog, a centre that Escape does
  // not close, a focus not given back to the bell, a press outside that does not close it, two tab stops in the list, a listener and a timer left after it closes, a second commit for a new notice, an open that takes over
  // two frames. Each control builds the fixtures and runs one part of the section.
  {
    id: 'notices-controls-centre',
    name: 'Probe that the toast probe sees a notification centre that is wrong',
    script: 'ui-next/shell/probes/notices-probe.mjs',
    env: { FONT_DELAY_MS: '40' },
    controls: [
      'centre-bell-number',
      'centre-no-name',
      'centre-escape',
      'centre-focus',
      'centre-outside',
      'centre-two-stops',
      'centre-listener-left',
      'centre-timer-left',
      'centre-second-commit',
      'centre-slow-open',
    ],
    plants: 'page',
    seconds: 110,
  },
];
