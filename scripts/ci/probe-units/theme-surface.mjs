const script = 'packages/kit/probes/theme-surface-probe.mjs';

export const units = [
  {
    id: 'theme-surface',
    name: 'Check translucent surface paint on opaque backgrounds and sticky table cells against ordinary cells in Chromium and WebKit',
    script,
    seconds: 10, // 5.2 s measured locally under load: two browser launches, nine themes x six settings x four samples, plus the glass report.
  },
  {
    id: 'theme-surface-control',
    name: 'Detect a sticky table cell painted with the opaque island plane',
    script,
    controls: ['opaque-sticky'],
    plants: 'page',
    seconds: 5,
  },
];
