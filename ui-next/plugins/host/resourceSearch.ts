import { scoreExactTextMatch, TEXT_MATCH_MAX_WORDS, TEXT_MATCH_PHRASE_BONUS } from '@omniviewdev/kit';
import { resourceVisualKey, typeVisualKey, type ScopeEntry } from '@omniviewdev/runtime/ui/v1';
import { Call } from '@omniviewdev/runtime/runtime';
import type { CancellablePromise } from '@wailsio/runtime';
import type { PaletteCandidate, PaletteScope, PaletteSeam, PaletteSource, PaletteStore, Route, TabsStore } from '../../shell';
import { navigationOrigin, sameRoute, staleOrigin } from '../../shell/core/tabs';
import { isPlainObject } from '../../shell/core/tabs/json';
import { LIMITS, type PaletteState } from '../../shell/core/palette/types';
import type { DetailPageV1 } from '../contract/v1';
import type { PluginSource } from './contributions';
import { HOST_PLUGIN } from './hostPages';
import type { AskDiscard } from './useViewNavigation';

const OBSERVED_UNAVAILABLE = 'This observed resource is no longer available.';
const DETAIL_UNAVAILABLE = 'No detail page is available for this resource.';
const REFRESH_MS = 1_000;
const SOURCE = 'host:resources';
const SERVICE = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ObservedResourceSearch';
const SEARCH_FAILED = 'Observed resources could not be searched.';

export type ObservedRankingContext = {
  readonly pluginID: string;
  readonly connectionID: string;
  readonly scopeDimension?: string | undefined;
  readonly scopeValue?: string | undefined;
};

export type ObservedRankingContextSource = {
  readonly read: () => ObservedRankingContext | undefined;
  readonly subscribe: (listener: () => void) => () => void;
};

export type ObservedSearchScope = {
  readonly pluginID?: string | undefined;
  readonly connectionID?: string | undefined;
  readonly resourceKey?: string | undefined;
  readonly id?: string | undefined;
  readonly rankingContext?: ObservedRankingContext | undefined;
};

export type ObservedResourceTransport = {
  readonly search: (query: string, limit: number, scope: ObservedSearchScope, signal: AbortSignal) => Promise<unknown>;
  readonly resolve: (handle: string, signal: AbortSignal) => Promise<unknown>;
};

