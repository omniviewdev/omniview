export const units = [
  {
    id: 'theme-surface',
    name: 'Check translucent surface paint on opaque backgrounds in Chromium and WebKit',
    script: 'packages/kit/probes/theme-surface-probe.mjs',
    seconds: 6, // Initial estimate for two browser launches; no fixture build.
  },
];
