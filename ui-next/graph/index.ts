import { createGraphReads } from '@omniviewdev/runtime/api';
import { createHistoryOffer } from './offer';
import { graphPageOf, lazyBody } from './page';

// The Graph page of the window (`docs/ui-next/AGENTS.md`: one folder for the area; see README.md). `PluginHost` registers `graphPage`; `PluginHostScreen` waits for the offer as the window starts, so that `HostPageDefinition.unavailable` is answered before a saved
// tab is restored. This is all of the page that the window's entry holds: its registration, its route and the offer. The page's body is a chunk of its own, fetched when a Graph tab is first drawn (`body.ts`).

/** Whether this build has a graph history: the window asks once as it starts. A build without the history provider has none, and the page is not offered in it. */
export const graphHistoryOffer = createHistoryOffer(createGraphReads().info);

export const graphPage = graphPageOf(
  lazyBody(async () => import('./body')),
  () => graphHistoryOffer.unavailable(),
);
