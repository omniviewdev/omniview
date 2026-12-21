import { parseAppError, type AccessRoute, type ActionDescriptor, type ActionScope } from '@omniviewdev/runtime/ui/v2';
import { actionDisabledReason, sameReference } from './availability';
import { requiresSourceRevision } from './parameters';
import { HOST_DELETE_ENTRY, HOST_PLUGIN, isHostActionID, type ActionItemV1, type ActionTargetV1 } from './types';

export type ActionStore = {
  retain(target: ActionTargetV1): () => void;
  /** Retire retained catalogs for one connection, or all catalogs of a plugin. */
  invalidate(pluginID: string, connection?: string): void;
  /** Refresh only the retained observation that issued a rejected action. */
  refreshAfterReset(itemOrToken: ActionItemV1 | string): void;
  /** Try discovery again only for retained catalogs that failed to load. */
  retryFailedDiscovery(): void;
  /** Opaque observation identity to correlate asynchronous native resets. */
  catalogToken(item: ActionItemV1): string | undefined;
  subscribe(listener: () => void): () => void;
  snapshot(): number;
  items(target: ActionTargetV1): readonly ActionItemV1[];
  /** Discover instance declarations from a retained type without inventing a reference or evaluating availability. */
  instanceDescriptors(target: ActionTargetV1): readonly ActionDescriptor[];
  /** Only the host's verified delete path may register one. Its descriptor is the host catalog's entry, and it never enters plugin discovery. Nothing is registered while the catalog has no such entry. */
  registerBuiltinDelete(target: ActionTargetV1): BuiltinDeleteRegistration | undefined;
  /** Read the host's catalog now. A read that is in flight takes a second one after it, never one at once. */
  readHost(): void;
  /** The retry a failed read is owed: read again if the last read failed, and do nothing otherwise. A window makes it on a signal it already has (a page opened, the page focused, the connection back), never on a timer. */
  retryHost(): void;
  /** Whether the host's list was read, and whether the last read failed. A list that failed keeps what the read before it gave. */
  hostState(): HostCatalogState;
  /** The host's entries as items, for a window to project beside the plugins'. They are a host constant: this array changes only when the host's list does. */
  hostItems(): readonly ActionItemV1[];
  /** One host entry's descriptor, as the host declared it. */
  hostEntry(id: string): ActionDescriptor | undefined;
  current(item: ActionItemV1): boolean;
  dispose(): void;
};

export type BuiltinDeleteRegistration = {
  readonly item: ActionItemV1;
  release(): void;
};

type LoadCatalog = (pluginID: string, route: AccessRoute, type: string) => Promise<readonly ActionDescriptor[]>;
/** `unread`: no read has ended. `ready`: the last read answered. `failed`: the last read did not, and one is owed. */
export type HostCatalogState = 'unread' | 'ready' | 'failed';

/** What one read of the host's list answers: the descriptors, and the revision of the list they were read at. */
type HostCatalogAnswer = { readonly revision: number; readonly actions: readonly ActionDescriptor[] };
type LoadHostCatalog = () => Promise<HostCatalogAnswer>;
type Observation = { readonly key: string; token?: string; previewSupported?: boolean | undefined };
type Catalog = {
  readonly pluginID: string;
  readonly route: AccessRoute;
  readonly type: string;
  users: number;
  observation: Observation;
  actions?: Partial<Record<ActionScope, ActionDescriptor[]>>;
};

const EMPTY: readonly never[] = Object.freeze([]);
const noop = () => undefined;
/** Every host entry is an item of this target: the host's own, with no connection and no resource. */
const HOST_TARGET: ActionTargetV1 = Object.freeze({ pluginID: HOST_PLUGIN, route: Object.freeze({ connection: '' }) });

function catalogType({ route, reference, typeTarget }: ActionTargetV1): string | undefined {
  const instance = reference !== undefined;
  const type = typeTarget !== undefined;
  if ((instance && type) || (route.connection === '' && (instance || type))) {
    return undefined;
  }

  return reference?.address.type ?? typeTarget?.type ?? '';
}

function catalogKey(pluginID: string, connection: string, type: string): string {
  return JSON.stringify([pluginID, connection, type]);
}

