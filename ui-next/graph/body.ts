import { createGraphReads, GraphQueryClient, ResourceClient } from '@omniviewdev/runtime/api';
import { liveStatus, recordedConnections } from '../shell/settings/runtime';
import { createKindsPort } from './kinds';
import { createGraphBody } from './view/GraphPage';

// The body of the Graph page, made over the real window: the one chunk the window fetches when a Graph tab is first drawn (`page.tsx`, `lazyBody`; README.md, "Loading"). It is the module's default export, which is what `lazy` reads. What the window needs
// before it is loaded is `index.ts` and `page.tsx`, and nothing there imports this file or what it imports (`lazy.test.ts`).

// A saved tab and a link name a resource by an address whose authority was current when they were made; the host issues a new one when it starts, so the reads that name a resource are made with the current authority (README.md, "Saved routes and the
// authority"). The reads are called when the page asks, not when this file is loaded.
const reads = createGraphReads();

export default createGraphBody({
  // A relationship's card asks why its ends are linked of the two resources as the picture holds them, with the authority that its own read gave them.
  history: { ...reads, explain: GraphQueryClient.Explain },
  authority: ResourceClient.ResolveTarget,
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
});
