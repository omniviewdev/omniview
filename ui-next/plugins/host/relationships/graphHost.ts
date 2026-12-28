import {
  PluginGraphClient,
  ResourceClient,
  type AuthorityClient,
  type Cancellable,
  type GraphHistoryReads,
} from '@omniviewdev/runtime/api';
import type {
  FindingsHostV1,
  GraphAnchorV1,
  GraphHostV1,
  GraphShowRequestV1,
  GraphShowResultV1,
  GraphTarget,
  ResourceReference,
} from '@omniviewdev/runtime/ui/v2';
import { useMemo, useSyncExternalStore } from 'react';
import { GRAPH_PAGE, NO_REQUEST, paramsOf } from '../../../graph/route';
import type { Params } from '../../../shell/core/tabs/types';
import {
  recordsConnection,
  type RecordedState,
  type RecordedStore,
} from '../../../shell/settings/model/recordedConnections';
import type { ActionStore } from '../actions/store';
import type { GraphReads } from './graphReads';
import type { RelationshipsSource } from './port';

// The host's side of the graph that a plugin's pages read (`ContextV1.graph`): one handle for each plugin, over the host's `PluginGraphService`, which holds every read to the connections of the plugin it names. The handle names its own plugin in every
// call, whatever a request carries, reads with the authority that is current for the resource's kind (`withCurrentAuthority`, as the Graph page does) and ends a read when the page's signal does. It reads and never writes, and has no statement of the
// history's language: a statement is the host's. Beside it, what the window's own sections read the graph through.

/** Whether this build has a history at all. */
export type HistoryOffered = () => boolean;

/** What the window's own readers of the graph are made over: the Relationships section, the palette's identifiers and the recording notice. */
export type GraphSource = {
  /** The reads of the graph history: the runtime's `GraphQueryClient`, as it is. */
  readonly reads: GraphHistoryReads;
  /** The connection's plugin, asked for the authority that is current for the kind of a resource (`ResourceClient.ResolveTarget`). */
  readonly authority: AuthorityClient;
  /** The connection's plugin, asked for the names of its kinds (`ResourceClient.Catalog`): the Relationships section says a kind as the plugin does. */
  readonly catalog: RelationshipsSource['catalog'];
  /** Asks a connection to list again the keys that no source of updates keeps current (`GraphQueryService.RefreshLinks`): the Relationships section's refresh button. */
  readonly refreshLinks: RelationshipsSource['refreshLinks'];
  /** The connections the window records: the store of the setting, read while something listens, and what it remembers of the notice that recording began. */
  readonly recorded: Pick<RecordedStore, 'getSnapshot' | 'subscribe' | 'markNoticed'>;
  /** Whether this build has a history at all. */
  readonly offered: HistoryOffered;
};

type Reads = typeof PluginGraphClient;

/** A read of the service as this file asks it: the plugin, the request, and a call that can be ended. */
type Asked<Read extends (plugin: string, request: never) => Cancellable<unknown>> = (
  plugin: string,
  request: Parameters<Read>[1],
) => Cancellable<Awaited<ReturnType<Read>>>;
/** A read that a view of a contributor may root at the subject of its page, which the call then names. */
type Anchorable<Read extends (plugin: string, request: never) => Cancellable<unknown>> = (
  plugin: string,
  request: Parameters<Read>[1],
  subject?: GraphTarget,
) => Cancellable<Awaited<ReturnType<Read>>>;

/** What a view is given to name the resource of its page by. */
export const ANCHOR: GraphAnchorV1 = Object.freeze({ anchor: 'page' });

/** What `ctx.graph` is made over: the reads of the host's service for plugin pages, and the authority a plugin names a resource under. */
export type PageGraphSource = {
  readonly reads: {
    readonly info: Asked<Reads['Info']>;
    readonly neighbourhood: Asked<Reads['Neighbourhood']>;
    readonly linked: Anchorable<Reads['Linked']>;
    readonly history: Asked<Reads['History']>;
    readonly changes: Asked<Reads['Changes']>;
    readonly find: Asked<Reads['Find']>;
    readonly path: Asked<Reads['Path']>;
    readonly diff: Asked<Reads['Diff']>;
    readonly explain: Asked<Reads['Explain']>;
    readonly dependents: Asked<Reads['Dependents']>;
    readonly coverage: Asked<Reads['Coverage']>;
    readonly catalog: Asked<Reads['Catalog']>;
    readonly actionRuns: Asked<Reads['ActionRuns']>;
    readonly open: Asked<Reads['Open']>;
  };
  readonly authority: AuthorityClient;
};