async function receive(method: 'SearchObservedResources' | 'ResolveObservedResource', signal: AbortSignal, ...args: readonly unknown[]): Promise<unknown> {
  signal.throwIfAborted();
  const call: CancellablePromise<unknown> = Call.ByName(`${SERVICE}.${method}`, ...args);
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

/** These locators and calls belong to this window, not to plugin providers. */
export const observedResourceTransport: ObservedResourceTransport = {
  search: async (query, limit, scope, signal) => receive('SearchObservedResources', signal, query, limit, scope),
  resolve: async (handle, signal) => receive('ResolveObservedResource', signal, handle),
};

type Hit = {
  readonly handle: string;
  readonly pluginID: string;
  readonly connectionID: string;
  readonly id: string;
  readonly resourceKey: string;
  readonly kindLabel: string | undefined;
  readonly name: string;
  readonly scopeValue: string;
  readonly addressKey: string;
  readonly tier: string | undefined;
};

const shownText = (value: unknown): value is string => typeof value === 'string' && value.trim() !== '';

function readHit(value: unknown): Hit | undefined {
  if (!isPlainObject(value)) {
    return undefined;
  }

  const { handle, pluginID, connectionID, id, resourceKey, kindLabel, name, scopeValue, addressKey, tier } = value;
  return shownText(handle) && shownText(pluginID) && shownText(connectionID) && shownText(id) && shownText(resourceKey) &&
    shownText(name) && typeof scopeValue === 'string' && shownText(addressKey)
    ? { handle, pluginID, connectionID, id, resourceKey, kindLabel: shownText(kindLabel) ? kindLabel : undefined, name, scopeValue, addressKey, tier: typeof tier === 'string' ? tier : undefined }
    : undefined;
}

type ObservedTarget = {
  readonly plugin: string;
  readonly connection: string;
  readonly id: string;
  readonly typeKey: string;
  readonly scope: readonly ScopeEntry[];
};

function isScopeEntry(value: unknown): value is ScopeEntry {
  return isPlainObject(value) && shownText(value.dimension) && shownText(value.value);
}

/** The host verifies the handle with an authorized Get of the exact reference and incarnation. */
async function resolveObserved(transport: ObservedResourceTransport, handle: string, signal: AbortSignal): Promise<ObservedTarget | undefined> {
  let value: unknown;
  try {
    value = await transport.resolve(handle, signal);
  } catch {
    return undefined;
  }

  if (signal.aborted || !isPlainObject(value) || value.handle !== handle ||
      !isPlainObject(value.reference) || !isPlainObject(value.route)) {
    return undefined;
  }

  const { pluginID } = value;
  const { connection } = value.route;
  const { address, incarnation } = value.reference;
  if (!shownText(pluginID) || !shownText(connection) || connection !== value.connectionID ||
      !isPlainObject(address) || !shownText(incarnation)) {
    return undefined;
  }

  const { provider, type, id, scope } = address;
  if (!shownText(provider) || !shownText(type) || type !== value.resourceKey || !shownText(id) || id !== value.id ||
      !Array.isArray(scope) || !scope.every(isScopeEntry)) {
    return undefined;
  }

  return { plugin: pluginID, connection, id, typeKey: typeVisualKey(provider, type), scope };
}

/** Match the plugin's declared detail type and exact identity; never infer a route from display text. */
function detailRoute(plugins: PluginSource, { plugin, connection, id, typeKey, scope }: ObservedTarget): Route | undefined {
  const owner = plugins.getSnapshot().find((entry) => entry.id === plugin);
  if (owner?.phase !== 'ready') {
    return undefined;
  }

  let match: readonly [string, DetailPageV1] | undefined;
  for (const [pageId, page] of Object.entries(owner.contribution.pages)) {
    if (page.kind === 'detail' && page.definition.tile.type === typeKey) {
      if (match !== undefined) {
        return undefined;
      }

      match = [pageId, page];
    }
  }

  if (match === undefined) {
    return undefined;
  }

  const [contribution, page] = match;
  const { name, facets = [] } = page.definition.identity;
  if (name === 'connection' || name === '__proto__' || facets.length !== scope.length) {
    return undefined;
  }

  const params: Record<string, string> = { connection, [name]: id };
  for (const facet of facets) {
    const value = scope.find((entry) => entry.dimension === facet)?.value;
    if (value === undefined || facet === '__proto__' || Object.hasOwn(params, facet)) {
      return undefined;
    }

    params[facet] = value;
  }

  return { plugin, contribution, params };
}

// Strong name matches beat generic title prefixes (528), but not a whole title (600).
// A typo beats loose title matches, not a literal substring. The index owns order within Resources.
const RANK = { exact: scoreExactTextMatch(1), prefix: 576, phrase: 552, tokens: 540, substring: 348, typo: 324, context: 0 } as const;
const eligibleKind = (kind: PaletteScope['kind']): boolean => kind === 'all' || kind === 'goto';

export function observedResourceSource(transport: ObservedResourceTransport, context: ObservedRankingContextSource, connectionName?: (plugin: string, id: string) => string | undefined): PaletteSource {
  return {
    id: SOURCE, plugin: HOST_PLUGIN, pluginName: 'Omniview', title: 'Resources', section: { id: 'resources', title: 'Resources' }, local: true,
    supports: (scope, query) => eligibleKind(scope.kind) && query !== '',
    search: async (query, scope, signal) => {
      const connectionID = scope.scope?.kind === 'scope' ? scope.scope.id : undefined;
      const resourceKey = scope.chips.find((chip) => chip.kind === 'type')?.id;
      const id = scope.chips.find((chip) => chip.kind === 'resource')?.id;
      let answer: unknown;
      try {
        const rankingContext = context.read();
        answer = await transport.search(query, LIMITS.rowsPerProvider, {
          ...(scope.plugin === null ? {} : { pluginID: scope.plugin }),
          ...(connectionID === undefined ? {} : { connectionID }),
          ...(resourceKey === undefined ? {} : { resourceKey }),
          ...(id === undefined ? {} : { id }),
          ...(rankingContext === undefined ? {} : { rankingContext }),
        }, signal);
      } catch {
        signal.throwIfAborted();
        throw new Error(SEARCH_FAILED);
      }

      signal.throwIfAborted();
      if (!isPlainObject(answer) || !Array.isArray(answer.hits) || typeof answer.nameWordCount !== 'number' ||
          !Number.isSafeInteger(answer.nameWordCount) || answer.nameWordCount < 0) {
        throw new Error(SEARCH_FAILED);
      }

      const rows: PaletteCandidate[] = [];
      const terms = Math.min(answer.nameWordCount, TEXT_MATCH_MAX_WORDS);
      const hits: readonly unknown[] = answer.hits;
      for (let index = 0, end = Math.min(hits.length, LIMITS.rowsPerProvider); index < end; index += 1) {
        const hit = readHit(hits[index]);
        if (hit?.tier === undefined || !Object.hasOwn(RANK, hit.tier)) {
          continue;
        }

        const perTerm = RANK[hit.tier as keyof typeof RANK];
        const rank = perTerm * terms + (terms > 1 && perTerm >= RANK.tokens ? TEXT_MATCH_PHRASE_BONUS : 0);
        rows.push({
          id: hit.handle, kind: 'resource', title: hit.name, openRef: hit.handle, rank,
          contextColumns: [connectionName?.(hit.pluginID, hit.connectionID) ?? hit.connectionID, hit.scopeValue],
          icon: 'box', subject: { visual: resourceVisualKey(hit.addressKey), fallback: 'box' },
        });
      }

      return rows;
    },
  };
}

/** Poll for index activity while visible; refresh separately when the shell context moves. */
export function refreshObservedResources(store: PaletteStore, context: ObservedRankingContextSource): () => void {
  const queryOf = (state: PaletteState): string => state.open && !state.composing && eligibleKind(state.kind) ? state.query.trim() : '';
  const visibleQuery = (state: PaletteState): string => state.view === 'results' ? queryOf(state) : '';
  let rankedIn: ObservedRankingContext | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const tick = (): void => {
    timer = setTimeout(tick, REFRESH_MS);
    store.refreshSource(SOURCE);
  };

  const schedule = (query: string): void => {
    clearTimeout(timer);
    if (query !== '') {
      rankedIn = context.read();
    }

    timer = query === '' ? undefined : setTimeout(tick, REFRESH_MS);
  };

  const stop = store.subscribeTo(visibleQuery, schedule);
  const stopContext = context.subscribe(() => {
    if (queryOf(store.getSnapshot()) === '') {
      return;
    }

    const next = context.read();
    if (next?.pluginID !== rankedIn?.pluginID || next?.connectionID !== rankedIn?.connectionID ||
        next?.scopeDimension !== rankedIn?.scopeDimension || next?.scopeValue !== rankedIn?.scopeValue) {
      rankedIn = next;
      store.refreshSource(SOURCE, true);
    }
  });
  schedule(visibleQuery(store.getSnapshot()));
  return () => {
    stop();
    stopContext();
    clearTimeout(timer);
  };
}

export function openObservedResource(transport: ObservedResourceTransport, plugins: PluginSource, tabs: TabsStore, ask: AskDiscard, refused: (message: string) => void): NonNullable<PaletteSeam['openDeferred']> {
  return async (handle, options, signal, current) => {
    const origin = navigationOrigin(tabs.getSnapshot());
    const target = await resolveObserved(transport, handle, signal);
    if (target === undefined || !current() || staleOrigin(tabs.getSnapshot(), origin)) {
      return undefined;
    }

    const route = detailRoute(plugins, target);
    if (route === undefined) {
      return { status: 'refused', reason: 'unavailable', message: DETAIL_UNAVAILABLE };
    }

    const destination = { route };
    const result = tabs.open(destination, { ...options, origin });
    if (result.status === 'confirm') {
      ask(result, () => {
        const before = tabs.getSnapshot();
        const reopen = async (): Promise<void> => {
          const resolved = await resolveObserved(transport, handle, new AbortController().signal);
          const now = tabs.getSnapshot();
          // The draft may change again while the confirmed selection is being reverified.
          const changed = result.tabs.some((id) => now.tabs[id]?.flags !== before.tabs[id]?.flags || now.tabs[id]?.location !== before.tabs[id]?.location);
          if (resolved === undefined || staleOrigin(now, origin) || changed) {
            refused(OBSERVED_UNAVAILABLE);
            return;
          }

          const next = detailRoute(plugins, resolved);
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
}