/** Own the invocation identity without retaining the record or any of its body. */
function ownTarget({ pluginID, reference, typeTarget }: ActionTargetV1, route: AccessRoute): ActionTargetV1 {
  if (reference) {
    const { address: { provider, authority, type, scope, id }, incarnation } = reference;
    const address = Object.freeze({ provider, authority, type, id,
      scope: Object.freeze(scope.map(({ dimension, value }) => Object.freeze({ dimension, value }))),
    });
    return Object.freeze({ pluginID, route, reference: Object.freeze(incarnation === undefined ? { address } : { address, incarnation }) });
  }

  if (typeTarget) {
    const { provider, authority, type, scope } = typeTarget;
    return Object.freeze({ pluginID, route, typeTarget: Object.freeze({ provider, authority, type,
      scope: Object.freeze(scope.map((entry) => entry.match === 'any'
        ? Object.freeze({ dimension: entry.dimension, match: entry.match })
        : Object.freeze({ dimension: entry.dimension, match: entry.match, values: Object.freeze([...entry.values]) }))),
    }) });
  }

  return Object.freeze({ pluginID, route });
}

function projectItem(target: ActionTargetV1, descriptor: ActionDescriptor, disabledReason?: string, expectedSourceRevision?: string, previewSupported?: boolean): ActionItemV1 {
  const ref = Object.freeze({ action: descriptor.id, target });
  return Object.freeze({
    ref, descriptor,
    ...(previewSupported === undefined ? undefined : { previewSupported }),
    ...(disabledReason === undefined ? undefined : { disabledReason }),
    ...(expectedSourceRevision === undefined ? undefined : { expectedSourceRevision }),
  });
}

function freezeDescriptorTree(value: unknown): void {
  if (!value || typeof value !== 'object') {
    return;
  }

  const members = value as Record<string, unknown>;
  for (const key in members) {
    if (Object.hasOwn(members, key)) {
      freezeDescriptorTree(members[key]);
    }
  }

  Object.freeze(value);
}

