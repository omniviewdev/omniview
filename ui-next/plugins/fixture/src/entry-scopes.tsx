import { useConnections } from '@omniviewdev/runtime/ui/v2';
import type { ContributionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { scopedItemsPage, scopedOverviewPage, ZONES } from './scope-pages';

// The scope fixture's bundle (`writeConnectionsPlugin(…, { scopes: true })`, build.mjs): the connections plugin (`fixture-f-conn`, `entry-connections.tsx`) with one dimension, zones, whose face is placed on its list of items, where the rows depend on what is chosen, and on its
// overview, which does not (`scope-pages.tsx`). The other bundles of the fixture carry nothing of it, so no scenario that opens the connections plugin sees a lane that says more than it did.

/** The entry this plugin has in the window's rail, written into the bundle by the build (`build.mjs`, `define`). */
declare const FIXTURE_RAIL: { readonly label: string; readonly order: number };

export const contributionV1 = {
  plugin: { name: 'Seam Connections', accent: 'blue' },
  rail: { icon: 'server', label: FIXTURE_RAIL.label, order: FIXTURE_RAIL.order },
  sidebar: {
    label: 'Seam Connections navigation',
    title: 'Connections',
    nodes: [
      { id: 'overview', label: 'Overview', icon: 'server' },
      {
        id: 'things',
        label: 'Things',
        icon: 'layers',
        children: [{ id: 'items', label: 'Items', icon: 'box' }],
      },
    ],
  },
  pages: { overview: scopedOverviewPage, items: scopedItemsPage },
  home: 'overview',
  scopes: [ZONES],
} satisfies ContributionV1;

/** The shared modules as this bundle received them: the check compares them with the host's. */
export const imports = { useConnections };
