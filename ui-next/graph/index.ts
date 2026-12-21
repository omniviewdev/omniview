import { createGraphReads, GraphQueryClient, ResourceClient } from '@omniviewdev/runtime/api';
import { liveStatus, recordedConnections } from '../shell/settings/runtime';
import { createKindsPort } from './kinds';
import { createHistoryOffer } from './offer';
import { createGraphPage } from './view/GraphPage';

// The Graph page of the window (`docs/ui-next/AGENTS.md`: one folder for the area; strings in `words.ts`; see README.md). `PluginHost` registers `graphPage`; `PluginHostScreen` waits for the offer as the window starts, so that
// `HostPageDefinition.unavailable` is answered before a saved tab is restored.

// A saved tab and a link name a resource by an address whose authority was current when they were made; the host issues a new one when it starts, so the reads that name a resource are made with the current authority (README.md, "Saved routes and the
// authority"). The reads are called when the page asks, not when this file is loaded.
const reads = createGraphReads();

/** Whether this build has a graph history: the window asks once as it starts. A build without the history provider has none, and the page is not offered in it. */
export const graphHistoryOffer = createHistoryOffer(reads.info);

export const graphPage = createGraphPage({
  // A relationship's card asks why its ends are linked of the two resources as the picture holds them, with the authority that its own read gave them.
  history: { ...reads, explain: GraphQueryClient.Explain },
  kinds: createKindsPort({
    /* oxlint-disable typescript/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away */
    catalog: (plugin, route) => ResourceClient.Catalog(plugin, { route }),
    /* oxlint-enable typescript/promise-function-async */
  }),
  // The list of the connections whose history is recorded, made when the first Graph page opens and shared by every Graph tab of the window.
  recorded: recordedConnections,
  liveStatus,
  clock: { now: () => Date.now(), tick: () => performance.now() },
  timers: {
    after: (ms, run) => {
      const timer = setTimeout(run, ms);
      return () => {
        clearTimeout(timer);
      };
    },
  },
  unavailable: () => graphHistoryOffer.unavailable(),
});
