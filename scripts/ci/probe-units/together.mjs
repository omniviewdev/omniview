const script = 'ui-next/shell/probes/together-probe.mjs';

export const units = [
  {
    id: 'together',
    name: 'Probe one list over ten connections with 50,000 rows in the whole window, in WebKit and Chromium',
    script,
    seconds: 90,
  },
  {
    id: 'together-controls',
    name: 'Detect a list over several connections whose rows jump and one without the column of the connections',
    script,
    controls: ['hidden-owner', 'row-jumps'],
    env: { ENGINES: 'webkit' },
    plants: 'page',
    seconds: 120,
  },
];
