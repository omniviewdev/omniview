const script = 'packages/kit/probes/editor-probe.mjs';

export const units = [
  {
    id: 'editor',
    name: 'Probe editor hover frames and Find geometry',
    script,
    env: { REPORT: '$RUNNER_TEMP/editor-probe.json' },
    seconds: 20,
  },
  {
    id: 'editor-controls',
    name: 'Detect translucent hover, a one-frame thumb change, and a small Find Close glyph',
    script,
    controls: ['hover-fade', 'hover-thumb-frame', 'find-small-close-glyph'],
    plants: 'page',
    seconds: 35,
  },
];
