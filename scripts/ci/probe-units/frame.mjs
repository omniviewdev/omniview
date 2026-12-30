const script = 'ui-next/shell/probes/frame-probe.mjs';

export const units = [
  {
    id: 'frame',
    name: 'Probe that the tab on screen is one shape with its page in the new frame, wherever it stands in the strip, in WebKit and Chromium',
    script,
    seconds: 130,
  },
  {
    id: 'frame-controls',
    name: 'Detect a tab with a round foot and one whose curves are cut',
    script,
    controls: ['round-foot', 'cut-foot'],
    env: { ENGINES: 'webkit' },
    plants: 'page',
    seconds: 140,
  },
];
