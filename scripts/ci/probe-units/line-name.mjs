const script = 'packages/kit/probes/line-name-probe.mjs';

export const units = [
  {
    id: 'line-name',
    name: 'Measure that the name of an object stays in its line at every width',
    script,
    seconds: 60,
  },
  {
    id: 'line-name-control',
    name: 'Detect a name that gives way to nothing and one with a hole after it',
    script,
    controls: ['gone', 'hole'],
    plants: 'page',
    seconds: 20,
  },
];