/** Window-local discovery. The loader hands off admitted descriptors on each successful read. */
export function createActionStore(
  load: LoadCatalog, previewSupport?: (pluginID: string) => Promise<boolean | undefined>, loadHost?: LoadHostCatalog,
): ActionStore {
  const catalogs = new Map<string, Catalog>();
  const origins = new WeakMap<ActionItemV1, Observation>();
  const observationsByToken = new Map<string, Observation>();
  const failedDiscovery = new Set<Observation>();
  const builtinDeletes = new Set<ActionItemV1>();
  const subscriptions = new Set<{ readonly listener: () => void }>();
  let hostEntries = new Map<string, ActionDescriptor>();
  let hostItems: readonly ActionItemV1[] = EMPTY;
  let hostRevision: number | undefined;
  let hostReading = false;
  let hostAgain = false;
  let hostState: HostCatalogState = 'unread';
  let version = 0;
  let disposed = false;

  function publish(): void {
    const published = ++version;
    for (const subscription of [...subscriptions]) {
      // Reentrant writes already published the newer snapshot to live subscribers.
      if (published !== version) {
        break;
      }

      if (subscriptions.has(subscription)) {
        subscription.listener();
      }
    }
  }

  /** Keep the descriptor object of an entry the host declared again unchanged, so that what holds it keeps holding. */
  function applyHost(revision: number, descriptors: readonly ActionDescriptor[], recovered: boolean): void {
    if (revision === hostRevision) {
      // The list did not move, but a window that said it could not be read is told that it can be.
      if (recovered) {
        publish();
      }

      return;
    }

    const next = new Map<string, ActionDescriptor>();
    const items: ActionItemV1[] = [];
    for (const descriptor of descriptors) {
      // Only an id of the host's own form is the host's: anything else in this list is not an entry.
      if (typeof descriptor.id !== 'string' || !isHostActionID(descriptor.id) || next.has(descriptor.id)) {
        continue;
      }

      const before = hostEntries.get(descriptor.id);
      const kept = before !== undefined && JSON.stringify(before) === JSON.stringify(descriptor) ? before : descriptor;
      if (kept === descriptor) {
        freezeDescriptorTree(descriptor);
      }

      next.set(kept.id, kept);
      const previous = hostItems.find(({ descriptor: held }) => held === kept);
      items.push(previous ?? projectItem(HOST_TARGET, kept));
    }

    hostRevision = revision;
    hostEntries = next;
    hostItems = items.length === 0 ? EMPTY : Object.freeze(items);
    // A delete registered from an entry that is gone or declared differently is no longer the host's.
    for (const item of builtinDeletes) {
      if (hostEntries.get(item.descriptor.id) !== item.descriptor) {
        builtinDeletes.delete(item);
      }
    }

    publish();
  }

  function retryHostCatalog(): void {
    if (hostState === 'failed') {
      void readHostCatalog();
    }
  }

  async function readHostCatalog(): Promise<void> {
    if (loadHost === undefined || disposed) {
      return;
    }

    if (hostReading) {
      hostAgain = true;
      return;
    }

    hostReading = true;
    try {
      do {
        hostAgain = false;
        let answer: HostCatalogAnswer;
        try {
          answer = await loadHost();
        } catch {
          // The list the last read gave stays. What changed is that a read is owed, and a window is told so once.
          if (hostState !== 'failed') {
            hostState = 'failed';
            publish();
          }

          continue;
        }

        if (disposed) {
          return;
        }

        const recovered = hostState === 'failed';
        hostState = 'ready';
        applyHost(answer.revision, answer.actions, recovered);
      } while (hostAgain && !disposed);
    } finally {
      hostReading = false;
    }
  }

  function liveCatalog(observation: Observation | undefined): Catalog | undefined {
    if (observation === undefined) {
      return undefined;
    }

    const entry = catalogs.get(observation.key);
    return entry?.observation === observation ? entry : undefined;
  }

  function retireObservation(observation: Observation): void {
    failedDiscovery.delete(observation);
    if (observation.token !== undefined) {
      observationsByToken.delete(observation.token);
    }
  }

  function renew(entry: Catalog): Observation {
    retireObservation(entry.observation);
    entry.actions = undefined;
    const observation = { key: entry.observation.key };
    entry.observation = observation;
    return observation;
  }

  async function refresh(entry: Catalog, observation: Observation): Promise<void> {
    // Claim the demand before calling the loader so retain/focus/online join
    // this read instead of starting one of their own.
    failedDiscovery.delete(observation);
    let descriptors: readonly ActionDescriptor[];
    for (let attempt = 0; ; attempt++) {
      if (liveCatalog(observation) !== entry) {
        return;
      }

      try {
        descriptors = await load(entry.pluginID, entry.route, entry.type);
        break;
      } catch (error) {
        // A discovery reset can retire the native cache. Try that read once
        // more, but never replay the action that prompted discovery.
        if (attempt !== 0 || parseAppError(error).code !== 'RESET_REQUIRED') {
          if (liveCatalog(observation) === entry) {
            failedDiscovery.add(observation);
          }

          return;
        }
      }
    }

    if (liveCatalog(observation) !== entry) {
      return;
    }

    if (previewSupport !== undefined && descriptors.some(descriptor => descriptor.preview === 'dryRun')) {
      observation.previewSupported = await previewSupport(entry.pluginID);
      if (liveCatalog(observation) !== entry) {
        return;
      }
    }

    let actions: Catalog['actions'];
    for (const descriptor of descriptors) {
      // Catalog projections dispatch through the host service. Local presentation needs its own adapter.
      if (isHostActionID(descriptor.id) || descriptor.hidden === true || descriptor.effect === 'open-ui' ||
          (descriptor.effect === 'read' && descriptor.confirmation)) {
        continue;
      }

      freezeDescriptorTree(descriptor);
      actions ??= {};
      (actions[descriptor.scope] ??= []).push(descriptor);
    }

    if (actions) {
      if (actions.instance) {
        Object.freeze(actions.instance);
      }

      entry.actions = actions;
      publish();
    }
  }

  return {
    retain(target) {
      if (disposed) {
        return noop;
      }

      const type = catalogType(target);
      if (type === undefined) {
        return noop;
      }

      const { pluginID, route: { connection } } = target;
      const key = catalogKey(pluginID, connection, type);
      const entry: Catalog = catalogs.get(key) ?? { pluginID, route: Object.freeze({ connection }), type, users: 0, observation: { key } };
      const first = entry.users++ === 0;
      if (first) {
        catalogs.set(key, entry);
      }

      if (first || failedDiscovery.has(entry.observation)) {
        void refresh(entry, entry.observation);
      }

      let retained = true;
      return () => {
        if (!retained) {
          return;
        }

        retained = false;
        if (--entry.users !== 0 || catalogs.get(key) !== entry) {
          return;
        }

        catalogs.delete(key);
        retireObservation(entry.observation);
        if (entry.actions) {
          entry.actions = undefined;
          publish();
        }
      };
    },
    invalidate(pluginID, connection) {
      const retired: Array<{ entry: Catalog; observation: Observation }> = [];
      let visible = false;
      for (const entry of catalogs.values()) {
        if (entry.pluginID !== pluginID || (connection !== undefined && entry.route.connection !== connection)) {
          continue;
        }

        visible ||= entry.actions !== undefined;
        retired.push({ entry, observation: renew(entry) });
      }

      for (const item of builtinDeletes) {
        const target = item.ref.target;
        if (target.pluginID === pluginID && (connection === undefined || target.route.connection === connection)) {
          builtinDeletes.delete(item);
          visible = true;
        }
      }

      if (visible) {
        publish();
      }

      for (const { entry, observation } of retired) {
        void refresh(entry, observation);
      }
    },
    refreshAfterReset(itemOrToken) {
      const observation = typeof itemOrToken === 'string' ? observationsByToken.get(itemOrToken) : origins.get(itemOrToken);
      const entry = liveCatalog(observation);
      if (entry === undefined) {
        return;
      }

      const next = renew(entry);
      publish();
      void refresh(entry, next);
    },
    retryFailedDiscovery() {
      retryHostCatalog();
      if (failedDiscovery.size === 0) {
        return;
      }

      for (const observation of [...failedDiscovery]) {
        const entry = liveCatalog(observation);
        if (entry !== undefined && failedDiscovery.has(observation)) {
          void refresh(entry, observation);
        }
      }
    },
    catalogToken(item) {
      const observation = origins.get(item);
      if (observation === undefined || liveCatalog(observation) === undefined) {
        return undefined;
      }

      if (observation.token === undefined) {
        observation.token = crypto.randomUUID();
        observationsByToken.set(observation.token, observation);
      }

      return observation.token;
    },
    subscribe(listener) {
      if (disposed) {
        return noop;
      }

      const subscription = { listener };
      subscriptions.add(subscription);
      return () => {
        subscriptions.delete(subscription); 
      };
    },
    snapshot: () => version,
    instanceDescriptors(target) {
      if (!target.typeTarget) {
        return EMPTY;
      }

      const type = catalogType(target);
      if (type === undefined) {
        return EMPTY;
      }

      const key = catalogKey(target.pluginID, target.route.connection, type);
      return catalogs.get(key)?.actions?.instance ?? EMPTY;
    },
    items(target) {
      const type = catalogType(target);
      if (type === undefined) {
        return EMPTY;
      }

      const entry = catalogs.get(catalogKey(target.pluginID, target.route.connection, type));
      const scope = target.reference ? 'instance' : target.typeTarget ? 'type' : target.route.connection ? 'connection' : 'plugin';
      const descriptors = entry?.actions?.[scope];
      if (!entry || !descriptors) {
        return EMPTY;
      }

      const owned = ownTarget(target, entry.route);
      const { record } = target;
      return descriptors.map((descriptor) => {
        const needsRevision = requiresSourceRevision(descriptor);
        const sourceRevision = needsRevision ? record?.sourceRevision : undefined;
        const revision = typeof sourceRevision === 'string' && sourceRevision.length > 0 && owned.reference !== undefined &&
          record !== undefined && sameReference(owned.reference, record.reference) ? sourceRevision : undefined;
        const disabledReason = actionDisabledReason(descriptor.availability, target) ??
          (needsRevision && revision === undefined ? 'The current resource revision is unavailable.' : undefined);
        const item = projectItem(owned, descriptor, disabledReason, revision, entry.observation.previewSupported);
        origins.set(item, entry.observation);
        return item;
      });
    },
    readHost() {
      void readHostCatalog();
    },
    retryHost: retryHostCatalog,
    hostState: () => hostState,
    hostItems: () => hostItems,
    hostEntry: (id) => hostEntries.get(id),
    registerBuiltinDelete(target) {
      const descriptor = hostEntries.get(HOST_DELETE_ENTRY);
      if (disposed || descriptor?.scope !== 'instance' ||
          descriptor.effect !== 'destructive' || descriptor.streaming || !target.reference?.incarnation ||
          target.typeTarget !== undefined || !target.pluginID || !target.route.connection) {
        return undefined;
      }

      const route = Object.freeze({ connection: target.route.connection });
      const item = projectItem(ownTarget(target, route), descriptor);
      builtinDeletes.add(item);
      return {
        item,
        release() {
          if (builtinDeletes.delete(item)) {
            publish();
          } 
        },
      };
    },
    current(item) {
      if (builtinDeletes.has(item) || hostItems.includes(item)) {
        return true;
      }

      return liveCatalog(origins.get(item)) !== undefined;
    },
    dispose() {
      if (disposed) {
        return;
      }

      disposed = true;
      let visible = builtinDeletes.size > 0 || hostItems.length > 0;
      builtinDeletes.clear();
      hostEntries = new Map();
      hostItems = EMPTY;
      for (const entry of catalogs.values()) {
        visible ||= entry.actions !== undefined;
        entry.actions = undefined;
      }

      catalogs.clear();
      observationsByToken.clear();
      failedDiscovery.clear();
      if (visible) {
        publish();
      }

      subscriptions.clear();
    },
  };
}
