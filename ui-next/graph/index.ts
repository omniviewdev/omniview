import { GraphHistoryClient, graphHistoryFollower, ResourceClient } from '@omniviewdev/runtime/api';
import { createRecordedStore, type RecordedStore } from '../shell/settings/model/recordedConnections';
import { runtimeClient } from '../shell/settings/runtime';
import { withCurrentAuthority } from './authority';
import { createKindsPort } from './kinds';
import { createHistoryOffer } from './offer';
import { createGraphPage } from './view/GraphPage';

// The Graph page of the window (`docs/ui-next/AGENTS.md`: one folder for the area; strings in `words.ts`; see README.md). `PluginHost` registers `graphPage`; `PluginHostScreen` waits for the offer as the window starts, so that
// `HostPageDefinition.unavailable` is answered before a saved tab is restored.

// graph-history: remove at publication
/** Whether this build has a graph history: the window asks once as it starts. */
export const graphHistoryOffer = createHistoryOffer(async (request) => GraphHistoryClient.Info(request));

/** The list of the connections whose history is recorded, made when the first Graph page opens and shared by every Graph tab of the window. */
let recorded: RecordedStore | undefined;
const recordedStore = (): RecordedStore => {
  recorded ??= createRecordedStore(runtimeClient());
  return recorded;
};

export const graphPage = createGraphPage({
  // A saved tab and a link name a resource by an address whose authority was current when they were made; the host issues a new one when it starts, so the reads that name a resource are made with the current authority (`authority.ts`). The reads are called when the page asks, not when this file is loaded, and answer the client's own cancellable promise: the model ends a read it no longer wants, and an async wrapper would drop the `cancel`.
  history: withCurrentAuthority(
    {
      /* eslint-disable @typescript-eslint/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away */
      info: (request) => GraphHistoryClient.Info(request),
      neighbourhood: (request) => GraphHistoryClient.Neighbourhood(request),
      changes: (request) => GraphHistoryClient.Changes(request),
      coverage: (request) => GraphHistoryClient.Coverage(request),
      history: (request) => GraphHistoryClient.History(request),
      find: (request) => GraphHistoryClient.Find(request),
      statement: (request) => GraphHistoryClient.Statement(request),
      catalog: (request) => GraphHistoryClient.Catalog(request),
      /* eslint-enable @typescript-eslint/promise-function-async */
    },
    {
      /* eslint-disable @typescript-eslint/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away */
      resolve: (plugin, request) => ResourceClient.ResolveTarget(plugin, request),
      /* eslint-enable @typescript-eslint/promise-function-async */
    },
  ),
  kinds: createKindsPort({
    /* eslint-disable @typescript-eslint/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away */
    catalog: (plugin, route) => ResourceClient.Catalog(plugin, { route }),
    /* eslint-enable @typescript-eslint/promise-function-async */
  }),
  recorded: recordedStore,
  clock: { now: () => Date.now(), tick: () => performance.now() },
  timers: {
    every: (ms, run) => {
      const timer = setInterval(run, ms);
      return () => {
        clearInterval(timer);
      };
    },
    after: (ms, run) => {
      const timer = setTimeout(run, ms);
      return () => {
        clearTimeout(timer);
      };
    },
  },
  // What tells the page that what the host records of its connection changed (`recording`); made when the first page follows, so that nothing is asked of the page's globals when this file is loaded.
  follower: {
    onChange: (target, listener, options) => graphHistoryFollower().onChange(target, listener, options),
    onLive: (target, listener) => graphHistoryFollower().onLive(target, listener),
  },
  // graph-history: remove at publication
  unavailable: () => graphHistoryOffer.unavailable(),
});
