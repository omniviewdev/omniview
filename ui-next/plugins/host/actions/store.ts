import type { AccessRoute, ActionDescriptor, ActionScope } from '@omniviewdev/runtime/ui/v2';
import { actionDisabledReason } from './availability';
import type { ActionItemV1, ActionTargetV1 } from './types';

export interface ActionStore {
  retain(target: ActionTargetV1): () => void;
  /** Retire retained catalogs for one connection, or all catalogs of a plugin. */
  invalidate(pluginID: string, connection?: string): void;
  subscribe(listener: () => void): () => void;
  snapshot(): number;
  items(target: ActionTargetV1): readonly ActionItemV1[];
  current(item: ActionItemV1): boolean;
  dispose(): void;
}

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

const NO_ACTIONS: readonly ActionItemV1[] = Object.freeze([]);
const noop = () => {};

function catalogType({ route, reference, typeTarget }: ActionTargetV1): string | undefined {
  if ((reference && typeTarget) || (!route.connection && (reference || typeTarget))) return undefined;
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

function freezeDescriptorTree(value: unknown): void {
  if (!value || typeof value !== 'object') return;
  const members = value as Record<string, unknown>;
  for (const key in members) {
    if (Object.hasOwn(members, key)) freezeDescriptorTree(members[key]);
  }
  Object.freeze(value);
}

/** Window-local discovery. The loader hands off admitted descriptors on each successful read. */
export function createActionStore(load: LoadCatalog): ActionStore {
  const catalogs = new Map<string, Catalog>();
  const origins = new WeakMap<ActionItemV1, Observation>();
  const subscriptions = new Set<{ readonly listener: () => void }>();
  let version = 0;
  let disposed = false;

  function publish(): void {
    const published = ++version;
    for (const subscription of [...subscriptions]) {
      // Reentrant writes already published the newer snapshot to live subscribers.
      if (published !== version) break;
      if (subscriptions.has(subscription)) subscription.listener();
    }
  }

  function isLive(entry: Catalog, observation: Observation): boolean {
    return catalogs.get(observation.key) === entry && entry.observation === observation;
  }

  async function refresh(entry: Catalog, observation: Observation): Promise<void> {
    if (!isLive(entry, observation)) return;
    let descriptors: readonly ActionDescriptor[];
    try {
      descriptors = await load(entry.pluginID, entry.route, entry.type);
    } catch {
      // A failed read leaves no catalog. A lifecycle invalidation can try again.
      return;
    }
    if (!isLive(entry, observation)) return;

    let actions: Catalog['actions'];
    for (const descriptor of descriptors) {
      if (descriptor.hidden || (descriptor.effect === 'read' && descriptor.confirmation)) continue;
      freezeDescriptorTree(descriptor);
      actions ??= {};
      (actions[descriptor.scope] ??= []).push(descriptor);
    }
    if (actions) {
      entry.actions = actions;
      publish();
    }
  }

  return {
    retain(target) {
      if (disposed) return noop;
      const type = catalogType(target);
      if (type === undefined) return noop;
      const { pluginID, route: { connection } } = target;
      const key = catalogKey(pluginID, connection, type);
      const entry = catalogs.get(key) ?? { pluginID, route: Object.freeze({ connection }), type, users: 0, observation: { key } };
      if (entry.users++ === 0) {
        catalogs.set(key, entry);
        void refresh(entry, entry.observation);
      }
      let retained = true;
      return () => {
        if (!retained) return;
        retained = false;
        if (--entry.users !== 0 || catalogs.get(key) !== entry) return;
        catalogs.delete(key);
        if (entry.actions) {
          entry.actions = undefined;
          publish();
        }
      };
    },
    invalidate(pluginID, connection) {
      const retired: { entry: Catalog; observation: Observation }[] = [];
      let visible = false;
      for (const [key, entry] of catalogs) {
        if (entry.pluginID !== pluginID || (connection !== undefined && entry.route.connection !== connection)) continue;
        visible ||= entry.actions !== undefined;
        entry.actions = undefined;
        const observation = { key };
        entry.observation = observation;
        retired.push({ entry, observation });
      }
      if (visible) publish();
      for (const { entry, observation } of retired) void refresh(entry, observation);
    },
    subscribe(listener) {
      if (disposed) return noop;
      const subscription = { listener };
      subscriptions.add(subscription);
      return () => { subscriptions.delete(subscription); };
    },
    snapshot: () => version,
    items(target) {
      const type = catalogType(target);
      if (type === undefined) return NO_ACTIONS;
      const entry = catalogs.get(catalogKey(target.pluginID, target.route.connection, type));
      const scope = target.reference ? 'instance' : target.typeTarget ? 'type' : target.route.connection ? 'connection' : 'plugin';
      const descriptors = entry?.actions?.[scope];
      if (!entry || !descriptors) return NO_ACTIONS;

      const owned = ownTarget(target, entry.route);
      return descriptors.map((descriptor) => {
        const disabledReason = actionDisabledReason(descriptor.availability, target);
        const ref = Object.freeze({ action: descriptor.id, target: owned });
        const item: ActionItemV1 = Object.freeze({ ref, descriptor, ...(disabledReason === undefined ? {} : { disabledReason }) });
        origins.set(item, entry.observation);
        return item;
      });
    },
    current(item) {
      const observation = origins.get(item);
      return observation !== undefined && catalogs.get(observation.key)?.observation === observation;
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      let visible = false;
      for (const entry of catalogs.values()) {
        visible ||= entry.actions !== undefined;
        entry.actions = undefined;
      }
      catalogs.clear();
      if (visible) publish();
      subscriptions.clear();
    },
  };
}
