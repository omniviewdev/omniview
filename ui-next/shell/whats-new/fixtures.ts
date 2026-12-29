import type { Change, Release } from './core/types';

// Releases for the tests: a large one, a patch with one picture, fixes, and one that nobody notices.

export const change = (id: string, more: Partial<Change> = {}): Change => ({
  id,
  kind: 'fixed',
  area: 'shell',
  title: `The ${id}`,
  text: `What the ${id} is.`,
  ...more,
});

const media = (file: string, digit: string) => ({
  file,
  width: 1500,
  height: 941,
  bytes: 1000,
  sha256: digit.repeat(64),
});

const areas = {
  shell: { label: 'Window', icon: 'panel-left' },
  terminal: { label: 'Terminal', icon: 'square-terminal' },
};

export const RELEASES: readonly Release[] = [
  {
    version: '0.37.0',
    base: '0.36.0',
    areas,
    changes: [
      change('topology', {
        kind: 'new',
        title: 'Topology',
        highlight: 1,
        media: media('time.webp', 'a'),
        alt: 'A Deployment at an earlier time',
        callouts: [{ x: 54, y: 90, text: 'Drag to an earlier time' }],
        open: 'Data sources',
      }),
      change('themes', {
        kind: 'new',
        title: 'Themes',
        highlight: 2,
        media: media('themes.webp', 'b'),
        alt: 'One page in four themes',
      }),
      change('access', { kind: 'changed', action: 'Check the access of each connection.' }),
      change('search', { kind: 'improved', area: 'terminal', title: 'Search' }),
      change('sdk', { audience: 'plugin-author' }),
    ],
  },
  {
    version: '0.37.1',
    areas,
    changes: [
      change('fix-all', {
        kind: 'new',
        title: 'Fix all',
        highlight: 1,
        media: media('f.webp', 'c'),
        alt: 'Fix all',
      }),
      change('topology-crash', { since: '0.37.0' }),
    ],
  },
  { version: '0.37.2', areas, changes: [change('leak', { kind: 'security', severity: 'high' })] },
  {
    version: '0.37.3',
    areas: {},
    changes: [],
    why: 'Passes on the traces that plugins record.',
    maintenance: { changes: 5, dependencies: [{ name: 'Go', from: '1.27.3', to: '1.27.4' }] },
  },
];
