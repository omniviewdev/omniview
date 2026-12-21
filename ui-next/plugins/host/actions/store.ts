import { parseAppError, type AccessRoute, type ActionDescriptor, type ActionScope } from '@omniviewdev/runtime/ui/v2';
import { actionDisabledReason, sameReference } from './availability';
import { requiresSourceRevision } from './parameters';
import { BUILTIN_DELETE_ACTION, type ActionItemV1, type ActionTargetV1 } from './types';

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
  /** Only the host's verified delete path may register one. It never enters plugin discovery. */
  registerBuiltinDelete(target: ActionTargetV1, descriptor: ActionDescriptor): BuiltinDeleteRegistration | undefined;
  current(item: ActionItemV1): boolean;
  dispose(): void;
};

export type BuiltinDeleteRegistration = {
  readonly item: ActionItemV1;
  release(): void;
};

type LoadCatalog = (pluginID: string, route: AccessRoute, type: string) => Promise<readonly ActionDescriptor[]>;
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
export function createActionStore(load: LoadCatalog, previewSupport?: (pluginID: string) => Promise<boolean | undefined>): ActionStore {
  const catalogs = new Map<string, Catalog>();
  const origins = new WeakMap<ActionItemV1, Observation>();
  const observationsByToken = new Map<string, Observation>();
  const failedDiscovery = new Set<Observation>();
  const builtinDeletes = new Set<ActionItemV1>();
  const subscriptions = new Set<{ readonly listener: () => void }>();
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
      if (descriptor.id === BUILTIN_DELETE_ACTION || descriptor.hidden === true || descriptor.effect === 'open-ui' ||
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
    registerBuiltinDelete(target, descriptor) {
      if (disposed || descriptor.id !== BUILTIN_DELETE_ACTION || descriptor.scope !== 'instance' ||
          descriptor.effect !== 'destructive' || descriptor.streaming || !target.reference?.incarnation ||
          target.typeTarget !== undefined || !target.pluginID || !target.route.connection) {
        return undefined;
      }

      freezeDescriptorTree(descriptor);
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
      if (builtinDeletes.has(item)) {
        return true;
      }

      return liveCatalog(origins.get(item)) !== undefined;
    },
    dispose() {
      if (disposed) {
        return;
      }

      disposed = true;
      let visible = builtinDeletes.size > 0;
      builtinDeletes.clear();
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
