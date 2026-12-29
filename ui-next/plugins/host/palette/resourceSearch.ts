import {
  scoreExactTextMatch,
  TEXT_MATCH_MAX_WORDS,
  TEXT_MATCH_PHRASE_BONUS,
} from '@omniviewdev/kit';
import { addressOfKey } from '@omniviewdev/runtime/api';
import { MAX_PARAM, MAX_PARAMS } from '@omniviewdev/runtime/internal/extensions-v2';
import { resourceVisualKey, typeVisualKey, type ScopeEntry } from '@omniviewdev/runtime/ui/v2';
import { Call, Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import type { CancellablePromise } from '@wailsio/runtime';
import type {
  PaletteCandidate,
  PaletteScope,
  PaletteSeam,
  PaletteSource,
  PaletteStore,
  Route,
  TabsStore,
} from '../../../shell';
import { navigationOrigin, sameRoute, staleOrigin } from '../../../shell/core/tabs';
import { fitsUtf8, isPlainObject } from '../../../shell/core/tabs/json';
import { LIMITS, type PaletteState } from '../../../shell/core/palette/types';
import type {
  ContributionV1,
  PageV1,
  PaletteResourceAddressV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { isVisualKey } from '../../../../packages/omniviewdev-runtime/src/ui/contract/visualRef';
import { askedPage, askedParams, objectOf } from '../context/contributions';
import { type PluginSource } from '../../loader/pluginSource';
import { HOST_PLUGIN } from '../../../shell/hostPages';
import { sameLoad, type PluginEntry } from '../../loader/pluginStore';
import { claimsDetail } from '../../../shell/plugins-page/claims';
import { schemaObjectTarget } from '../schemaPages/routes';
import type { AskDiscard } from '../window/useViewNavigation';

const OBSERVED_UNAVAILABLE = 'This observed resource is no longer available.';
const DETAIL_UNAVAILABLE = 'No detail page is available for this resource.';
const SOURCE = 'host:resources';
const SERVICE =
  'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ObservedResourceSearch';
const INVENTORY_CHANGED = 'resource/estate-inventory/changed';
const SEARCH_FAILED = 'Observed resources could not be searched.';
const MAX_KIND_HINTS = 64;
const MAX_HINT_KEY_BYTES = 1024;

type KindPriorities = Readonly<Record<string, 'low' | 'high'>>;
type ObservedKindHints = Readonly<Record<string, { readonly priorities: KindPriorities }>>;

export type ObservedRankingContext = {
  readonly pluginID: string;
  readonly connectionID: string;
  readonly activeTypeVisualKey?: string | undefined;
  readonly scopeDimension?: string | undefined;
  readonly scopeValue?: string | undefined;
};

export type ObservedRankingContextSource = {
  readonly read: () => ObservedRankingContext | undefined;
  readonly kindHints: (plugin: string) => ObservedKindHints | undefined;
  readonly subscribe: (listener: () => void) => () => void;
};

export type ObservedSearchScope = {
  readonly pluginID?: string | undefined;
  readonly connectionID?: string | undefined;
  readonly resourceKey?: string | undefined;
  readonly id?: string | undefined;
  readonly rankingContext?: ObservedRankingContext | undefined;
  readonly kindHints?: ObservedKindHints | undefined;
};

type ObservedRanking = Pick<ObservedSearchScope, 'rankingContext' | 'kindHints'>;

export type ObservedResourceTransport = {
  readonly search: (
    query: string,
    limit: number,
    scope: ObservedSearchScope,
    signal: AbortSignal,
  ) => Promise<unknown>;
  readonly resolve: (handle: string, signal: AbortSignal) => Promise<unknown>;
  /**
   * Calls `listener` when the host says that the index `search` reads changed, and when the events connection comes back, since what the host said while it was down is lost. The host's event carries nothing and comes at most once in
   * 250 ms. Answers the function that stops listening.
   */
  readonly changed: (listener: () => void) => () => void;
};

function isTypeHint(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    value.startsWith('type:') &&
    fitsUtf8(value, MAX_HINT_KEY_BYTES) &&
    isVisualKey(value)
  );
}

/** Only read a page's explicit native type, not a page key, row, or display label. */
export function activeResourceTypeOf(page: PageV1): string | undefined {
  const type: unknown =
    page.kind === 'list' || page.kind === 'filter-list'
      ? page.resourceType
      : objectOf(page)?.tile.type;

  return isTypeHint(type) ? type : undefined;
}

function prioritiesOf(value: unknown): KindPriorities | undefined {
  if (!isPlainObject(value)) {
    return undefined;
  }

  let count = 0;
  let priorities: Record<string, 'low' | 'high'> | undefined;
  for (const key in value) {
    if (!Object.hasOwn(value, key)) {
      continue;
    }

    count += 1;
    if (count > MAX_KIND_HINTS) {
      return undefined;
    }

    const band = value[key];
    if ((band === 'low' || band === 'high') && isTypeHint(key)) {
      (priorities ??= {})[key] = band;
    }
  }

  return priorities;
}

/** Read each contribution's static priorities once per owner, independently of rail metadata. */
export function createObservedKindHints(
  ownerOf: (plugin: string) => PluginEntry | undefined,
): ObservedRankingContextSource['kindHints'] {
  const cache = new WeakMap<ContributionV1, Map<string, ObservedKindHints | null>>();
  return (plugin) => {
    const owner = ownerOf(plugin);
    if (owner?.phase !== 'ready') {
      return undefined;
    }

    const { contribution, id } = owner;
    let byID = cache.get(contribution);
    if (byID === undefined) {
      byID = new Map();
      cache.set(contribution, byID);
    }

    const cached = byID.get(id);
    if (cached !== undefined) {
      return cached ?? undefined;
    }

    const priorities = fitsUtf8(id, MAX_HINT_KEY_BYTES)
      ? prioritiesOf(contribution.palette?.resourcePriorities)
      : undefined;
    const hints = priorities === undefined ? null : { [id]: { priorities } };
    byID.set(id, hints);
    return hints ?? undefined;
  };
}

function rankingFor(source: ObservedRankingContextSource, plugin: string | null): ObservedRanking {
  const active = source.read();
  const rankingContext = plugin === null || active?.pluginID === plugin ? active : undefined;
  const owner = plugin ?? rankingContext?.pluginID;
  return { rankingContext, kindHints: owner === undefined ? undefined : source.kindHints(owner) };
}

async function receive(
  method: string,
  signal: AbortSignal,
  ...args: readonly unknown[]
): Promise<unknown> {
  signal.throwIfAborted();
  const call: CancellablePromise<unknown> = Call.ByName(method, ...args);
  const cancel = () => {
    void call.cancel().catch(() => undefined);
  };

  signal.addEventListener('abort', cancel, { once: true });
  try {
    return await call;
  } finally {
    signal.removeEventListener('abort', cancel);
  }
}

/** These locators, calls and this event belong to this window, not to plugin providers. */
export const observedResourceTransport: ObservedResourceTransport = {
  search: async (query, limit, scope, signal) =>
    receive(`${SERVICE}.SearchObservedResources`, signal, query, limit, scope),
  resolve: async (handle, signal) => receive(`${SERVICE}.ResolveObservedResource`, signal, handle),
  changed: (listener) => {
    const stops = [
      // Only what the host emitted is heard: Wails names the window that emitted an event (`sender`), and it is empty when the host did.
      Events.On(INVENTORY_CHANGED, ({ sender }) => {
        if (sender === undefined || sender === '') {
          listener();
        }
      }),
      onEventsReconnect(listener),
    ];
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  },
};

const ATTACH_INVENTORY =
  'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.EstateInventoryBinding.AttachEstateInventory';
const ATTACH_RETRY_MS = 500;
const ATTACH_MAX_RETRY_MS = 5_000;

/** Attach beside first paint, not on search. A socket made before we subscribed may still be opening. */
export function startEstateInventory(): () => void {
  let cancelAttempt: (() => void) | undefined;
  let stopped = false;

  const attach = () => {
    // Reconnect dispatch may already have captured this callback when cleanup runs.
    if (stopped) {
      return;
    }

    cancelAttempt?.();
    const controller = new AbortController();
    const { signal } = controller;
    let timer: number | undefined;
    let delay = ATTACH_RETRY_MS;
    cancelAttempt = () => {
      if (timer !== undefined) {
        window.clearTimeout(timer);
        timer = undefined;
      }

      controller.abort();
    };

    const attempt = () => {
      timer = undefined;
      void receive(ATTACH_INVENTORY, signal).then(
        (retry) => {
          if (retry === true && !signal.aborted) {
            timer = window.setTimeout(attempt, delay);
            delay = Math.min(delay * 2, ATTACH_MAX_RETRY_MS);
          }
        },
        () => undefined,
      );
    };

    attempt();
  };

  const stop = onEventsReconnect(attach);
  attach();
  return () => {
    stopped = true;
    stop();
    cancelAttempt?.();
  };
}

type Hit = {
  readonly handle: string;
  readonly pluginID: string;
  readonly connectionID: string;
  readonly resourceKey: string;
  readonly kindLabel: string | undefined;
  readonly name: string;
  readonly scopeValue: string;
  readonly addressKey: string;
  readonly tier: string | undefined;
};

const shownText = (value: unknown): value is string =>
  typeof value === 'string' && value.trim() !== '';

function readHit(value: unknown): Hit | undefined {
  if (!isPlainObject(value)) {
    return undefined;
  }

  const {
    handle,
    pluginID,
    connectionID,
    id,
    resourceKey,
    kindLabel,
    name,
    scopeValue,
    addressKey,
    tier,
  } = value;
  return shownText(handle) &&
    shownText(pluginID) &&
    shownText(connectionID) &&
    shownText(id) &&
    shownText(resourceKey) &&
    shownText(name) &&
    typeof scopeValue === 'string' &&
    shownText(addressKey)
    ? {
        handle,
        pluginID,
        connectionID,
        resourceKey,
        kindLabel: shownText(kindLabel) ? kindLabel : undefined,
        name,
        scopeValue,
        addressKey,
        tier: typeof tier === 'string' ? tier : undefined,
      }
    : undefined;
}

/** A resource a palette row stands for, as the host has verified it: the page that shows it is found from this and from the contributions the window has admitted. */
export type ObservedTarget = {
  readonly plugin: string;
  readonly connection: string;
  readonly address: PaletteResourceAddressV1;
  readonly addressKey: string;
  /** Absent for a type that states none: the target is then what is at the address. */
  readonly incarnation: string | undefined;
};

function isScopeEntry(value: unknown): value is ScopeEntry {
  // A dimension's value may be empty, and identifies the object as any other does.
  return isPlainObject(value) && shownText(value.dimension) && typeof value.value === 'string';
}

/** The host verifies the handle with an authorized Get of the exact reference: its address, and its incarnation when it states one. */
async function resolveObserved(
  transport: ObservedResourceTransport,
  handle: string,
  signal: AbortSignal,
): Promise<ObservedTarget | undefined> {
  let value: unknown;
  try {
    value = await transport.resolve(handle, signal);
  } catch {
    return undefined;
  }

  if (
    signal.aborted ||
    !isPlainObject(value) ||
    value.handle !== handle ||
    !isPlainObject(value.reference) ||
    !isPlainObject(value.route)
  ) {
    return undefined;
  }

  const { pluginID, addressKey } = value;
  const { connection } = value.route;
  const { address, incarnation } = value.reference;
  if (
    !shownText(pluginID) ||
    !shownText(connection) ||
    connection !== value.connectionID ||
    !isPlainObject(address) ||
    !shownText(addressKey) ||
    (incarnation !== undefined && !shownText(incarnation))
  ) {
    return undefined;
  }

  const { provider, type, id, scope } = address;
  if (
    !shownText(provider) ||
    !shownText(type) ||
    type !== value.resourceKey ||
    !shownText(id) ||
    id !== value.id ||
    !Array.isArray(scope) ||
    !scope.every(isScopeEntry)
  ) {
    return undefined;
  }

  return {
    plugin: pluginID,
    connection,
    addressKey,
    incarnation,
    address: Object.freeze({
      provider,
      type,
      id,
      scope: Object.freeze(
        scope.map(({ dimension, value }) => Object.freeze({ dimension, value })),
      ),
    }),
  };
}

/**
 * The host's page of an object whose plugin maps its address to none, in the connection it is in: only for a type that no detail page of the plugin claims, and only when the address fits in a route. It is the host's page in the owner's route
 * space, so what it can show is what a read of that plugin's own connection can.
 */
function schemaRoute(
  owner: PluginEntry & { readonly phase: 'ready' },
  connection: string,
  address: PaletteResourceAddressV1,
): Route | undefined {
  if (
    address.type === '' ||
    address.id === '' ||
    claimsDetail(owner.contribution.pages, typeVisualKey(address.provider, address.type))
  ) {
    return undefined;
  }

  const target = schemaObjectTarget(address);
  if (target === undefined) {
    return undefined;
  }

  const { page, params = {} } = target;
  const entries = Object.entries(params);
  if (
    entries.length > MAX_PARAMS ||
    entries.some(([name, value]) => name.length > MAX_PARAM || value.length > MAX_PARAM)
  ) {
    return undefined;
  }

  const asked = askedParams(
    { plugin: owner.id, contribution: page, params: { connection } },
    params,
  );
  return 'problem' in asked ? undefined : asked.route;
}

/**
 * Only the verified owner may map the address; the host binds the page to the verified connection. An address that the owner maps to nothing goes to the host's page of the object, if its type is unclaimed; a mapping that answers something that is
 * not a page of an object, or throws, opens nothing.
 */
export function detailRoute(
  plugins: PluginSource,
  owner: PluginEntry | undefined,
  { connection, address }: Pick<ObservedTarget, 'connection' | 'address'>,
): Route | undefined {
  if (
    owner?.phase !== 'ready' ||
    !sameLoad(
      plugins.getSnapshot().find((entry) => entry.id === owner.id),
      owner,
    )
  ) {
    return undefined;
  }

  const { pages, palette } = owner.contribution;
  try {
    // Plugin data, read as such: the mapping answers a page of this plugin, and anything else (a target that names a resource, a page and more) is refused below.
    const target: unknown = palette?.resourceTarget?.(address);
    if (target === undefined) {
      return sameLoad(
        plugins.getSnapshot().find((entry) => entry.id === owner.id),
        owner,
      )
        ? schemaRoute(owner, connection, address)
        : undefined;
    }

    if (
      !isPlainObject(target) ||
      Object.keys(target).some((name) => name !== 'page' && name !== 'params') ||
      (target.params !== undefined && !isPlainObject(target.params))
    ) {
      return undefined;
    }

    const asked = askedPage(pages, owner.id, connection, target);
    if ('problem' in asked) {
      return undefined;
    }

    const page = pages[asked.route.contribution];
    const detail =
      page?.kind === 'detail' || (page?.kind === 'custom' && page.scope === 'connection');
    // A contributed mapper may synchronously cause a lifecycle change.
    return detail &&
      sameLoad(
        plugins.getSnapshot().find((entry) => entry.id === owner.id),
        owner,
      )
      ? asked.route
      : undefined;
  } catch {
    return undefined;
  }
}

// Strong name matches beat generic title prefixes (528), but not a whole title (600).
// A typo beats loose title matches, not a literal substring. The index owns order within Resources.
const RANK = {
  exact: scoreExactTextMatch(1),
  prefix: 576,
  phrase: 552,
  tokens: 540,
  substring: 348,
  typo: 324,
  context: 0,
} as const;
/** The kind filters that list resources: All and Go to. */
export const eligibleKind = (kind: PaletteScope['kind']): boolean =>
  kind === 'all' || kind === 'goto';

export function observedResourceSource(
  transport: ObservedResourceTransport,
  context: ObservedRankingContextSource,
  connectionName?: (plugin: string, id: string) => string | undefined,
): PaletteSource {
  return {
    id: SOURCE,
    plugin: HOST_PLUGIN,
    pluginName: 'Omniview',
    title: 'Resources',
    section: { id: 'resources', title: 'Resources' },
    local: true,
    supports: (scope, query) => eligibleKind(scope.kind) && query !== '',
    search: async (query, scope, signal) => {
      const connectionID = scope.scope?.kind === 'scope' ? scope.scope.id : undefined;
      const resourceKey = scope.chips.find((chip) => chip.kind === 'type')?.id;
      const id = scope.chips.find((chip) => chip.kind === 'resource')?.id;
      let answer: unknown;
      try {
        const { rankingContext, kindHints } = rankingFor(context, scope.plugin);
        answer = await transport.search(
          query,
          LIMITS.rowsPerProvider,
          {
            ...(scope.plugin === null ? {} : { pluginID: scope.plugin }),
            ...(connectionID === undefined ? {} : { connectionID }),
            ...(resourceKey === undefined ? {} : { resourceKey }),
            ...(id === undefined ? {} : { id }),
            ...(rankingContext === undefined ? {} : { rankingContext }),
            ...(kindHints === undefined ? {} : { kindHints }),
          },
          signal,
        );
      } catch {
        signal.throwIfAborted();
        throw new Error(SEARCH_FAILED);
      }

      signal.throwIfAborted();
      if (
        !isPlainObject(answer) ||
        !Array.isArray(answer.hits) ||
        typeof answer.nameWordCount !== 'number' ||
        !Number.isSafeInteger(answer.nameWordCount) ||
        answer.nameWordCount < 0
      ) {
        throw new Error(SEARCH_FAILED);
      }

      const rows: PaletteCandidate[] = [];
      const terms = Math.min(answer.nameWordCount, TEXT_MATCH_MAX_WORDS);
      const hits: readonly unknown[] = answer.hits;
      for (
        let index = 0, end = Math.min(hits.length, LIMITS.rowsPerProvider);
        index < end;
        index += 1
      ) {
        const hit = readHit(hits[index]);
        if (hit?.tier === undefined || !Object.hasOwn(RANK, hit.tier)) {
          continue;
        }

        const perTerm = RANK[hit.tier as keyof typeof RANK];
        const rank =
          perTerm * terms + (terms > 1 && perTerm >= RANK.tokens ? TEXT_MATCH_PHRASE_BONUS : 0);
        const address = addressOfKey(hit.addressKey);
        rows.push({
          id: hit.handle,
          kind: 'resource',
          title: hit.name,
          openRef: hit.handle,
          rank,
          resourceContext: {
            kindLabel: hit.kindLabel ?? hit.resourceKey,
            kindVisual:
              address === undefined ? undefined : typeVisualKey(address.provider, address.type),
            scope: hit.scopeValue,
            connection:
              connectionID === undefined
                ? (connectionName?.(hit.pluginID, hit.connectionID) ?? hit.connectionID)
                : '',
          },
          icon: 'box',
          subject: { visual: resourceVisualKey(hit.addressKey), fallback: 'box' },
        });
      }

      return rows;
    },
  };
}

/** Keep one trailing change while a batch is pending or Sources hides the results. A new search reads the current index itself. */
export function refreshObservedResources(
  store: PaletteStore,
  context: ObservedRankingContextSource,
  transport: Pick<ObservedResourceTransport, 'changed'>,
): () => void {
  const tracksResources = (state: PaletteState): boolean =>
    state.open && !state.composing && eligibleKind(state.kind) && state.query.trim() !== '';
  let rankedIn: ObservedRanking | undefined;
  let listening: (() => void) | undefined;
  let stale = false;

  const flush = (state: PaletteState): void => {
    if (stale && state.view === 'results' && !state.searching) {
      // A refresh publishes a new snapshot synchronously.
      stale = false;
      store.refreshSource(SOURCE);
    }
  };

  const follow = (state: PaletteState): void => {
    stale = false;
    if (!tracksResources(state)) {
      listening?.();
      listening = undefined;
      return;
    }

    rankedIn = rankingFor(context, state.chips[0]?.plugin ?? null);
    listening ??= transport.changed(() => {
      if (listening !== undefined) {
        stale = true;
        flush(store.getSnapshot());
      }
    });
  };

  let current = store.getSnapshot();
  const stop = store.subscribe(() => {
    const before = current;
    current = store.getSnapshot();
    if (
      current.query !== before.query ||
      current.open !== before.open ||
      current.composing !== before.composing ||
      current.kind !== before.kind ||
      current.chips !== before.chips
    ) {
      follow(current);
    } else {
      flush(current);
    }
  });
  const stopContext = context.subscribe(() => {
    const state = store.getSnapshot();
    if (!tracksResources(state)) {
      return;
    }

    const next = rankingFor(context, state.chips[0]?.plugin ?? null);
    const before = rankedIn?.rankingContext;
    const after = next.rankingContext;
    if (
      next.kindHints !== rankedIn?.kindHints ||
      after?.activeTypeVisualKey !== before?.activeTypeVisualKey ||
      after?.pluginID !== before?.pluginID ||
      after?.connectionID !== before?.connectionID ||
      after?.scopeDimension !== before?.scopeDimension ||
      after?.scopeValue !== before?.scopeValue
    ) {
      rankedIn = next;
      stale = false;
      store.refreshSource(SOURCE, true);
    }
  });
  follow(current);
  return () => {
    stop();
    stopContext();
    listening?.();
    listening = undefined;
  };
}

/** What a row's `openRef` names, found again just before it opens: `undefined` when it names nothing the window may open. */
export type ResolveTarget = (
  ref: string,
  signal: AbortSignal,
) => Promise<ObservedTarget | undefined>;

export function openObservedResource(
  transport: ObservedResourceTransport,
  plugins: PluginSource,
  tabs: TabsStore,
  ask: AskDiscard,
  refused: (message: string) => void,
): NonNullable<PaletteSeam['openDeferred']> {
  return openResolvedResource(resolveObserved.bind(null, transport), plugins, tabs, ask, refused);
}

/** Opens the page that shows what `resolve` finds for a row's `openRef`, through the tab model with the row's own modifiers. The unsaved-changes question is asked as any open asks it, and the target is resolved again before the confirmed open. */
export function openResolvedResource(
  resolve: ResolveTarget,
  plugins: PluginSource,
  tabs: TabsStore,
  ask: AskDiscard,
  refused: (message: string) => void,
): NonNullable<PaletteSeam['openDeferred']> {
  return async (handle, options, signal) => {
    const origin = navigationOrigin(tabs.getSnapshot());
    const startedWith = plugins.getSnapshot();
    const target = await resolve(handle, signal);
    if (target === undefined) {
      return undefined;
    }

    return () => {
      if (staleOrigin(tabs.getSnapshot(), origin)) {
        return undefined;
      }

      const owner = startedWith.find((entry) => entry.id === target.plugin);
      const route = detailRoute(plugins, owner, target);
      if (route === undefined) {
        return { status: 'refused', reason: 'unavailable', message: DETAIL_UNAVAILABLE };
      }

      const destination = { route };
      const result = tabs.open(destination, { ...options, origin });
      if (result.status === 'confirm') {
        ask(result, () => {
          const before = tabs.getSnapshot();
          const reopen = async (): Promise<void> => {
            const resolved = await resolve(handle, new AbortController().signal);
            const now = tabs.getSnapshot();
            // The draft may change again while the confirmed selection is being reverified.
            const changed = result.tabs.some(
              (id) =>
                now.tabs[id]?.flags !== before.tabs[id]?.flags ||
                now.tabs[id]?.location !== before.tabs[id]?.location,
            );
            if (
              resolved?.plugin !== target.plugin ||
              resolved.addressKey !== target.addressKey ||
              resolved.incarnation !== target.incarnation ||
              staleOrigin(now, origin) ||
              changed
            ) {
              refused(OBSERVED_UNAVAILABLE);
              return;
            }

            const next = detailRoute(plugins, owner, resolved);
            if (next === undefined || !sameRoute(route, next)) {
              refused(DETAIL_UNAVAILABLE);
              return;
            }

            const opened = tabs.open(destination, { ...options, origin, confirmed: true });
            if (opened.status === 'refused') {
              refused(opened.message);
            }
          };

          void reopen();
        });
      }

      return result;
    };
  };
}
