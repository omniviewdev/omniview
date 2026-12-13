import type { AccessRoute, ActionDescriptor, ActionScope } from '@omniviewdev/runtime/ui/v2';
import { actionDisabledReason, sameReference } from './availability';
import { requiresSourceRevision } from './parameters';
import { BUILTIN_DELETE_ACTION, type ActionItemV1, type ActionTargetV1 } from './types';

export type ActionStore = {
  retain(target: ActionTargetV1): () => void;
  /** Retire retained catalogs for one connection, or all catalogs of a plugin. */
  invalidate(pluginID: string, connection?: string): void;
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
type Observation = { readonly key: string };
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

function projectItem(target: ActionTargetV1, descriptor: ActionDescriptor, disabledReason?: string, expectedSourceRevision?: string): ActionItemV1 {
  const ref = Object.freeze({ action: descriptor.id, target });
  return Object.freeze({
    ref, descriptor,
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
export function createActionStore(load: LoadCatalog): ActionStore {
  const catalogs = new Map<string, Catalog>();
  const origins = new WeakMap<ActionItemV1, Observation>();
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

  function isLive(entry: Catalog, observation: Observation): boolean {
    return catalogs.get(observation.key) === entry && entry.observation === observation;
  }

  async function refresh(entry: Catalog, observation: Observation): Promise<void> {
    if (!isLive(entry, observation)) {
      return;
    }

    let descriptors: readonly ActionDescriptor[];
    try {
      descriptors = await load(entry.pluginID, entry.route, entry.type);
    } catch {
      // A failed read leaves no catalog. A lifecycle invalidation can try again.
      return;
    }

    if (!isLive(entry, observation)) {
      return;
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
      if (entry.users++ === 0) {
        catalogs.set(key, entry);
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
        if (entry.actions) {
          entry.actions = undefined;
          publish();
        }
      };
    },
    invalidate(pluginID, connection) {
      const retired: Array<{ entry: Catalog; observation: Observation }> = [];
      let visible = false;
      for (const [key, entry] of catalogs) {
        if (entry.pluginID !== pluginID || (connection !== undefined && entry.route.connection !== connection)) {
          continue;
        }

        visible ||= entry.actions !== undefined;
        entry.actions = undefined;
        const observation = { key };
        entry.observation = observation;
        retired.push({ entry, observation });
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
        const item = projectItem(owned, descriptor, disabledReason, revision);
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

      const observation = origins.get(item);
      return observation !== undefined && catalogs.get(observation.key)?.observation === observation;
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
      if (visible) {
        publish();
      }

      subscriptions.clear();
    },
  };
}
