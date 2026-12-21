import { graphHistoryFollower, withCurrentAuthority, type AuthorityClient, type Cancellable, type GraphHistoryFollower, type GraphHistoryReads } from '@omniviewdev/runtime/api';
import type {
  GraphActionRunsResult,
  HistoryChangeV1,
  HistoryChangesRequestV1,
  HistoryCoverageRequestV1,
  HistoryFindRequestV1,
  HistoryHostV1,
  HistoryInfoV1,
  HistoryNeighbourhoodRequestV1,
  HistoryReadOptionsV1,
  HistoryShowRequestV1,
  HistoryShowResultV1,
  HistoryVersionsRequestV1,
  ResourceReference,
} from '@omniviewdev/runtime/ui/v2';
import { useSyncExternalStore } from 'react';
import { GRAPH_PAGE, NO_REQUEST, paramsOf } from '../../graph/route';
import type { Params } from '../../shell/core/tabs/types';
import { recordsConnection, type RecordedState, type RecordedStore } from '../../shell/settings/model/recordedConnections';
import type { RelationshipsSource } from './relationships/port';

// The plugin's side of the history handle (contract/v1.ts, `ContextV1.history`): what a plugin's pages ask of the window's resource history, made for ONE plugin and ONE of its connections. The history is the host's (`GraphQueryClient`,
// `backend/pkg/graphhistory`); this only binds it. It is the one place a plugin's page reaches the history, and what keeps a plugin to its own: no request has a member that names a plugin or a connection, and every read is made for the plugin and the
// connection the handle was made for, whatever the request carries (a member that is not one of the request's is dropped, not passed on). A resource is named by its reference, and a reference of another provider than the plugin's is refused
// before anything is read (`withCurrentAuthority`, which also reads with the authority that is current, as the Graph page does). The handle reads and never writes, and has no statement of the history's language: a statement is the host's.
//
// The handle exists only where the window has a history AND records the connection (`handleOf`): in any other window, and for any other connection, `ContextV1.history` is absent, so a plugin offers no view of what is not there. Whether a connection is recorded is the person's setting, read
// as the Settings page reads it (`recordedConnections.ts`), so a handle appears, or goes, when the person turns recording on or off. A handle is made once for each plugin and connection and given again as it was, and it and every member of it are frozen.

/** What the window knows of whether the history exists in this build: asked each time a handle is asked for. */
export type HistoryOffered = () => boolean;

/**
 * The window's follower of the host's signal, for the handles the window gives plugins (`ContextV1.history.onChange` and `onLive`): the only caller of the runtime's follower in the host. The host's own pages follow through bindings of the graph arm. The follower is made when a
 * handle first listens, so that nothing is asked of the page's globals when this file is loaded.
 */
export const windowFollower: GraphHistoryFollower = {
  onChange: (target, listener, options) => graphHistoryFollower().onChange(target, listener, options),
  onLive: (target, listener) => graphHistoryFollower().onLive(target, listener),
};

