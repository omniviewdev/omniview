import type { ContributionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { connectionSettingsPage } from './connection-settings-pages';
import { contributionV1 as connections } from './entry-connections';

// The connection settings fixture's bundle (`fixture-f-conn` built with `{ connectionSettings: true }`, build.mjs; LH5): everything the connections fixture has, which is what a plugin that declares none is, and one page more, `connection-settings`, read in no connection
// (`connection-settings-pages.tsx`), with its own leaf in the sidebar. It is a bundle of its own, written only on request, so that no scenario of the seam that opens the connections fixture sees a plugin that says more than it did.

export const contributionV1 = {
  ...connections,
  sidebar: {
    ...connections.sidebar,
    nodes: [
      ...connections.sidebar.nodes,
      { id: 'connection-settings', label: 'Connection settings', icon: 'settings' },
    ],
  },
  pages: { ...connections.pages, 'connection-settings': connectionSettingsPage },
} satisfies ContributionV1;
