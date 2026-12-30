const script = 'packages/kit/probes/theme-gallery-probe.mjs';

export const units = [
  {
    id: 'theme-gallery',
    name: 'Paint every contract role and all four gallery stories',
    script,
    seconds: 30,
  },
  {
    id: 'theme-gallery-control',
    name: 'Detect unpainted and missing gallery specimens',
    script,
    controls: ['unpainted-axis', 'missing-axis-witness'],
    plants: 'page',
    seconds: 10,
  },
];
