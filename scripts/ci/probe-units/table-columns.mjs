const script = 'packages/kit/probes/table-columns-probe.mjs';

export const units = [
  {
    id: 'table-columns',
    name: 'Measure that the columns of a table fill its row at every width',
    script,
    seconds: 60,
  },
  {
    id: 'table-columns-control',
    name: 'Detect a table that ends early and a cell that is cut beside free room',
    script,
    controls: ['short', 'cut'],
    plants: 'page',
    seconds: 20,
  },
];
