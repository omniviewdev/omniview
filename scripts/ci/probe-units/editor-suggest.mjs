const script = 'packages/kit/probes/editor-suggest-probe.mjs';

export const units = [
  {
    id: 'editor-suggest',
    name: 'Probe what the keys do while the editor lists completions',
    script,
    // Initial estimate; take the runner's seconds from the first nightly shard.
    seconds: 45,
  },
  {
    id: 'editor-suggest-controls',
    name: 'Detect a completion that Enter writes and nobody chose',
    script,
    controls: ['first-row-marked'],
    plants: 'page',
    seconds: 10,
  },
];
