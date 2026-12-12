const script = 'packages/kit/probes/theme-gallery-probe.mjs';

export const units = [
  { id: 'theme-gallery', name: 'Paint every contract role and all four gallery stories', script, seconds: 30 },
  { id: 'theme-gallery-control', name: 'Detect a chart axis with no painted stroke', script, controls: ['unpainted-axis'], plants: 'page', seconds: 6 },
];
