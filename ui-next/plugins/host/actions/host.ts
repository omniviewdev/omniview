import { Events } from '@omniviewdev/runtime/runtime';
import { noAnswer } from '../../../../packages/omniviewdev-runtime/src/connection/silentSentence';
import {
  addressKey,
  exactBody,
  parseAppError,
  type ResourceRecord,
  type ResourceReference,
  type Value,
} from '@omniviewdev/runtime/ui/v2';
import {
  accessActions,
  Features,
  GetActions,
  GetHostActions,
} from '../../../../packages/omniviewdev-runtime/src/action/host';
import { observeEventsLink } from '../../../../packages/omniviewdev-runtime/src/eventsReconnect';
import type { SubjectV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { Location, TabId, TabsStore } from '../../../shell';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import type { PageContextSource } from '../context/context';
import type { PluginSource } from '../../loader/pluginSource';
import type { ExtensionActionProvider, ExtensionAuthority } from '../extensions/extensionAuthority';
import { sameLoad, type PluginEntry } from '../../loader/pluginStore';
import { instanceSubjectOf, typeSubjectOf } from './evidence';
import type { Runs } from './firstAnswer';
import { createActionRunner, type ActionRunner } from './run';
import { sameObject, sameReference } from './availability';
import { createActionStore, type ActionStore } from './store';
import { HOST_CATALOG_CHANGED, type ActionItemV1, type ActionTargetV1 } from './types';
import { addListener } from '../../../listen';

/**
 * What the page on screen published as action targets: the one projection of the foreground that a reader outside the action code may take. It carries the tab and the visit it is for, and no lease, runner, callback or target: `type` is a type subject and
 * `instance` a resource subject, each a bounded, deeply frozen copy made from own data (`evidence.ts`), with the display name of the record as its label and nothing else of it.
 */
export type ActionEvidence = {
  readonly tabId: TabId;
  readonly visit: number;
  readonly type?: SubjectV1;
  readonly instance?: SubjectV1;
};

export type ActionHost = {
  readonly store: ActionStore;
  readonly runner: ActionRunner;
  subscribe(listener: () => void): () => void;
  snapshot(): number;
  active(): readonly ActionItemV1[];
  /** Whether this exact foreground projection can still be invoked. */
  current(item: ActionItemV1): boolean;
  /**
   * The targets the page on screen published (`type`: the list's kind of resource, `instance`: the focused or pressed row, or the detail page's resource), projected as subjects, while the publication is for the live foreground and the page says its evidence is
   * current (as `active()` asks), and nothing else of the host. `undefined` for no page, a page that published none, a publication of a tab that is not on screen and a page whose evidence is stale. The same frozen object for as long as the foreground and
   * the targets are the same.
   */
  evidence(): ActionEvidence | undefined;
  /**
   * The record the page on screen published as its instance, verified now as an invocation of the page's own action is (the publication is the live foreground's, its evidence is current, and its list
   * filter or detail witness still holds the record), with `current()`, which repeats that check for the same publication and record. The one record a page's apply may name (`../pages/pageApply.ts`).
   */
  applyRecord(): AppliedRecord | undefined;
  /** A pin of the page on screen as it is now: true while the same tab, visit, plugin load and connection are on screen. It says nothing of the object. */
  pin(): () => boolean;
  /** Whether the person is where they are now: the same tab and place on screen. Unlike `pin`, it holds while the page there is not run, as one of a held connection, and again once they come back to it. */
  stays(): () => boolean;
  /** A page says an object it showed is not there (`true`: the object the page is of), or takes that back (`undefined`), under the slot that says it. */
  markGone(
    slot: Record<string, unknown>,
    tabId: TabId,
    what: ResourceReference | true | undefined,
  ): void;
  /** Whether the page of the tab on screen says the item's object is not there. */
  gone(item: ActionItemV1): boolean;
};

/**
 * The record of `ActionHost.applyRecord`: the tab and visit it is for, the record as a bounded, deeply frozen resource subject, and what has become of it. `current` follows the object: it holds while the page
 * stands where it stood (the tab, visit, plugin load and connection, covered or not) and shows no other object, whatever version of this one it reads. `replaced` says that another object of the same name
 * stands there. `baseAt` is the whole body of the record as it was published, where that was read at `revision`.
 */
export type AppliedRecord = {
  readonly tabId: TabId;
  readonly visit: number;
  readonly subject: Extract<SubjectV1, { readonly kind: 'resource' }>;
  readonly current: () => boolean;
  readonly replaced: () => boolean;
  readonly baseAt: (revision: string) => Value | undefined;
};

type Ready = Extract<PluginEntry, { phase: 'ready' }>;

export type ActionPagePlace = {
  readonly entry: Ready;
  readonly location: Location;
  readonly tabId: TabId;
  readonly connection: string;
};

export type ActionPageEvidence = {
  /** A type catalog can be kept warm even while its page cannot act. */
  readonly type?: ActionTargetV1 | undefined;
  readonly instance?: ActionTargetV1 | undefined;
  readonly instanceRevision?: string | undefined;
  /** Pure check used for discovery. */
  readonly current: () => boolean;
  /** Recheck the exact current data and filter immediately before invocation. */
  readonly verify?: ((reference: ResourceReference | undefined) => boolean) | undefined;
};

type PageScope = 'type' | 'instance';

export type PageActionBinding = {
  readonly target: ActionTargetV1;
  readonly revision: string;
  readonly capture: () => (() => boolean) | undefined;
};

export type WindowActionHost = {
  attach(): () => void;
  /** Whether the window has current connection authority, also for an off-page alert. */
  connectionReady(pluginID: string, connection: string): boolean;
  /** Stable identity of a live, foreground page visit. Reading it never acquires data. */
  visit(place: ActionPagePlace): Record<string, unknown> | undefined;
  binding(slot: Record<string, unknown>, scope: PageScope): PageActionBinding | undefined;
  publish(
    slot: Record<string, unknown>,
    place: ActionPagePlace,
    evidence: ActionPageEvidence,
  ): void;
  clear(slot: Record<string, unknown>): void;
} & ActionHost;

type HostDeps = {
  readonly plugins: PluginSource;
  /** Listened to for a change of the page on screen. What the page is, is read from `facts`. */
  readonly tabs: Pick<TabsStore, 'subscribe'>;
  /** The window's one answer for the page on screen (`../context/context.ts`): its tab, visit and place, and the connection its route proves against the loaded list (`connection.verified`). */
  readonly facts: PageContextSource['facts'];
  readonly connections?:
    | Pick<ConnectionsStore, 'getSnapshot' | 'subscribe' | 'changed'>
    | undefined;
  readonly contributors?:
    | Pick<ExtensionAuthority, 'actionProviders' | 'subscribeCatalogue'>
    | undefined;
  readonly load?: Parameters<typeof createActionStore>[0];
  readonly loadHost?: Parameters<typeof createActionStore>[2];
  /** The window's records of runs: a form whose write can be refused waits for them (`firstAnswer`). Absent: it closes when it is sent. */
  readonly runs?: Runs | undefined;
  /** Says of a run that its outcome is unknown, where its records cannot be read. */
  readonly unheard?: ((title: string) => void) | undefined;
  /** The window is one of the app's own (`createActionRunner`). */
  readonly native?: boolean | undefined;
};

type Lease = {
  readonly owner: Ready;
  readonly target: ActionTargetV1;
  readonly release: () => void;
};

type ContributorLease = {
  readonly provider: ExtensionActionProvider;
  readonly stop: () => void;
  release?: () => void;
};

type Foreground = {
  readonly tabId: TabId;
  readonly visit: number;
  readonly location: Location;
  readonly plugin: Lease;
  readonly connection: Lease | undefined;
};

type Publication = {
  readonly slot: Record<string, unknown>;
  readonly foreground: Foreground;
  readonly type: ActionTargetV1 | undefined;
  readonly instance: ActionTargetV1 | undefined;
  /** The instance as the host admitted it when it was published (`instanceSubjectOf`): a bounded, deeply frozen copy. The page's object is not read again for it. */
  readonly instanceSubject: SubjectV1 | undefined;
  readonly evidence: ActionPageEvidence;
  readonly wasCurrent: boolean;
  /** The last answer of `evidence.current` while the document showed. */
  stood: boolean;
};

type Projection = {
  readonly target: ActionTargetV1;
  readonly version: number;
  readonly evidence: number;
  readonly items: readonly ActionItemV1[];
};

const EMPTY: readonly ActionItemV1[] = Object.freeze([]);
const NOOP = () => undefined;

function sameCatalogOwner(now: PluginEntry | undefined, held: Ready): boolean {
  return sameLoad(now, held) && now?.resourceProvider === held.resourceProvider;
}

function sameTarget(a: ActionTargetV1 | undefined, b: ActionTargetV1 | undefined): boolean {
  if (a === b) {
    return true;
  }

  if (a === undefined || b === undefined) {
    return false;
  }

  if (a.pluginID !== b.pluginID || a.route.connection !== b.route.connection) {
    return false;
  }

  if ((a.reference ?? b.reference) !== undefined) {
    return a.reference === b.reference && a.record === b.record;
  }

  const left = a.typeTarget;
  const right = b.typeTarget;
  if (left === undefined || right === undefined) {
    return false;
  }

  return (
    left.provider === right.provider &&
    left.authority === right.authority &&
    left.type === right.type &&
    left.scope.length === right.scope.length &&
    left.scope.every((entry, i) => {
      const other = right.scope[i];
      return (
        entry.dimension === other.dimension &&
        (entry.match === 'any'
          ? other.match === 'any'
          : other.match === 'oneOf' &&
            entry.values.length === other.values.length &&
            entry.values.every((value, j) => value === other.values[j]))
      );
    })
  );
}

const connectionKey = (plugin: string, connection: string) => JSON.stringify([plugin, connection]);

/** Own action discovery, invocation and committed targets for exactly one window. */
export function createActionHost({
  plugins,
  tabs,
  facts,
  connections,
  contributors,
  load,
  loadHost,
  native,
  runs,
  unheard,
}: HostDeps): WindowActionHost {
  const loadCatalog: NonNullable<HostDeps['load']> =
    load ??
    (async (pluginID, route, type) => {
      // An explicit non-resource owner must never reach the native catalog endpoint, and nothing is read
      // of it: its catalog stays unread. No page entry is normal for a backend-only contributor.
      if (
        plugins.getSnapshot().find((entry) => entry.id === pluginID)?.resourceProvider === false
      ) {
        return undefined;
      }

      return (await GetActions(pluginID, route, type)) ?? [];
    });
  const pluginLeases = new Map<string, Lease>();
  const contributorLeases = new Map<string, ContributorLease>();
  /** What each contributor runs on the connection of the page on screen by a grant: it is told of that connection and no other. */
  const borrowedLeases = new Map<
    ContributorLease,
    { readonly on: Lease; readonly release: () => void }
  >();
  const connectionLeases = new Map<string, Lease>();
  const pageLeases = new Map<string, () => void>();
  const blocked = new Set<string>();
  /** The blocked connections whose server only stopped answering: what was read of their catalogs stays, for a menu to draw, and none of it runs. */
  const silent = new Set<string>();
  const listeners = new Set<() => void>();
  let attached = false;
  let retired = false;
  let eventsDown = false;
  let eventsEpoch = 0;
  let waitingForConnections = false;
  let version = 0;
  let depth = 0;
  let dirty = false;
  let foreground: Foreground | undefined;
  let publication: Publication | undefined;
  // What the page on screen published, kept while the document is hidden: macOS also hides the document of a window that is only covered, where the page is still what is open. It is evidence for the record and admits nothing: every way to act asks for a visible page.
  let covered: { readonly location: Location; readonly value: ActionEvidence } | undefined;
  let projectedEvidence:
    | {
        readonly foreground: Foreground;
        readonly type: ActionTargetV1 | undefined;
        readonly instance: ActionTargetV1 | undefined;
        readonly value: ActionEvidence | undefined;
      }
    | undefined;
  let typeEvidence = 0;
  let instanceEvidence = 0;
  let bindingRevision = 0;
  const bindings = new Map<
    PageScope,
    { readonly projection: Projection; readonly header: PageActionBinding }
  >();
  // The objects that pages say are not there, by the slot that says it.
  const absent = new Map<
    Record<string, unknown>,
    { readonly tabId: TabId; readonly what: ResourceReference | true }
  >();
  let projected: Array<Projection | undefined> = [];
  let items: readonly ActionItemV1[] | undefined = EMPTY;

  function subscribe(listener: () => void) {
    return addListener(listeners, listener);
  }

  function services() {
    // Feature discovery is advisory. When it fails, let the preview binding decide.
    const store = createActionStore(
      loadCatalog,
      async (pluginID) => {
        try {
          const { traits } = await Features(pluginID);
          return traits?.includes('actionPreview') ?? false;
        } catch {
          return undefined;
        }
      },
      loadHost ?? GetHostActions,
      async ({ pluginID, route, reference, typeTarget }, actions, signal) =>
        accessActions(
          pluginID,
          route.connection,
          {
            ...(reference === undefined ? undefined : { reference }),
            ...(typeTarget === undefined ? undefined : { typeTarget }),
            actions,
          },
          signal,
        ),
    );
    // The window forwards catalog changes and also withdraws visits without
    // dropping their plugin and connection catalogs.
    return {
      store,
      runner: createActionRunner({ ...store, subscribe }, movesOf, native, runs, unheard),
    };
  }

  /** The host marks a connection that moved with the id of its last move: another id than the one a form found, or a move that waits for a person, is another system. */
  function movesOf(pluginID: string, connection: string) {
    const listed = () =>
      connections
        ?.getSnapshot()
        .connections.find((one) => one.plugin === pluginID && one.key === connection);
    const found = listed()?.latest;
    return {
      moved: () => {
        const now = listed();
        return now !== undefined && (now.moved !== undefined || now.latest !== found);
      },
      watch: (notify: () => void) => connections?.subscribe(notify) ?? (() => undefined),
    };
  }

  let runtime = services();

  function changed() {
    if (depth > 0) {
      dirty = true;
      return;
    }

    const published = ++version;
    for (const listener of [...listeners]) {
      if (published !== version) {
        break;
      }

      if (listeners.has(listener)) {
        listener();
      }
    }
  }

  function update(apply: () => void) {
    depth++;
    try {
      apply();
    } finally {
      if (--depth === 0 && dirty) {
        dirty = false;
        changed();
      }
    }
  }

  function discardProjection(index: 2 | 3) {
    bindings.delete(index === 2 ? 'type' : 'instance');
    if (projected[index] === undefined) {
      return;
    }

    projected[index] = undefined;
    items = undefined;
  }

  function releasePage() {
    publication = undefined;
    typeEvidence++;
    instanceEvidence++;
    discardProjection(2);
    discardProjection(3);
    for (const release of pageLeases.values()) {
      release();
    }

    pageLeases.clear();
  }

  function readForeground() {
    return document.hidden ? undefined : readPlace();
  }

  /** The place on screen, whether the window is covered or not: macOS also hides the document of a window that is only covered. */
  function readPlace() {
    if (!attached || eventsDown) {
      return undefined;
    }

    // The page on screen and the connection it is read in are the window's, worked out once for each state of its stores: the plugin's entry is the one the lease holds (`sameCatalogOwner`: the same load of the same contribution), so the key it proves is
    // the one the lease's owner would. The leases, and whether they may be used, are this host's.
    const page = facts();
    if (page === undefined) {
      return undefined;
    }

    const { tabId, visit, location } = page.active;
    const plugin = pluginLeases.get(location.route.plugin);
    if (
      !plugin ||
      !sameCatalogOwner(
        plugins.getSnapshot().find((entry) => entry.id === plugin.owner.id),
        plugin.owner,
      )
    ) {
      return undefined;
    }

    // A silent connection is verified no more, and the page is still read in it: what was retained of it, and what it lent, stays.
    const { readIn } = page.connection;
    const kept =
      readIn !== undefined && silent.has(connectionKey(plugin.owner.id, readIn))
        ? readIn
        : undefined;
    const key = waitingForConnections ? undefined : (page.connection.verified ?? kept);
    const connection =
      key == null ? undefined : connectionLeases.get(connectionKey(plugin.owner.id, key));
    return foreground?.tabId === tabId &&
      foreground.visit === visit &&
      foreground.location === location &&
      foreground.plugin === plugin &&
      foreground.connection === connection
      ? foreground
      : { tabId, visit, location, plugin, connection };
  }

  /** Keeps what the page on screen last said in sight, as it goes out of it: what it publishes from then on was not seen. */
  function keepSeen() {
    // The page is not asked whether it is current: a page says it is not while the document is hidden.
    if (foreground !== undefined && publication?.foreground === foreground && publication.stood) {
      const value = valueOf(publication, foreground);
      covered = value === undefined ? covered : { location: foreground.location, value };
    }
  }

  function syncForeground() {
    // Out of sight is no change of place: what the page holds is kept, so that what runs on it goes on. `readForeground` offers nothing of it meanwhile.
    const next = readPlace();
    if (next === foreground) {
      return;
    }

    foreground = next;
    projected = [];
    items = EMPTY;
    releasePage();
    syncBorrowed();
    changed();
  }

  function syncBorrowed() {
    const on = foreground?.connection;
    for (const [contributor, lease] of borrowedLeases) {
      if (lease.on !== on || contributorLeases.get(contributor.provider.pluginID) !== contributor) {
        borrowedLeases.delete(contributor);
        lease.release();
      }
    }

    // A plugin with no resource provider has no connection to lend.
    if (on === undefined || on.owner.resourceProvider === false) {
      return;
    }

    for (const contributor of contributorLeases.values()) {
      const { pluginID } = contributor.provider;
      if (pluginID !== on.owner.id && !borrowedLeases.has(contributor)) {
        borrowedLeases.set(contributor, {
          on,
          release: runtime.store.retain({ pluginID, route: on.target.route, owner: on.owner.id }),
        });
      }
    }
  }

  /** What a publication says of its page, the same frozen object while it says the same. It does not ask whether the page is current. */
  function valueOf(page: Publication, live: Foreground): ActionEvidence | undefined {
    const held = projectedEvidence;
    if (held?.foreground === live && held.type === page.type && held.instance === page.instance) {
      return held.value;
    }

    const type = typeSubjectOf(page.type);
    const instance = page.instanceSubject;
    const value: ActionEvidence | undefined =
      type === undefined && instance === undefined
        ? undefined
        : Object.freeze({
            tabId: live.tabId,
            visit: live.visit,
            ...(type === undefined ? {} : { type }),
            ...(instance === undefined ? {} : { instance }),
          });
    projectedEvidence = { foreground: live, type: page.type, instance: page.instance, value };
    return value;
  }

  /** What the page on screen says now: its publication, while the document shows and the page says it is current. */
  function liveEvidence(): ActionEvidence | undefined {
    const page = publication;
    if (
      page === undefined ||
      foreground === undefined ||
      page.foreground !== foreground ||
      readForeground() !== foreground ||
      (page.type === undefined && page.instance === undefined)
    ) {
      return undefined;
    }

    page.stood = page.evidence.current();
    return page.stood ? valueOf(page, foreground) : undefined;
  }

  /** What was kept of the covered page, while that page is still the one on screen. */
  function coveredEvidence(): ActionEvidence | undefined {
    if (covered === undefined || !attached || eventsDown) {
      return undefined;
    }

    const active = facts()?.active;
    if (
      active?.tabId !== covered.value.tabId ||
      active.visit !== covered.value.visit ||
      active.location !== covered.location
    ) {
      covered = undefined;
    }

    return covered?.value;
  }

  function livePage(place: ActionPagePlace): Foreground | undefined {
    const current = foreground;
    if (
      current?.tabId !== place.tabId ||
      current.location !== place.location ||
      current.connection?.target.route.connection !== place.connection ||
      !sameCatalogOwner(current.plugin.owner, place.entry)
    ) {
      return undefined;
    }

    // A page out of sight is still the page of its visit, and goes on publishing what it shows.
    return readPlace() === current ? current : undefined;
  }

  function retain(owner: Ready, connection: string): Lease {
    const target = { pluginID: owner.id, route: { connection } };
    return { owner, target, release: runtime.store.retain(target) };
  }

  function retireConnection(key: string, lease: Lease) {
    connectionLeases.delete(key);
    if (foreground?.connection === lease) {
      syncForeground();
    }

    lease.release();
    runtime.store.invalidate(lease.owner.id, lease.target.route.connection);
    changed();
  }

  function syncCatalogs() {
    const owners = new Map<string, Ready>();
    if (!eventsDown) {
      for (const entry of plugins.getSnapshot()) {
        if (entry.phase === 'ready') {
          owners.set(entry.id, entry);
        }
      }
    }

    const wanted = new Map<string, { owner: Ready; connection: string }>();
    const known = connections?.getSnapshot();
    if (!eventsDown && !waitingForConnections && known?.loaded && !known.failed) {
      for (const { plugin, key, state, busy } of known.connections) {
        const owner = owners.get(plugin);
        const id = connectionKey(plugin, key);
        // It was silent until the window's list of connections says that it is back.
        if (state === 'connected' && !blocked.has(id)) {
          silent.delete(id);
        }

        // A silent one is wanted while the window has it, whatever it says of its state, and only what was retained of it.
        if (
          owner &&
          (silent.has(id)
            ? connectionLeases.has(id)
            : state === 'connected' && busy === undefined && !blocked.has(id))
        ) {
          wanted.set(id, { owner, connection: key });
        }
      }
    }

    for (const [key, lease] of connectionLeases) {
      if (!sameCatalogOwner(wanted.get(key)?.owner, lease.owner)) {
        retireConnection(key, lease);
      }
    }

    for (const [id, lease] of pluginLeases) {
      if (sameCatalogOwner(owners.get(id), lease.owner)) {
        continue;
      }

      pluginLeases.delete(id);
      syncForeground();
      lease.release();
      runtime.store.invalidate(id);
    }

    for (const [id, owner] of owners) {
      if (!pluginLeases.has(id)) {
        pluginLeases.set(id, retain(owner, ''));
      }
    }

    for (const [key, { owner, connection }] of wanted) {
      if (connectionLeases.has(key)) {
        continue;
      }

      connectionLeases.set(key, retain(owner, connection));
      changed();
    }

    syncForeground();
  }

  function retireContributor(lease: ContributorLease) {
    const { pluginID } = lease.provider;
    if (contributorLeases.get(pluginID) !== lease) {
      return;
    }

    contributorLeases.delete(pluginID);
    lease.stop();
    lease.release?.();
    syncBorrowed();
    if (attached) {
      runtime.store.invalidate(pluginID, '');
    }
  }

  // A backend-only contributor can offer actions without ever opening a page.
  function syncContributors() {
    if (contributors === undefined) {
      return;
    }

    const wanted = new Map<string, ExtensionActionProvider>();
    if (!eventsDown) {
      for (const provider of contributors.actionProviders()) {
        if (!provider.signal.aborted) {
          wanted.set(provider.pluginID, provider);
        }
      }
    }

    for (const lease of contributorLeases.values()) {
      const next = wanted.get(lease.provider.pluginID);
      if (next?.signal !== lease.provider.signal || next.generation !== lease.provider.generation) {
        retireContributor(lease);
      }
    }

    for (const provider of wanted.values()) {
      const { pluginID, signal } = provider;
      if (signal.aborted || contributorLeases.has(pluginID)) {
        continue;
      }

      const abort = () => {
        update(() => {
          retireContributor(lease);
        });
      };

      const lease: ContributorLease = {
        provider,
        stop: () => {
          signal.removeEventListener('abort', abort);
        },
      };
      contributorLeases.set(pluginID, lease);
      signal.addEventListener('abort', abort, { once: true });
      const release = runtime.store.retain({ pluginID, route: { connection: '' } });
      if (contributorLeases.get(pluginID) === lease) {
        lease.release = release;
      } else {
        release();
      }
    }

    syncBorrowed();
  }

  function syncPageLeases(type: ActionTargetV1 | undefined, instance: ActionTargetV1 | undefined) {
    const typeKey = type?.typeTarget?.type;
    const instanceKey = instance?.reference?.address.type;
    for (const [key, release] of pageLeases) {
      if (key !== typeKey && key !== instanceKey) {
        pageLeases.delete(key);
        release();
      }
    }

    if (typeKey !== undefined && type !== undefined && !pageLeases.has(typeKey)) {
      pageLeases.set(typeKey, runtime.store.retain(type));
    }

    if (instanceKey !== undefined && instance !== undefined && !pageLeases.has(instanceKey)) {
      pageLeases.set(instanceKey, runtime.store.retain(instance));
    }
  }

  let hosted:
    | {
        readonly foreground: readonly ActionItemV1[];
        readonly host: readonly ActionItemV1[];
        readonly items: readonly ActionItemV1[];
      }
    | undefined;

  /** What the foreground offers, and the host's own entries beside it. The entries are the host's: they are in the list on every page, and on none. */
  function active(): readonly ActionItemV1[] {
    const foregroundItems = pageItems();
    const host = runtime.store.hostItems();
    if (host.length === 0) {
      return foregroundItems;
    }

    if (hosted?.foreground !== foregroundItems || hosted.host !== host) {
      hosted = { foreground: foregroundItems, host, items: [...foregroundItems, ...host] };
    }

    return hosted.items;
  }

  function pageItems(): readonly ActionItemV1[] {
    const current = foreground;
    if (current === undefined || current !== readForeground()) {
      return EMPTY;
    }

    const page =
      publication?.foreground === current && publication.evidence.current()
        ? publication
        : undefined;
    const targets = [current.plugin.target, current.connection?.target, page?.type, page?.instance];
    const store = runtime.store;
    const revision = store.snapshot();
    const next = targets.map((target, index): Projection | undefined => {
      if (target === undefined) {
        return undefined;
      }

      const previous = projected[index];
      const evidence = index === 2 ? typeEvidence : index === 3 ? instanceEvidence : 0;
      if (
        previous?.target === target &&
        previous.evidence === evidence &&
        (previous.version === revision ||
          (previous.items.length > 0 && previous.items.every(store.current)))
      ) {
        return previous;
      }

      try {
        return { target, version: revision, evidence, items: store.items(target) };
      } catch {
        // A malformed contribution record is not eligible action evidence.
        return undefined;
      }
    });
    if (items === undefined || next.some((entry, i) => entry !== projected[i])) {
      projected = next;
      items = next.flatMap((entry) => entry?.items ?? EMPTY);
    }

    return items;
  }

  function verifyPage(
    page: Publication | undefined,
    reference: ResourceReference | undefined,
  ): boolean {
    if (page === undefined) {
      return false;
    }

    try {
      return (
        page.evidence.verify?.(reference) !== false &&
        publication === page &&
        readForeground() === page.foreground &&
        page.evidence.current()
      );
    } catch {
      return false;
    }
  }

  function pin() {
    const pinned = foreground;
    return () => pinned !== undefined && readForeground() === pinned;
  }

  function stays() {
    const at = facts()?.active;
    return () => {
      const now = facts()?.active;
      return at !== undefined && now?.tabId === at.tabId && now.location === at.location;
    };
  }

  function binding(slot: Record<string, unknown>, scope: PageScope): PageActionBinding | undefined {
    if (publication?.slot !== slot || foreground === undefined || readForeground() !== foreground) {
      return undefined;
    }

    active();
    const projection = projected[scope === 'type' ? 2 : 3];
    if (projection === undefined || projection.items.length === 0) {
      bindings.delete(scope);
      return undefined;
    }

    const before = bindings.get(scope);
    if (before?.projection === projection) {
      return before.header;
    }

    const reference = projection.items[0].ref.target.reference;
    const header: PageActionBinding = {
      target: projection.target,
      revision: String(++bindingRevision),
      // The press is verified against the version it was made on. What runs from it then holds to the place, and follows the object by itself.
      capture: () => {
        if (
          binding(slot, scope) !== header ||
          !verifyPage(publication, reference) ||
          binding(slot, scope) !== header
        ) {
          return undefined;
        }

        return pin();
      },
    };
    bindings.set(scope, { projection, header });
    return header;
  }

  return {
    get store() {
      return runtime.store;
    },
    get runner() {
      return runtime.runner;
    },
    snapshot: () => version,
    subscribe,
    active,
    current(item) {
      if (!runtime.store.current(item) || !active().includes(item)) {
        return false;
      }

      if ((item.ref.target.reference ?? item.ref.target.typeTarget) !== undefined) {
        return verifyPage(publication, item.ref.target.reference) && active().includes(item);
      }

      return true;
    },
    connectionReady(pluginID, connection) {
      if (!attached || eventsDown || waitingForConnections) {
        return false;
      }

      const key = connectionKey(pluginID, connection);
      const lease = connectionLeases.get(key);
      return (
        lease !== undefined &&
        !blocked.has(key) &&
        sameCatalogOwner(
          plugins.getSnapshot().find((entry) => entry.id === pluginID),
          lease.owner,
        )
      );
    },
    visit: livePage,
    pin,
    stays,
    markGone(slot, tabId, what) {
      if (what === undefined) {
        absent.delete(slot);
        return;
      }

      absent.set(slot, { tabId, what });
      changed();
    },
    gone(item) {
      const reference = item.ref.target.reference;
      if (reference === undefined || foreground === undefined) {
        return false;
      }

      for (const { tabId, what } of absent.values()) {
        if (tabId === foreground.tabId && (what === true || sameObject(what, reference))) {
          return true;
        }
      }

      return false;
    },
    evidence() {
      return liveEvidence() ?? coveredEvidence();
    },
    applyRecord() {
      const page = publication;
      const subject = page?.instanceSubject;
      const live = foreground;
      if (
        page === undefined ||
        subject?.kind !== 'resource' ||
        live === undefined ||
        page.foreground !== live ||
        !verifyPage(page, subject.reference)
      ) {
        return undefined;
      }

      // The record is the one admitted and verified at publication. What the object holds from then on is the host's to judge, at the person's answer: a later version of it,
      // a page that is reading it again and a covered window take nothing away.
      const stands = (): boolean => {
        const now = readPlace();
        return (
          now?.tabId === live.tabId &&
          now.visit === live.visit &&
          now.location === live.location &&
          now.plugin === live.plugin &&
          now.connection === live.connection
        );
      };

      /** The object that the page publishes now, where that is another than the admitted one. */
      const other = (): ResourceReference | undefined => {
        const shown = publication?.instanceSubject;
        return stands() &&
          shown?.kind === 'resource' &&
          !sameReference(shown.reference, subject.reference)
          ? shown.reference
          : undefined;
      };

      const { instance } = page;
      return Object.freeze({
        tabId: live.tabId,
        visit: live.visit,
        subject,
        baseAt: (revision: string) => {
          // A page that publishes the object of an action publishes the record it shows of it with it (`pages.ts`).
          const record = (instance as { readonly record?: ResourceRecord } | undefined)?.record;
          return record?.sourceRevision === revision && record.coverage.kind === 'complete'
            ? exactBody(record)
            : undefined;
        },
        current: () => stands() && other() === undefined,
        replaced: () => {
          const shown = other();
          return (
            shown !== undefined &&
            addressKey(shown.address) === addressKey(subject.reference.address)
          );
        },
      });
    },
    binding,
    publish(slot, place, evidence) {
      const visit = livePage(place);
      if (visit === undefined) {
        return;
      }

      update(() => {
        // The page says again what it is, in sight: what was kept of it is over.
        if (!document.hidden) {
          covered = undefined;
        }

        const previous = publication?.slot === slot ? publication : undefined;
        if (!previous) {
          releasePage();
        }

        const exact = (target: ActionTargetV1 | undefined) =>
          target?.pluginID === place.entry.id && target.route.connection === place.connection
            ? target
            : undefined;
        const nextType = exact(evidence.type);
        const nextInstance = exact(evidence.instance);
        const wasCurrent = evidence.current();
        const type = sameTarget(previous?.type, nextType) ? previous?.type : nextType;
        const instance =
          previous?.evidence.instanceRevision === evidence.instanceRevision &&
          sameTarget(previous?.instance, nextInstance)
            ? previous?.instance
            : nextInstance;
        // The instance is admitted once, here: what the host later shows, runs or applies on is this copy, whatever the page does to its object afterwards.
        const instanceSubject =
          instance === previous?.instance ? previous?.instanceSubject : instanceSubjectOf(instance);
        publication = {
          slot,
          foreground: visit,
          type,
          instance,
          instanceSubject,
          evidence,
          wasCurrent,
          stood: wasCurrent,
        };
        const changedReadiness = wasCurrent !== previous?.wasCurrent;
        const changedType = changedReadiness || type !== previous?.type;
        const changedInstance =
          changedReadiness ||
          instance !== previous?.instance ||
          evidence.instanceRevision !== previous?.evidence.instanceRevision;
        if (changedType) {
          typeEvidence++;
          discardProjection(2);
        }

        if (changedInstance) {
          instanceEvidence++;
          discardProjection(3);
        }

        syncPageLeases(type, instance);
        if (changedType || changedInstance) {
          changed();
        }
      });
    },
    clear(slot) {
      if (publication?.slot !== slot) {
        return;
      }

      update(() => {
        releasePage();
        changed();
      });
    },
    attach() {
      if (attached) {
        return NOOP;
      }

      if (retired) {
        runtime = services();
      }

      attached = true;
      const lifecycle = runtime;
      const catalogsChanged = () => {
        update(syncCatalogs);
      };

      const placeChanged = () => {
        // A read of the host's list that failed is owed again, and a person who goes to another page is a signal that needs no timer.
        lifecycle.store.retryHost();
        update(syncForeground);
      };

      const stops = [
        lifecycle.store.subscribe(changed),
        tabs.subscribe(placeChanged),
        plugins.subscribe(catalogsChanged),
        connections?.subscribe(catalogsChanged),
        contributors?.subscribeCatalogue(() => {
          update(syncContributors);
        }),
      ];
      stops.push(
        Events.On('action/catalog-reset', ({ data, sender }) => {
          if ((sender ?? '') === '' && typeof data === 'string') {
            lifecycle.store.refreshAfterReset(data);
          }
        }),
      );
      // The event carries no data: the store reads the host's list again. It is listened to before the first read, so a change in between is not lost.
      stops.push(
        Events.On(HOST_CATALOG_CHANGED, ({ sender }) => {
          if ((sender ?? '') === '') {
            lifecycle.store.readHost();
          }
        }),
      );
      lifecycle.store.readHost();
      const retryCatalogs = () => {
        lifecycle.store.retryFailedDiscovery();
      };

      // Those who held off while the window was out of sight are told when it shows.
      const sightChanged = () => {
        if (document.hidden) {
          keepSeen();
        }

        placeChanged();
        changed();
      };

      document.addEventListener('visibilitychange', sightChanged);
      window.addEventListener('focus', retryCatalogs);
      window.addEventListener('online', retryCatalogs);
      stops.push(() => {
        document.removeEventListener('visibilitychange', sightChanged);
        window.removeEventListener('focus', retryCatalogs);
        window.removeEventListener('online', retryCatalogs);
      });
      if (connections !== undefined) {
        stops.push(
          Events.On('connection/status', ({ data, sender }) => {
            if (
              (sender ?? '') !== '' ||
              typeof data?.pluginID !== 'string' ||
              typeof data.connectionID !== 'string' ||
              typeof data.status !== 'string'
            ) {
              return;
            }

            const key = connectionKey(data.pluginID, data.connectionID);
            // Said only of a connection that had started: its server stopped answering, which is no end of it.
            const wentSilent =
              data.status === 'FAILED' &&
              data.since != null &&
              data.error != null &&
              noAnswer(parseAppError(data.error).code);
            const answersAgain = data.status === 'CONNECTED' && silent.has(key);
            update(() => {
              if (data.status === 'CONNECTED') {
                blocked.delete(key);
              } else {
                blocked.add(key);
                if (wentSilent) {
                  silent.add(key);
                } else {
                  silent.delete(key);
                }
              }

              // Neither going silent nor answering again after it retires what was offered: an open menu keeps its items.
              const lease = connectionLeases.get(key);
              if (lease && !wentSilent && !answersAgain) {
                retireConnection(key, lease);
              }

              syncCatalogs();
              if (answersAgain) {
                runtime?.store.reread(data.pluginID, data.connectionID);
              }

              if (wentSilent || answersAgain) {
                changed();
              }
            });
          }),
        );
      }

      stops.push(
        observeEventsLink((link) => {
          if (!attached || runtime !== lifecycle || (link === 'down') === eventsDown) {
            return;
          }

          eventsDown = link === 'down';
          const epoch = ++eventsEpoch;
          waitingForConnections = connections !== undefined;
          if (!eventsDown) {
            // An event told while the connection was down is not replayed: the list is read again, as the connections' states are.
            lifecycle.store.readHost();
            blocked.clear();
            silent.clear();
            void connections?.changed().then(() => {
              if (attached && runtime === lifecycle && eventsEpoch === epoch) {
                waitingForConnections = false;
                catalogsChanged();
              }
            });
          }

          update(() => {
            syncCatalogs();
            syncContributors();
          });
        }),
      );
      update(() => {
        syncCatalogs();
        syncContributors();
        if (retired) {
          changed();
        }
      });
      return () => {
        if (!attached || runtime !== lifecycle) {
          return;
        }

        attached = false;
        retired = true;
        for (const stop of stops) {
          stop?.();
        }

        update(() => {
          syncForeground();
          pluginLeases.clear();
          connectionLeases.clear();
          for (const lease of contributorLeases.values()) {
            retireContributor(lease);
          }

          blocked.clear();
          eventsDown = false;
          waitingForConnections = false;
          lifecycle.runner.dispose();
          lifecycle.store.dispose();
          changed();
        });
      };
    },
  };
}
