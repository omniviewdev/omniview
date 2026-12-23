import { PluginGraphClient, ResourceClient, withCurrentAuthority, type AuthorityClient, type Cancellable, type GraphHistoryReads } from '@omniviewdev/runtime/api';
import type { GraphAnchorV1, GraphHandleTargetV1, GraphHostV1, GraphLinkedByHandleV1, GraphReadOptionsV1, GraphShowRequestV1, GraphShowResultV1, GraphTarget, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { useMemo, useSyncExternalStore } from 'react';
import { GRAPH_PAGE, NO_REQUEST, paramsOf } from '../../graph/route';
import type { Params } from '../../shell/core/tabs/types';
import { recordsConnection, type RecordedState, type RecordedStore } from '../../shell/settings/model/recordedConnections';
import type { RelationshipsSource } from './relationships/port';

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
type Asked<Read extends (plugin: string, request: never) => Cancellable<unknown>> = (plugin: string, request: Parameters<Read>[1]) => Cancellable<Awaited<ReturnType<Read>>>;
/** A read that a view of a contributor may root at the subject of its page, which the call then names. */
type Anchorable<Read extends (plugin: string, request: never) => Cancellable<unknown>> = (plugin: string, request: Parameters<Read>[1], subject?: GraphTarget) => Cancellable<Awaited<ReturnType<Read>>>;

/** What a view is given to name the resource of its page by. */
export const ANCHOR: GraphAnchorV1 = Object.freeze({ anchor: 'page' });

/** What `ctx.graph` is made over: the reads of the host's service for plugin pages, and the authority a plugin names a resource under. */
export type PageGraphSource = {
  readonly reads: {
    readonly info: Asked<Reads['Info']>;
    readonly neighbourhood: Anchorable<Reads['Neighbourhood']>;
    readonly linked: Anchorable<Reads['Linked']>;
    readonly history: Asked<Reads['History']>;
    readonly changes: Asked<Reads['Changes']>;
    readonly find: Asked<Reads['Find']>;
    readonly path: Asked<Reads['Path']>;
    readonly diff: Asked<Reads['Diff']>;
    readonly explain: Anchorable<Reads['Explain']>;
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
    const { Info, Neighbourhood, Linked, History, Changes, Find, Path, Diff, Explain, Dependents, Coverage, Catalog, ActionRuns, Open } = PluginGraphClient;
    return { info: Info, neighbourhood: Neighbourhood, linked: Linked, history: History, changes: Changes, find: Find, path: Path, diff: Diff, explain: Explain, dependents: Dependents, coverage: Coverage, catalog: Catalog, actionRuns: ActionRuns, open: Open };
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
};

/** Shows the Graph page with the parameters of a route (`{ plugin: 'host', contribution: 'graph', params }`) in a new tab, and answers why not when the tab model refuses. */
export type OpenGraph = (route: { readonly contribution: string; readonly params: Params }) => GraphShowResultV1;

/** The rejection of a read whose page ended it: a cancellation, as `isCancelledError` reads it. */
const cancelled = (): Error => Object.assign(new Error('The read was cancelled.'), { name: 'AbortError' });

const isText = (value: unknown): value is string => typeof value === 'string' && value !== '';

/** Whether a value is a reference to a resource: an address with a provider, a type and an id, a scope and an authority. Whether the resource exists, and whether it is one of the plugin's, is for the host to say. */
function isReference(value: unknown): value is ResourceReference {
  if (typeof value !== 'object' || value === null || !('address' in value)) {
    return false;
  }

  const { address } = value;
  return typeof address === 'object' && address !== null && 'provider' in address && 'type' in address && 'id' in address && 'scope' in address && 'authority' in address
    && isText(address.provider) && isText(address.type) && isText(address.id) && Array.isArray(address.scope) && typeof address.authority === 'string';
}

/**
 * A call as a promise the page can end: its signal ends the call that was made and the promise rejects as a cancellation, whether or not the host stopped the work in time, and a signal that is aborted already makes no call.
 * Whatever the call rejects with is the page's to read (`parseAppError`).
 */
async function ended<Answer>(start: () => Cancellable<Answer>, options: GraphReadOptionsV1 | undefined): Promise<Answer> {
  const signal = options?.signal;
  if (signal?.aborted === true) {
    throw cancelled();
  }

  const { promise, resolve, reject } = Promise.withResolvers<Answer>();
  const call = start();
  const onAbort = (): void => {
    call.cancel();
    reject(cancelled());
  };

  signal?.addEventListener('abort', onAbort, { once: true });
  call.then(
    (answer) => {
      signal?.removeEventListener('abort', onAbort);
      resolve(answer);
    },
    (error: unknown) => {
      signal?.removeEventListener('abort', onAbort);
      reject(error);
    },
  );
  return promise;
}

/**
 * Whether what a request names as whose it is (the request itself, its target or its two ends, the connections it lists) is of another plugin than the page's. Every other value of a request is the plugin's own words (a label may be called
 * `pluginID`) and says nothing of whose it is.
 */
const namesAnother = (plugin: string, request: Readonly<Record<string, unknown>>): boolean => {
  const { target, from, to, connections } = request;
  return [request, target, from, to, ...(Array.isArray(connections) ? (connections as unknown[]) : [])]
    .some((value) => typeof value === 'object' && value !== null && 'pluginID' in value && value.pluginID !== plugin);
};

/** What the host says of a request that names another plugin, said here before anything is asked: neither the authority's answer nor its time may tell whether what was named exists. */
const refusal = (): Error => Object.assign(new Error('A page reads only the connections of its own plugin.'), { code: 'INVALID_REQUEST', title: 'Invalid request' });

const isAnchor = (value: unknown): value is GraphAnchorV1 => typeof value === 'object' && value !== null && 'anchor' in value;

/** A request whose targets are resources: what is left of a request of a page once every handle in it is opened. */
type Plain<Request> = { [Member in keyof Request]: Exclude<Request[Member], GraphHandleTargetV1 | GraphAnchorV1> };

/** What a handle of a view on the page of a resource reads that resource by: whether the page still shows it, and whether the person has the probable links on. */
type Rooted = { readonly subject?: GraphTarget | undefined; readonly shown?: (() => boolean) | undefined; readonly weak?: (() => boolean) | undefined };

/** What `ctx.graph` is for one plugin. */
function handleFor(plugin: string, { reads, authority }: PageGraphSource, open: OpenGraph, { subject, shown = () => true, weak = () => false }: Rooted): GraphHostV1 {
  // The reads that name one resource are made with the authority that is current for its kind.
  const named = withCurrentAuthority<GraphHistoryReads>({
    info: (request) => reads.info(plugin, request),
    neighbourhood: (request) => reads.neighbourhood(plugin, request),
    history: (request) => reads.history(plugin, request),
    changes: (request) => reads.changes(plugin, request),
    coverage: (request) => reads.coverage(plugin, request),
    actionRuns: (request) => reads.actionRuns(plugin, request),
    find: (request) => reads.find(plugin, request),
  }, authority);

  // The subject as it can be read now. The address the page has carries the authority of when it was saved, which a restart or a reconnect replaces, so its owner is asked for the current one; the
  // view is told nothing of that answer, nor of why there is none.
  const subjectNow = async ({ pluginID, route, reference }: GraphTarget, options: GraphReadOptionsV1 | undefined): Promise<GraphTarget> => {
    try {
      const { target } = await ended(() => authority.resolve(pluginID, { route, type: reference!.address.type }), options);
      return { pluginID, route, reference: { ...reference!, address: { ...reference!.address, authority: target.authority } } };
    } catch (error) {
      if (options?.signal?.aborted === true) {
        throw error;
      }

      throw Object.assign(new Error('The resource of this page cannot be read now.'), { code: 'UNAVAILABLE', title: 'Unavailable' });
    }
  };

  // A target that names the handle of a row is the resource that the host says the handle names, to the plugin the row was given to. The page's resource is read from by `linked` alone.
  const resolved = async <Request>(request: Request, options: GraphReadOptionsV1 | undefined): Promise<Request> => {
    const opened = { ...(request as Record<string, unknown>) };
    for (const member of ['target', 'from', 'to']) {
      const value = opened[member];
      if (isAnchor(value)) {
        throw Object.assign(new Error('This read is not offered from a page’s subject: read what is linked to it.'), { code: 'INVALID_REQUEST', title: 'Invalid request' });
      }

      const handle = (value as { readonly handle?: string } | undefined)?.handle;
      if (handle !== undefined) {
        opened[member] = await ended(() => reads.open(plugin, handle), options);
      }
    }

    return opened as Request;
  };

  // Every read is refused here for another plugin, and then made.
  const own = async <Request, Answer>(asked: Request, start: (request: Plain<Request>) => Cancellable<Answer>, options: GraphReadOptionsV1 | undefined): Promise<Answer> => {
    if (namesAnother(plugin, asked as Record<string, unknown>)) {
      throw refusal();
    }

    const request = await resolved(asked, options) as Plain<Request>;
    return ended(() => start(request), options);
  };

  // What is linked to the resource of the page, for as long as the page shows it. The probable links are followed from it only where the person has them on.
  const fromSubject = async ({ target: _anchor, ...asked }: GraphLinkedByHandleV1, options: GraphReadOptionsV1 | undefined) => {
    const gone = (): Error => Object.assign(new Error('The page of this view is no longer shown.'), { code: 'UNAVAILABLE', title: 'Unavailable' });
    if (namesAnother(plugin, asked)) {
      throw refusal();
    }

    if (!subject || !shown()) {
      throw gone();
    }

    const target = await subjectNow(subject, options);
    if (!shown()) {
      throw gone();
    }

    const request = { ...asked, target, ...(asked.links === 'all' && !weak() ? { links: 'strong' as const } : {}) };
    return ended(() => reads.linked(plugin, request as Plain<GraphLinkedByHandleV1>, target), options);
  };

  return Object.freeze({
    info: async (request, options) => own(request, (r) => named.info(r), options),
    neighbourhood: async (request, options) => own(request, (r) => named.neighbourhood(r), options),
    linked: async (request, options) => (isAnchor(request.target) ? fromSubject(request, options) : own(request, (r) => reads.linked(plugin, r), options)),
    history: async (request, options) => own(request, (r) => named.history(r), options),
    changes: async (request, options) => own(request, (r) => named.changes(r), options),
    find: async (request, options) => own(request, (r) => named.find(r), options),
    path: async (request, options) => own(request, (r) => reads.path(plugin, r), options),
    diff: async (request, options) => own(request, (r) => reads.diff(plugin, r), options),
    explain: async (request, options) => own(request, (r) => reads.explain(plugin, r), options),
    dependents: async (request, options) => own(request, (r) => reads.dependents(plugin, r), options),
    coverage: async (request, options) => own(request, (r) => named.coverage(r), options),
    catalog: async (request, options) => own(request, (r) => reads.catalog(plugin, r), options),
    actionRuns: async (request, options) => own(request, (r) => named.actionRuns(r), options),
    show: ({ target, at }: GraphShowRequestV1): GraphShowResultV1 => {
      const connection = target.route.connection;
      if (target.pluginID !== plugin || !isText(connection) || !isReference(target.reference)) {
        return { ok: false, reason: 'The request does not name a resource of this plugin.' };
      }

      // What the page opens on is its own default request, with what this call chose: a field the page adds to its request is defaulted there, and not here.
      return open({ contribution: GRAPH_PAGE, params: paramsOf({ ...NO_REQUEST, plugin, connection, resource: target.reference.address, at: isText(at) ? at : undefined }) });
    },
  });
}

/**
 * The window's `ctx.graph` handles, one for each plugin, made on the first ask and given again as it was; and, for a view on the page of a resource, one that also reads from that resource, the
 * `subject`, which the caller holds for as long as the page shows it.
 */
export function pageGraphsOf(source: PageGraphSource, open: OpenGraph, weak?: () => boolean): Graphs['page'] {
  const made = new Map<string, GraphHostV1>();
  return (plugin, subject, shown) => {
    if (subject) {
      return handleFor(plugin, source, open, { subject, shown, weak });
    }

    let handle = made.get(plugin);
    if (handle === undefined) {
      handle = handleFor(plugin, source, open, {});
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
  readonly showOf: (state: RecordedState, plugin: string, connection: string | undefined) => ((reference: ResourceReference) => GraphShowResultV1) | undefined;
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
      weakLinks: { subscribe: source.recorded.subscribe, getSnapshot: () => source.recorded.getSnapshot().weakLinks },
      refreshLinks: source.refreshLinks,
    },
    showOf: (state, plugin, connection) => {
      // A build without the history provider offers nothing, whatever the setting says (`source.offered()`).
      if (connection === undefined || connection === '' || !source.offered() || state.phase !== 'ready' || !recordsConnection(state, { plugin, connection })) {
        return undefined;
      }

      return (reference) => open({ contribution: GRAPH_PAGE, params: paramsOf({ ...NO_REQUEST, plugin, connection, resource: reference.address }) });
    },
  };
}

const ABSENT = { subscribe: (): (() => void) => () => undefined, getSnapshot: (): undefined => undefined };

/** Whether and how a page's resource can be shown in the Graph page, read the way React reads an external store: it changes when the person turns recording on or off for the connection. */
export function useGraphShow(window: WindowGraph | undefined, plugin: string, connection: string | undefined): ((reference: ResourceReference) => GraphShowResultV1) | undefined {
  const state = useSyncExternalStore(window?.subscribe ?? ABSENT.subscribe, window?.getSnapshot ?? ABSENT.getSnapshot);
  return useMemo(() => (state === undefined ? undefined : window?.showOf(state, plugin, connection)), [window, state, plugin, connection]);
}
