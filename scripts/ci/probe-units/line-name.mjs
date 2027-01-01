const script = 'packages/kit/probes/line-name-probe.mjs';

export const units = [
  {
    id: 'line-name',
    name: 'Measure that the name of an object stays in its line, and that work moves nothing',
    script,
    seconds: 60,
  },
  {
    id: 'line-name-control',
    name: 'Detect a name that gives way to nothing, a hole after it and a line that work moves',
    script,
    controls: ['gone', 'hole', 'still'],
    plants: 'page',
    seconds: 20,
  },
];
