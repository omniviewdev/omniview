// The random walks through the window (ui-next/shell/probes/one-place-probe.mjs): 40 seeds of 60 steps, in jsdom. The unit suite has one short walk of a fixed seed, on which the faults it is for are seen; the many are too long for it.
// The seconds are an estimate: 95 and 116 s in a container of two CPUs.

export const units = [
  {
    id: 'one-place',
    name: 'Walk through the window at random',
    script: 'ui-next/shell/probes/one-place-probe.mjs',
    seconds: 120,
  },
];
