import {
  parseAppError,
  type AccessRoute,
  type ActionDescriptor,
  type ActionScope,
  type ResourceRecord,
} from '@omniviewdev/runtime/ui/v2';
import {
  actionDisabledReason,
  DEFERRED_TO_BATCH_CHECK,
  sameReference,
  type ProviderAccessState,
} from './availability';
import { requiresSourceRevision } from '../../../shell/core/actions/parameters';
import {
  HOST_DELETE_ENTRY,
  HOST_PLUGIN,
  isHostActionID,
  isListedAction,
  type ActionItemV1,
  type ActionTargetV1,
} from './types';
import { addListener } from '../../../listen';

export type ActionStore = {
  retain(target: ActionTargetV1): () => void;
  /** Retire retained catalogs for one connection, or all catalogs of a plugin. */
  invalidate(pluginID: string, connection?: string): void;
  /** Reads a connection's catalogs again, its own and what it lent: what is held stays until the answer, and what the person may do with it is asked anew. */
  reread(pluginID: string, connection: string): void;
  /** Refresh only the retained observation that issued a rejected action. */
  refreshAfterReset(itemOrToken: ActionItemV1 | string): void;
  /** Try discovery again only for retained catalogs that failed to load. */
  retryFailedDiscovery(): void;
  /** Opaque observation identity to correlate asynchronous native resets. */
  catalogToken(item: ActionItemV1): string | undefined;
  subscribe(listener: () => void): () => void;
  snapshot(): number;
  /** Every declaration of a type that a retained catalog read, those offered to nobody included, and whether it was read. Nothing is read here. */
  typeCatalog(pluginID: string, connection: string, type: string): TypeCatalog;
  /** The read of a type's catalog that is under way, over when it has answered or failed or its catalog is dropped; `undefined` where none is. Nothing is read here. */
  typeLoad(pluginID: string, connection: string, type: string): Promise<void> | undefined;
  /** With `batch`, the provider arm is left to the host's batch check (`DEFERRED_TO_BATCH_CHECK`): only a bulk command asks for it. */
  items(target: ActionTargetV1, batch?: boolean): readonly ActionItemV1[];
  /**
   * Ask the plugin, once, whether the person's own credential allows the arm-declaring items of this target, and keep the answer
   * until the returned release runs (the menu closing) or the catalog observation is renewed. It asks nothing for a target none
   * of whose items declare the arm, and a second request for the same target while one is held joins it. Call it when a person
   * opens a menu, never for a row on screen. The answer can only disable an item or say why. For a newer version of the object take
   * the new hold before the old one goes: what was answered of the old version stands until the new one is answered.
   */
  requestAccess(target: ActionTargetV1): () => void;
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

export type BuiltinDeleteRegistration = { readonly item: ActionItemV1; release(): void };

/** `undefined`: there is no catalog to read now, so the type's stays unread. */
type LoadCatalog = (
  pluginID: string,
  route: AccessRoute,
  type: string,
) => Promise<readonly ActionDescriptor[] | undefined>;
/** `unread`: no read has ended. `ready`: the last read answered. `failed`: the last read did not, and one is owed. */
export type HostCatalogState = 'unread' | 'ready' | 'failed';
/** What a retained catalog of a type declares, by action id, and how its read ended. */
export type TypeCatalog = {
  readonly state: HostCatalogState;
  readonly declared: ReadonlyMap<string, ActionDescriptor>;
};
const UNREAD: TypeCatalog = Object.freeze({
  state: 'unread',
  declared: new Map<string, ActionDescriptor>(),
});
const UNANSWERED: TypeCatalog = Object.freeze({ state: 'failed', declared: UNREAD.declared });

/** What one read of the host's list answers: the descriptors, and the revision of the list they were read at. */
type HostCatalogAnswer = {
  readonly revision: number;
  readonly actions: readonly ActionDescriptor[];
};
type LoadHostCatalog = () => Promise<HostCatalogAnswer>;
/**
 * One call for the target and the ids of its arm-declaring actions (at most 32, the SDK's bound of a request). A rejection answers unknown
 * for each. The signal aborts when no menu is waiting for the answer any more: the call is cancelled and its slot given back.
 */
export type AskAccess = (
  target: ActionTargetV1,
  actions: readonly string[],
  signal: AbortSignal,
) => Promise<readonly AccessAnswer[]>;
/** The SDK's bound of the action ids of one access request (`MaxActionAccessActions`). */
const ACCESS_REQUEST_IDS = 32;
/** The host's bound of provider access calls in flight for one caller (`accessRealmQuota`). */
const ACCESS_CONCURRENCY = 4;
export type AccessAnswer = {
  readonly action: string;
  readonly state: 'allowed' | 'denied' | 'unknown';
  readonly reason?: string;
};
type Observation = {
  readonly key: string;
  token?: string;
  previewSupported?: boolean | undefined;
  /** Set while its catalog is being read; the promise is made for whoever waits. */
  loading?: boolean;
  loaded?: PromiseWithResolvers<void> | undefined;
};
/** The answers held for one menu's target. They belong to one catalog observation and die with it. */
type Access = {
  readonly observation: Observation;
  readonly abort: AbortController;
  /** The object they are of, whatever its version (`objectKey`). */
  readonly object: string;
  users: number;
  answers?: Map<string, ProviderAccessState>;
  /** What was answered of the version of the object before this one: it stands until the answers are here. */
  readonly before: ReadonlyMap<string, ProviderAccessState> | undefined;
};
type Catalog = {
  readonly pluginID: string;
  readonly route: AccessRoute;
  /** What the catalog is read by: `route`, with the owner of a borrowed connection. */
  readonly from: AccessRoute;
  readonly type: string;
  users: number;
  observation: Observation;
  actions?: Partial<Record<ActionScope, ActionDescriptor[]>>;
  /** What the last read that answered declared. */
  declared?: ReadonlyMap<string, ActionDescriptor>;
};

const EMPTY: readonly never[] = Object.freeze([]);
const noop = () => undefined;
/** Every host entry is an item of this target: the host's own, with no connection and no resource. */
const HOST_TARGET: ActionTargetV1 = Object.freeze({
  pluginID: HOST_PLUGIN,
  route: Object.freeze({ connection: '' }),
});
const UNKNOWN_ACCESS: ProviderAccessState = Object.freeze({ kind: 'answered', state: 'unknown' });

function scopeOf({ reference, typeTarget, route }: ActionTargetV1): ActionScope {
  return reference ? 'instance' : typeTarget ? 'type' : route.connection ? 'connection' : 'plugin';
}

/** One target of one catalog observation, whatever version of it a menu read: a recreated object is another one. */
function objectKey(
  { pluginID, route, reference, typeTarget }: ActionTargetV1,
  observation: Observation,
): string {
  return JSON.stringify([
    observation.key,
    pluginID,
    route.connection,
    reference === undefined ? null : [reference.address, reference.incarnation ?? null],
    typeTarget ?? null,
  ]);
}

/** The answers are held for one version of the object, by its source revision: a changed object asks again. */
const accessKey = (target: ActionTargetV1, object: string): string =>
  JSON.stringify([object, target.record?.sourceRevision ?? null]);

function catalogType({ route, reference, typeTarget }: ActionTargetV1): string | undefined {
  const instance = reference !== undefined;
  const type = typeTarget !== undefined;
  if ((instance && type) || (route.connection === '' && (instance || type))) {
    return undefined;
  }

  return reference?.address.type ?? typeTarget?.type ?? '';
}

function catalogKey(pluginID: string, connection: string, type: string, owner?: string): string {
  return JSON.stringify([pluginID, connection, type, owner]);
}

/** Own the invocation identity without retaining the record or any of its body. */
function ownTarget(
  { pluginID, reference, typeTarget }: ActionTargetV1,
  route: AccessRoute,
): ActionTargetV1 {
  if (reference) {
    const {
      address: { provider, authority, type, scope, id },
      incarnation,
    } = reference;
    const address = Object.freeze({
      provider,
      authority,
      type,
      id,
      scope: Object.freeze(
        scope.map(({ dimension, value }) => Object.freeze({ dimension, value })),
      ),
    });
    return Object.freeze({
      pluginID,
      route,
      reference: Object.freeze(incarnation === undefined ? { address } : { address, incarnation }),
    });
  }

  if (typeTarget) {
    const { provider, authority, type, scope } = typeTarget;
    return Object.freeze({
      pluginID,
      route,
      typeTarget: Object.freeze({
        provider,
        authority,
        type,
        scope: Object.freeze(
          scope.map((entry) =>
            entry.match === 'any'
              ? Object.freeze({ dimension: entry.dimension, match: entry.match })
              : Object.freeze({
                  dimension: entry.dimension,
                  match: entry.match,
                  values: Object.freeze([...entry.values]),
                }),
          ),
        ),
      }),
    });
  }

  return Object.freeze({ pluginID, route });
}

// A record with no source revision is told from another by a token of its own, which holds nothing of it.
const readings = new WeakMap<ResourceRecord, symbol>();

/** For a reference without an incarnation alone: the source revision of the record read, or else which record was read. */
function unpinnedVersionOf({ reference, record }: ActionTargetV1): string | symbol | undefined {
  if (reference === undefined || reference.incarnation !== undefined || record === undefined) {
    return undefined;
  }

  if (record.sourceRevision) {
    return record.sourceRevision;
  }

  let token = readings.get(record);
  if (token === undefined) {
    readings.set(record, (token = Symbol('reading')));
  }

  return token;
}

/** The revision of the record each item was projected from, where the page published one: what says that the object has changed since. */
const recordRevisions = new WeakMap<ActionItemV1, string>();
export const recordRevisionOf = (item: ActionItemV1): string | undefined =>
  recordRevisions.get(item);

/** The catalog each item was projected from: its own type's or connection's, borrowed or not. */
const itemCatalogs = new WeakMap<ActionItemV1, Catalog>();
/** What that catalog declares, with the actions no menu offers. */
export const declaredBeside = (
  item: ActionItemV1,
): ReadonlyMap<string, ActionDescriptor> | undefined => itemCatalogs.get(item)?.declared;

function projectItem(
  target: ActionTargetV1,
  descriptor: ActionDescriptor,
  disabledReason?: string,
  expectedSourceRevision?: string,
  previewSupported?: boolean,
  unpinnedVersion?: string | symbol,
): ActionItemV1 {
  const ref = Object.freeze({ action: descriptor.id, target });
  return Object.freeze({
    ref,
    descriptor,
    ...(previewSupported === undefined ? undefined : { previewSupported }),
    ...(disabledReason === undefined ? undefined : { disabledReason }),
    ...(expectedSourceRevision === undefined ? undefined : { expectedSourceRevision }),
    ...(unpinnedVersion === undefined ? undefined : { unpinnedVersion }),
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
  load: LoadCatalog,
  previewSupport?: (pluginID: string) => Promise<boolean | undefined>,
  loadHost?: LoadHostCatalog,
  askAccess?: AskAccess,
): ActionStore {
  const catalogs = new Map<string, Catalog>();
  const accesses = new Map<string, Access>();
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
  function applyHost(
    revision: number,
    descriptors: readonly ActionDescriptor[],
    recovered: boolean,
  ): void {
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
      if (
        typeof descriptor.id !== 'string' ||
        !isHostActionID(descriptor.id) ||
        next.has(descriptor.id)
      ) {
        continue;
      }

      const before = hostEntries.get(descriptor.id);
      const kept =
        before !== undefined && JSON.stringify(before) === JSON.stringify(descriptor)
          ? before
          : descriptor;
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

  /** The read of an observation's catalog is over, or no longer anyone's: whoever waits for it goes on. */
  function endLoad(observation: Observation): void {
    observation.loading = false;
    observation.loaded?.resolve();
    observation.loaded = undefined;
  }

  function retireObservation(observation: Observation): void {
    endLoad(observation);
    failedDiscovery.delete(observation);
    for (const [key, access] of accesses) {
      if (access.observation === observation) {
        accesses.delete(key);
        access.abort.abort();
      }
    }

    if (observation.token !== undefined) {
      observationsByToken.delete(observation.token);
    }
  }

  function renew(entry: Catalog): Observation {
    retireObservation(entry.observation);
    entry.actions = undefined;
    entry.declared = undefined;
    const observation = { key: entry.observation.key };
    entry.observation = observation;
    return observation;
  }

  function accessOf(
    target: ActionTargetV1,
    observation: Observation,
    descriptor: ActionDescriptor,
  ): ProviderAccessState | undefined {
    if (descriptor.availability?.provider === undefined) {
      return undefined;
    }

    const held = accesses.get(accessKey(target, objectKey(target, observation)));
    if (held === undefined || held.observation !== observation) {
      return undefined;
    }

    return (
      (held.answers ?? held.before)?.get(descriptor.id) ??
      (held.answers === undefined ? { kind: 'pending' } : UNKNOWN_ACCESS)
    );
  }

  async function ask(
    send: AskAccess,
    access: Access,
    key: string,
    entry: Catalog,
    target: ActionTargetV1,
    ids: readonly string[],
  ): Promise<void> {
    const chunks: string[][] = [];
    for (let start = 0; start < ids.length; start += ACCESS_REQUEST_IDS) {
      chunks.push(ids.slice(start, start + ACCESS_REQUEST_IDS));
    }

    // The host lets one caller have four calls to a provider at once and answers `unknown` to a fifth without asking. Requests are
    // queued within that bound, so that every id of a long menu gets a real answer as the slots free up; a menu that is gone starts
    // no queued request. A request that fails is unknown for its own ids alone, never an answer of allowed or denied.
    const answers = new Map<string, ProviderAccessState>();
    const queue = [...chunks];
    const work = async () => {
      for (
        let chunk = queue.shift();
        chunk !== undefined && !access.abort.signal.aborted;
        chunk = queue.shift()
      ) {
        try {
          const received = await send(target, chunk, access.abort.signal);
          for (const { action, state, reason } of received) {
            if (chunk.includes(action)) {
              answers.set(action, {
                kind: 'answered',
                state,
                ...(reason === undefined ? undefined : { reason }),
              });
            }
          }
        } catch {
          // Unknown for this request's ids.
        }
      }
    };

    await Promise.all(Array.from({ length: Math.min(ACCESS_CONCURRENCY, chunks.length) }, work));

    if (
      access.abort.signal.aborted ||
      liveCatalog(access.observation) !== entry ||
      accesses.get(key) !== access
    ) {
      return;
    }

    access.answers = answers;
    publish();
  }

  async function refresh(entry: Catalog, observation: Observation): Promise<void> {
    observation.loading = true;
    try {
      await discover(entry, observation);
    } finally {
      endLoad(observation);
    }
  }

  async function discover(entry: Catalog, observation: Observation): Promise<void> {
    // Claim the demand before calling the loader so retain/focus/online join
    // this read instead of starting one of their own.
    failedDiscovery.delete(observation);
    let descriptors: readonly ActionDescriptor[] | undefined;
    for (let attempt = 0; ; attempt++) {
      if (liveCatalog(observation) !== entry) {
        return;
      }

      try {
        descriptors = await load(entry.pluginID, entry.from, entry.type);
        break;
      } catch (error) {
        // A discovery reset can retire the native cache. Try that read once
        // more, but never replay the action that prompted discovery.
        if (attempt !== 0 || parseAppError(error).code !== 'RESET_REQUIRED') {
          if (liveCatalog(observation) === entry) {
            failedDiscovery.add(observation);
            // Whoever waits for the list is told that it is not coming.
            publish();
          }

          return;
        }
      }
    }

    if (liveCatalog(observation) !== entry || descriptors === undefined) {
      return;
    }

    if (
      previewSupport !== undefined &&
      descriptors.some((descriptor) => descriptor.preview === 'dryRun')
    ) {
      observation.previewSupported = await previewSupport(entry.pluginID);
      if (liveCatalog(observation) !== entry) {
        return;
      }
    }

    entry.declared = new Map(descriptors.map((descriptor) => [descriptor.id, descriptor]));
    let actions: Catalog['actions'];
    for (const descriptor of descriptors) {
      // Catalog projections dispatch through the host service. Local presentation needs its own adapter.
      if (!isListedAction(descriptor)) {
        continue;
      }

      freezeDescriptorTree(descriptor);
      actions ??= {};
      (actions[descriptor.scope] ??= []).push(descriptor);
    }

    if (actions?.instance) {
      Object.freeze(actions.instance);
    }

    // What a catalog that is read again offers no more goes with its answer.
    entry.actions = actions;

    publish();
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

      const {
        pluginID,
        route: { connection },
        owner,
      } = target;
      const key = catalogKey(pluginID, connection, type, owner);
      let entry = catalogs.get(key);
      if (entry === undefined) {
        const route = Object.freeze({ connection });
        entry = {
          pluginID,
          route,
          from: owner === undefined ? route : Object.freeze({ connection, owner }),
          type,
          users: 0,
          observation: { key },
        };
      }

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
        if (
          entry.pluginID !== pluginID ||
          (connection !== undefined && entry.route.connection !== connection)
        ) {
          continue;
        }

        // A catalog that offers nothing still titles runs.
        visible ||= entry.declared !== undefined;
        retired.push({ entry, observation: renew(entry) });
      }

      for (const item of builtinDeletes) {
        const target = item.ref.target;
        if (
          target.pluginID === pluginID &&
          (connection === undefined || target.route.connection === connection)
        ) {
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
    reread(pluginID, connection) {
      for (const entry of catalogs.values()) {
        const { observation } = entry;
        if (
          entry.route.connection !== connection ||
          (entry.pluginID !== pluginID &&
            (entry.from as { readonly owner?: string }).owner !== pluginID) ||
          observation.loading
        ) {
          continue;
        }

        void refresh(entry, observation).then(() => {
          for (const [key, access] of accesses) {
            if (access.observation === observation) {
              accesses.delete(key);
              access.abort.abort();
            }
          }

          publish();
        });
      }
    },
    refreshAfterReset(itemOrToken) {
      const observation =
        typeof itemOrToken === 'string'
          ? observationsByToken.get(itemOrToken)
          : origins.get(itemOrToken);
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
      return addListener(subscriptions, subscription);
    },
    snapshot: () => version,
    requestAccess(target) {
      const type = catalogType(target);
      const entry =
        type === undefined
          ? undefined
          : catalogs.get(catalogKey(target.pluginID, target.route.connection, type));
      const armed = (entry?.actions?.[scopeOf(target)] ?? EMPTY).filter(
        ({ availability }) => availability?.provider !== undefined,
      );
      if (disposed || askAccess === undefined || entry === undefined || armed.length === 0) {
        return noop;
      }

      const object = objectKey(target, entry.observation);
      const key = accessKey(target, object);
      let access = accesses.get(key);
      if (access === undefined || access.observation !== entry.observation) {
        // A menu takes its hold on the new version before it lets the old one go, so the old one is still here.
        let before: Access['before'];
        for (const held of accesses.values()) {
          if (held.object === object && held.observation === entry.observation) {
            before = held.answers ?? held.before ?? before;
          }
        }

        const created: Access = {
          observation: entry.observation,
          object,
          before,
          abort: new AbortController(),
          users: 0,
        };
        access = created;
        accesses.set(key, created);
        void ask(
          askAccess,
          created,
          key,
          entry,
          ownTarget(target, entry.route),
          armed.map(({ id }) => id),
        );
        // Tell the open menus that the items now wait for an answer.
        publish();
      }

      const held = access;
      held.users++;
      let released = false;
      return () => {
        if (released) {
          return;
        }

        released = true;
        if (--held.users === 0) {
          if (accesses.get(key) === held) {
            accesses.delete(key);
          }

          held.abort.abort();
        }
      };
    },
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
    typeCatalog(pluginID, connection, type) {
      const entry = catalogs.get(catalogKey(pluginID, connection, type));
      if (entry === undefined) {
        return UNREAD;
      }

      if (failedDiscovery.has(entry.observation)) {
        return UNANSWERED;
      }

      return entry.declared === undefined ? UNREAD : { state: 'ready', declared: entry.declared };
    },
    typeLoad(pluginID, connection, type): Promise<void> | undefined {
      const observation = catalogs.get(catalogKey(pluginID, connection, type))?.observation;
      return observation?.loading === true
        ? (observation.loaded ??= Promise.withResolvers()).promise
        : undefined;
    },
    items(target, batch = false) {
      const type = catalogType(target);
      if (type === undefined) {
        return EMPTY;
      }

      const entry = catalogs.get(
        catalogKey(target.pluginID, target.route.connection, type, target.owner),
      );
      const scope = scopeOf(target);
      const descriptors = entry?.actions?.[scope];
      if (!entry || !descriptors) {
        return EMPTY;
      }

      const owned = ownTarget(target, entry.route);
      const { record } = target;
      return descriptors.map((descriptor) => {
        const needsRevision = requiresSourceRevision(descriptor);
        const sourceRevision = needsRevision ? record?.sourceRevision : undefined;
        const revision =
          typeof sourceRevision === 'string' &&
          sourceRevision.length > 0 &&
          owned.reference !== undefined &&
          record !== undefined &&
          sameReference(owned.reference, record.reference)
            ? sourceRevision
            : undefined;
        const disabledReason =
          actionDisabledReason(
            descriptor.availability,
            target,
            batch ? DEFERRED_TO_BATCH_CHECK : accessOf(target, entry.observation, descriptor),
          ) ??
          (needsRevision && revision === undefined
            ? 'The current resource revision is unavailable.'
            : undefined);
        const item = projectItem(
          owned,
          descriptor,
          disabledReason,
          revision,
          entry.observation.previewSupported,
          unpinnedVersionOf(target),
        );
        origins.set(item, entry.observation);
        itemCatalogs.set(item, entry);
        if (record?.sourceRevision !== undefined) {
          recordRevisions.set(item, record.sourceRevision);
        }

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
      if (
        disposed ||
        descriptor?.scope !== 'instance' ||
        descriptor.effect !== 'destructive' ||
        descriptor.streaming ||
        !target.reference?.incarnation ||
        target.typeTarget !== undefined ||
        !target.pluginID ||
        !target.route.connection
      ) {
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
        endLoad(entry.observation);
      }

      catalogs.clear();
      for (const access of accesses.values()) {
        access.abort.abort();
      }

      accesses.clear();
      observationsByToken.clear();
      failedDiscovery.clear();
      if (visible) {
        publish();
      }

      subscriptions.clear();
    },
  };
}
