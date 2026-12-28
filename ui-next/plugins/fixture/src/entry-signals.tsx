import type { ContributionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { signalsPage } from './signals-pages';

// The signals fixture's bundle (`fixture-h-signals`, build.mjs): a rail entry, a sidebar with one entry and one page (signals-pages.tsx).

export const contributionV1 = {
  plugin: { name: 'Seam Signals', accent: 'blue' },
  rail: { icon: 'activity', label: 'Seam Signals', order: 40 },
  sidebar: {
    label: 'Seam Signals navigation',
    title: 'Signals',
    nodes: [
      {
        id: 'things',
        label: 'Things',
        icon: 'layers',
        children: [{ id: 'signals', label: 'Signals', icon: 'activity' }],
      },
    ],
  },
  pages: { signals: signalsPage },
  home: 'signals',
} satisfies ContributionV1;