/** What the window's history handles are made over. */
export type HistorySource = {
  /** The reads of the history: the runtime's `GraphQueryClient`, as it is. */
  readonly reads: GraphHistoryReads;
  /** What tells a plugin's handle that the history of a connection changed: the runtime's follower of the host's signal, one for the window, so that every handle that listens to a connection shares one interest of the window's at the host. */
  readonly changes: GraphHistoryFollower;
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

/** The window's history handles. */
export type HistoryHosts = {
  /** What a page that asks for a handle listens to: the setting that says which connections are recorded. */
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => RecordedState;
  /**
   * The handle for a plugin in a connection, or `undefined` when the window has none: no history in this build, the setting not read yet (or not readable), a page that is read in no connection, or a connection the window does not record. `state` is
   * what `getSnapshot` answered, so that the answer is a function of it.
   */
  readonly handleOf: (state: RecordedState, plugin: string, connection: string | undefined) => HistoryHostV1 | undefined;
  /**
   * What the host's own Relationships section reads through. It is not a plugin's handle and does not wait for the setting: the hub answers a connection that records from its history and one that does not from the connection as it is now, so the section
   * has something to say for both. They are the window's own sources, of which the section makes its port when its code has come: the entry of the window holds none of that.
   */
  readonly relationships: RelationshipsSource;
};

/** The refusal of a request that cannot be about a resource of the history, in the shape of the host's own refusals (`parseAppError` reads it). Nothing was asked of the history. */
const invalid = (message: string): unknown => ({ code: 'INVALID_REQUEST', title: 'Invalid request', message });

/** The rejection of a read whose page ended it: a cancellation, as `isCancelledError` reads it. */
const cancelled = (): Error => Object.assign(new Error('The read was cancelled.'), { name: 'AbortError' });

const isText = (value: unknown): value is string => typeof value === 'string' && value !== '';

/** Whether a value is a reference to a resource: an address with a provider, a type and an id, a scope and an authority. Whether the resource exists, and whether it is one of the plugin's, is for the host and the decorator to say. */
function isReference(value: unknown): value is ResourceReference {
  if (typeof value !== 'object' || value === null || !('address' in value)) {
    return false;
  }

  const { address } = value;
  return typeof address === 'object' && address !== null && 'provider' in address && 'type' in address && 'id' in address && 'scope' in address && 'authority' in address
    && isText(address.provider) && isText(address.type) && isText(address.id) && Array.isArray(address.scope) && typeof address.authority === 'string';
}

/** The members of `source` that are named and set: what the request carries of the ones it may carry, and nothing else. */
function pick<Source, Key extends keyof Source>(source: Source, keys: readonly Key[]): Pick<Source, Key> {
  const taken: Partial<Pick<Source, Key>> = {};
  for (const key of keys) {
    if (source[key] !== undefined) {
      taken[key] = source[key];
    }
  }

  return taken as Pick<Source, Key>;
}

const VERSIONS = ['from', 'to', 'limit', 'cursor'] as const;
const NEIGHBOURHOOD = ['at', 'up', 'down', 'relationships', 'maxNodes'] as const;
const CHANGES = ['up', 'down', 'relationships', 'from', 'to', 'limit', 'cursor'] as const;
const COVERAGE = ['units', 'type', 'from', 'to'] as const;
const FIND = ['scope', 'prefix', 'at', 'limit', 'cursor', 'includeRemoved'] as const;

/**
 * Only the hub can name runs without revealing Activity IDs. Require its trimmed projection
 * before passing either end of a rollback to the page. Select fields explicitly so later
 * additions stay private by default.
 */
function untold(answer: GraphActionRunsResult): GraphActionRunsResult {
  if (answer.trimmed !== true) {
    throw new Error('Action history did not return a trimmed page.');
  }

  return {
    trimmed: true,
    runs: answer.runs.map(({ runID, actionID, actorKind, origin, started, finished, outcome, role, disposition, incomplete }) => ({
      runID, actionID, actorKind, sessionLabel: '', started, finished, outcome, role, disposition, incomplete,
      ...(origin === undefined ? {} : { origin: pick(origin, ['kind', 'checkID', 'checkVersion', 'findingID', 'fixID', 'ofRun']) }),
    })),
    next: answer.next,
    skipped: answer.skipped,
  };
}

/**
 * A call of the history as a promise the page can end: its signal ends the call that was made and the promise rejects as a cancellation, whether or not the host stopped the work in time, and a signal that is aborted already makes no call.
 * Whatever the call rejects with is the page's to read (`parseAppError`).
 */
async function ended<Answer>(start: () => Cancellable<Answer>, options: HistoryReadOptionsV1 | undefined): Promise<Answer> {
  const signal = options?.signal;
  if (signal?.aborted === true) {
    throw cancelled();
  }

  return new Promise<Answer>((resolve, reject) => {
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
        // oxlint-disable-next-line typescript/prefer-promise-reject-errors -- the host's own rejection is passed on as it is: the plugin reads it with `parseAppError`
        reject(error);
      },
    );
  });
}