/** The host's own `ctx.graph` source: its service for plugin pages, and the authority its resource service says is current. Each is looked up when a page asks, not when this file is loaded. */
export const hostPageGraph: PageGraphSource = {
  get reads() {
    const {
      Info,
      Neighbourhood,
      Linked,
      History,
      Changes,
      Find,
      Path,
      Diff,
      Explain,
      Dependents,
      Coverage,
      Catalog,
      ActionRuns,
      Open,
    } = PluginGraphClient;
    return {
      info: Info,
      neighbourhood: Neighbourhood,
      linked: Linked,
      history: History,
      changes: Changes,
      find: Find,
      path: Path,
      diff: Diff,
      explain: Explain,
      dependents: Dependents,
      coverage: Coverage,
      catalog: Catalog,
      actionRuns: ActionRuns,
      open: Open,
    };
  },
  authority: {
    // oxlint-disable-next-line typescript/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away
    resolve: (plugin, request) => ResourceClient.ResolveTarget(plugin, request),
  },
};

/** The window's `ctx.graph` handles and its own readers of the graph. */
export type Graphs = {
  /** What the host's own sections read through: absent in a window that is given no source. */
  readonly window: WindowGraph | undefined;
  /** What `ctx.graph` is for a plugin. */
  readonly page: (plugin: string, subject?: GraphTarget, shown?: () => boolean) => GraphHostV1;
  /** What `ctx.findings` is for a plugin (`findingsHost.ts`): what a page is given to read its own plugin with, beside the graph. */
  readonly findings: (plugin: string) => FindingsHostV1;
};

/** Shows the Graph page with the parameters of a route (`{ plugin: 'host', contribution: 'graph', params }`) in a new tab, and answers why not when the tab model refuses. */
export type OpenGraph = (route: {
  readonly contribution: string;
  readonly params: Params;
}) => GraphShowResultV1;

const isText = (value: unknown): value is string => typeof value === 'string' && value !== '';

/** Whether a value is a reference to a resource: an address with a provider, a type and an id, a scope and an authority. Whether the resource exists, and whether it is one of the plugin's, is for the host to say. */
function isReference(value: unknown): value is ResourceReference {
  if (typeof value !== 'object' || value === null || !('address' in value)) {
    return false;
  }

  const { address } = value;
  return (
    typeof address === 'object' &&
    address !== null &&
    'provider' in address &&
    'type' in address &&
    'id' in address &&
    'scope' in address &&
    'authority' in address &&
    isText(address.provider) &&
    isText(address.type) &&
    isText(address.id) &&
    Array.isArray(address.scope) &&
    typeof address.authority === 'string'
  );
}

/** What a handle of a view on the page of a resource reads that resource by: whether the page still shows it, and whether the person has the probable links on. */
export type Rooted = {
  readonly subject?: GraphTarget | undefined;
  readonly shown?: (() => boolean) | undefined;
  readonly weak?: (() => boolean) | undefined;
};

/** What `ctx.graph` is for one plugin. Every read of it is asynchronous, so the code that makes them (`graphReads.ts`) is loaded by a handle's first one: the entry of the window holds none of it. */
function handleFor(
  plugin: string,
  source: PageGraphSource,
  open: OpenGraph,
  rooted: Rooted,
  actions: ActionStore | undefined,
): GraphHostV1 {
  let loaded: Promise<GraphReads> | undefined;
  // A load that failed is not kept: the next read asks for the code again.
  const reads = async (): Promise<GraphReads> =>
    (loaded ??= import('./graphReads').then(
      ({ graphReadsOf }) => graphReadsOf(plugin, source, rooted, actions),
      (error: unknown) => {
        loaded = undefined;
        throw error;
      },
    ));
  return Object.freeze({
    info: async (request, options) => (await reads()).info(request, options),
    neighbourhood: async (request, options) => (await reads()).neighbourhood(request, options),
    linked: async (request, options) => (await reads()).linked(request, options),
    history: async (request, options) => (await reads()).history(request, options),
    changes: async (request, options) => (await reads()).changes(request, options),
    find: async (request, options) => (await reads()).find(request, options),
    path: async (request, options) => (await reads()).path(request, options),
    diff: async (request, options) => (await reads()).diff(request, options),
    explain: async (request, options) => (await reads()).explain(request, options),
    dependents: async (request, options) => (await reads()).dependents(request, options),
    coverage: async (request, options) => (await reads()).coverage(request, options),
    catalog: async (request, options) => (await reads()).catalog(request, options),
    actionRuns: async (request, options) => (await reads()).actionRuns(request, options),
    show: ({ target, at }: GraphShowRequestV1): GraphShowResultV1 => {
      const connection = target.route.connection;
      if (target.pluginID !== plugin || !isText(connection) || !isReference(target.reference)) {
        return { ok: false, reason: 'The request does not name a resource of this plugin.' };
      }

      // What the page opens on is its own default request, with what this call chose: a field the page adds to its request is defaulted there, and not here.
      return open({
        contribution: GRAPH_PAGE,
        params: paramsOf({
          ...NO_REQUEST,
          plugin,
          connection,
          resource: target.reference.address,
          at: isText(at) ? at : undefined,
        }),
      });
    },
  });
}

