import { createGraphReads, graphHistoryFollower, ResourceClient } from '@omniviewdev/runtime/api';
import { recordedConnections } from '../shell/settings/runtime';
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
  history: reads,
  kinds: createKindsPort({
    /* eslint-disable @typescript-eslint/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away */
    catalog: (plugin, route) => ResourceClient.Catalog(plugin, { route }),
    /* eslint-enable @typescript-eslint/promise-function-async */
  }),
  // The list of the connections whose history is recorded, made when the first Graph page opens and shared by every Graph tab of the window.
  recorded: recordedConnections,
  clock: { now: () => Date.now(), tick: () => performance.now() },
  timers: {
    after: (ms, run) => {
      const timer = setTimeout(run, ms);
      return () => {
        clearTimeout(timer);
      };
    },
  },
  // What tells the page that what the host records of its connection, and what it holds of its history, changed (the host's signal); made when the first page follows, so that nothing is asked of the page's globals when this file is loaded.
  follower: {
    onChange: (target, listener, options) => graphHistoryFollower().onChange(target, listener, options),
    onLive: (target, listener) => graphHistoryFollower().onLive(target, listener),
  },
  unavailable: () => graphHistoryOffer.unavailable(),
});