/** What `ctx.history` is for one plugin and one connection. */
function handleFor(plugin: string, connection: string, reads: GraphHistoryReads, authority: AuthorityClient, changes: GraphHistoryFollower, open: (params: Params) => HistoryShowResultV1): HistoryHostV1 {
  const route = { connection };
  const read = withCurrentAuthority(reads, authority);
  // The target of every call is this plugin's and this connection's. A resource is added to it only once it has been checked to be a reference.
  const about = (reference: unknown): { readonly pluginID: string; readonly route: typeof route; readonly reference: ResourceReference } => {
    if (!isReference(reference)) {
      throw invalid('The request does not name a resource.');
    }

    return { pluginID: plugin, route, reference };
  };

  const info = async (options?: HistoryReadOptionsV1): Promise<HistoryInfoV1> => {
    const answer = await ended(() => read.info({ pluginID: plugin, route }), options);
    return { available: answer.available, ...(answer.reason === undefined ? {} : { reason: answer.reason }), historyStart: answer.historyStart, neighbourhoodDepth: answer.neighbourhoodDepth, ...(answer.recording === undefined ? {} : { recording: answer.recording }) };
  };

  return Object.freeze({
    info,
    versions: async (request: HistoryVersionsRequestV1, options?: HistoryReadOptionsV1) => ended(() => read.history({ target: about(request.reference), ...pick(request, VERSIONS) }), options),
    actionRuns: async (request: HistoryVersionsRequestV1, options?: HistoryReadOptionsV1) => untold(await ended(() => {
      const target = about(request.reference);
      if (!isText(target.reference.incarnation)) {
        throw invalid('Action history requires a valid resource incarnation.');
      }

      return read.actionRuns({ target, ...pick(request, VERSIONS), trimRuns: true });
    }, options)),
    neighbourhood: async (request: HistoryNeighbourhoodRequestV1, options?: HistoryReadOptionsV1) => {
      // Snapshot the names before resolving authority. Only these node facts may reach the page;
      // cross-connection links and the facts recorded on edges remain the window's alone.
      const names = request.attributes;
      const attributes = names === undefined || names.length === 0 ? undefined : [...names];
      const answer = await ended(() => read.neighbourhood({
        target: about(request.reference), ...pick(request, NEIGHBOURHOOD), links: 'off',
        ...(attributes === undefined ? {} : { attributes }),
      }), options);
      return {
        ...pick(answer, ['counts', 'linkCuts', 'coverage', 'truncation', 'settled']),
        nodes: answer.nodes.map((node) => {
          const shown = pick(node, ['resource', 'depth', 'state', 'unresolved', 'stub']);
          if (attributes === undefined || node.attributes === undefined || node.stub !== undefined || node.unresolved) {
            return shown;
          }

          return { ...shown, attributes: Object.fromEntries(Object.entries(node.attributes).filter(([name]) => attributes.includes(name))) };
        }),
        edges: answer.edges.map((edge) => pick(edge, ['source', 'target', 'type', 'label', 'from', 'to', 'sense', 'origin', 'via', 'conflict'])),
      };
    },
    changes: async (request: HistoryChangesRequestV1, options?: HistoryReadOptionsV1) => {
      // This call uses the window's authority. Never opt in to its runs or pass them through, even from an older host.
      const answer = await ended(() => read.changes({ target: about(request.reference), ...pick(request, CHANGES), links: 'off' }), options);
      return pick(answer, ['nodes', 'edges', 'next', 'coverage', 'truncation', 'settled']);
    },
    coverage: async (request: HistoryCoverageRequestV1, options?: HistoryReadOptionsV1) => ended(() => read.coverage({ target: { pluginID: plugin, route }, ...pick(request, COVERAGE) }), options),
    find: async (request: HistoryFindRequestV1, options?: HistoryReadOptionsV1) => {
      if (!isText(request.type)) {
        throw invalid('The request does not name a type.');
      }

      return ended(() => read.find({ target: { pluginID: plugin, route }, type: request.type, ...pick(request, FIND) }), options);
    },
    show: (request: HistoryShowRequestV1): HistoryShowResultV1 => {
      if (!isReference(request.reference)) {
        return { ok: false, reason: 'The request does not name a resource.' };
      }

      // What the page opens on is its own default request, with what this handle chose: a field the page adds to its request is defaulted there, and not here.
      return open(paramsOf({ ...NO_REQUEST, plugin, connection, resource: request.reference.address, at: typeof request.at === 'string' && request.at !== '' ? request.at : undefined }));
    },
    // The handle follows ITS connection and no other: the target is fixed here, and what the page is given is a copy of the flags, never the follower's own.
    onChange: (listener: (change: HistoryChangeV1) => void) => {
      const following = changes.onChange({ pluginID: plugin, connectionID: connection }, ({ data, recording, record }) => {
        listener({ data, recording, record });
      }, { data: true });
      // What the plugin stops with is a function and no more: the follower's own can also name other connections to follow, which is the window's to say and not a plugin's.
      return () => {
        following();
      };
    },
    // What a plugin is told is whether it is told: what the window's pages follow besides the connection is theirs.
    onLive: (listener: (live: boolean) => void) =>
      changes.onLive({ pluginID: plugin, connectionID: connection }, (live) => {
        listener(live);
      }),
  });
}

/**
 * The window's history handles: one for each plugin and connection, made on the first ask and given again, over `source`. `open` shows the Graph page with the parameters of a route (`{ plugin: 'host', contribution: 'graph', params }`) in a new tab,
 * and answers why not when the tab model refuses.
 */
export function historyHostsOf(source: HistorySource, open: (route: { readonly contribution: string; readonly params: Params }) => HistoryShowResultV1): HistoryHosts {
  const made = new Map<string, HistoryHostV1>();
  return {
    subscribe: source.recorded.subscribe,
    getSnapshot: source.recorded.getSnapshot,
    relationships: {
      authority: source.authority,
      catalog: source.catalog,
      weakLinks: { subscribe: source.recorded.subscribe, getSnapshot: () => source.recorded.getSnapshot().weakLinks },
      refreshLinks: source.refreshLinks,
    },
    handleOf: (state, plugin, connection) => {
      // A build without the history provider gives no handle, whatever the setting says (`source.offered()`).
      if (connection === undefined || connection === '' || !source.offered() || state.phase !== 'ready' || !recordsConnection(state, { plugin, connection })) {
        return undefined;
      }

      const key = JSON.stringify([plugin, connection]);
      let handle = made.get(key);
      if (handle === undefined) {
        handle = handleFor(plugin, connection, source.reads, source.authority, source.changes, (params) => open({ contribution: GRAPH_PAGE, params }));
        made.set(key, handle);
      }

      return handle;
    },
  };
}

const ABSENT = { subscribe: (): (() => void) => () => undefined, getSnapshot: (): undefined => undefined };

/** The handle a page is given, read the way React reads an external store: it changes when the person turns recording on or off for the connection. `undefined` for a window that has no history source. */
export function useHistory(hosts: HistoryHosts | undefined, plugin: string, connection: string | undefined): HistoryHostV1 | undefined {
  const state = useSyncExternalStore(hosts?.subscribe ?? ABSENT.subscribe, hosts?.getSnapshot ?? ABSENT.getSnapshot);
  return hosts === undefined || state === undefined ? undefined : hosts.handleOf(state, plugin, connection);
}