/**
 * The window's `ctx.graph` handles, one for each plugin, made on the first ask and given again as it was; and, for a view on the page of a resource, one that also reads from that resource, the
 * `subject`, which the caller holds for as long as the page shows it. `actions` is what the window already knows of the actions: a run is titled from it, and nothing is read for a title.
 */
export function pageGraphsOf(
  source: PageGraphSource,
  open: OpenGraph,
  weak?: () => boolean,
  actions?: ActionStore,
): Graphs['page'] {
  const made = new Map<string, GraphHostV1>();
  return (plugin, subject, shown) => {
    if (subject) {
      return handleFor(plugin, source, open, { subject, shown, weak }, actions);
    }

    let handle = made.get(plugin);
    if (handle === undefined) {
      handle = handleFor(plugin, source, open, {}, actions);
      made.set(plugin, handle);
    }

    return handle;
  };
}

/** What the window's own sections read the graph through. */
export type WindowGraph = {
  /** What a page that offers to show a resource listens to: the setting that says which connections are recorded. */
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => RecordedState;
  /**
   * What the Relationships section's "Open in Graph" does in a connection, or `undefined` when the window offers none: no history in this build, the setting not read yet (or not readable), a page that is read in no connection, or a connection the window
   * does not record. `state` is what `getSnapshot` answered, so that the answer is a function of it.
   */
  readonly showOf: (
    state: RecordedState,
    plugin: string,
    connection: string | undefined,
  ) => ((reference: ResourceReference) => GraphShowResultV1) | undefined;
  /**
   * What the host's own Relationships section reads through. It does not wait for the setting: the hub answers a connection that records from its history and one that does not from the connection as it is now, so the section has something to say for
   * both. They are the window's own sources, of which the section makes its port when its code has come: the entry of the window holds none of that.
   */
  readonly relationships: RelationshipsSource;
};

/** The window's own readers of the graph, over `source`. */
export function windowGraphOf(source: GraphSource, open: OpenGraph): WindowGraph {
  return {
    subscribe: source.recorded.subscribe,
    getSnapshot: source.recorded.getSnapshot,
    relationships: {
      authority: source.authority,
      catalog: source.catalog,
      weakLinks: {
        subscribe: source.recorded.subscribe,
        getSnapshot: () => source.recorded.getSnapshot().weakLinks,
      },
      refreshLinks: source.refreshLinks,
    },
    showOf: (state, plugin, connection) => {
      // A build without the history provider offers nothing, whatever the setting says (`source.offered()`).
      if (
        connection === undefined ||
        connection === '' ||
        !source.offered() ||
        state.phase !== 'ready' ||
        !recordsConnection(state, { plugin, connection })
      ) {
        return undefined;
      }

      return (reference) =>
        open({
          contribution: GRAPH_PAGE,
          params: paramsOf({ ...NO_REQUEST, plugin, connection, resource: reference.address }),
        });
    },
  };
}

const ABSENT = {
  subscribe: (): (() => void) => () => undefined,
  getSnapshot: (): undefined => undefined,
};

/** Whether and how a page's resource can be shown in the Graph page, read the way React reads an external store: it changes when the person turns recording on or off for the connection. */
export function useGraphShow(
  window: WindowGraph | undefined,
  plugin: string,
  connection: string | undefined,
): ((reference: ResourceReference) => GraphShowResultV1) | undefined {
  const state = useSyncExternalStore(
    window?.subscribe ?? ABSENT.subscribe,
    window?.getSnapshot ?? ABSENT.getSnapshot,
  );
  return useMemo(
    () => (state === undefined ? undefined : window?.showOf(state, plugin, connection)),
    [window, state, plugin, connection],
  );
}
