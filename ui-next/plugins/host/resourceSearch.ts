import { resourceVisualKey } from '@omniviewdev/runtime/ui/v1';
import { Call } from '@omniviewdev/runtime/runtime';
import type { CancellablePromise } from '@wailsio/runtime';
import type { PaletteCandidate, PaletteScope, PaletteSeam, PaletteSource, PaletteStore, TabsStore } from '../../shell';
import { navigationOrigin, staleOrigin, type Destination } from '../../shell/core/tabs';
import { isPlainObject } from '../../shell/core/tabs/json';
import { LIMITS, type PaletteState } from '../../shell/core/palette/types';
import type { PluginSource } from './contributions';
import { HOST_PLUGIN } from './hostPages';
import type { AskDiscard } from './useViewNavigation';

export const OBSERVED_RESOURCE_PAGE = 'observed-resource';
export const OBSERVED_UNAVAILABLE = 'This observed resource is no longer available.';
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

export type ObservedIdentity = {
  readonly name: string;
  readonly identifierOnly: boolean;
  readonly scopeValue: string;
  readonly kind: string;
  readonly plugin: string;
  readonly connection: string;
  readonly id: string;
  readonly addressKey: string;
  readonly provider: string;
  readonly type: string;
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

export function observedPluginName(plugins: PluginSource, id: string): string {
  const entry = plugins.getSnapshot().find((item) => item.id === id);
  return entry?.phase === 'ready' ? entry.contribution.plugin.name : entry?.name ?? id;
}

/** Checks the selection through the host. The window receives public identity, never a resource body or a guessed route. */
async function resolveObserved(transport: ObservedResourceTransport, handle: string, signal: AbortSignal): Promise<ObservedIdentity | undefined> {
  let value: unknown;
  try {
    value = await transport.resolve(handle, signal);
  } catch {
    return undefined;
  }

  if (signal.aborted || !isPlainObject(value) || !isPlainObject(value.reference) || !isPlainObject(value.route)) {
    return undefined;
  }

  const hit = readHit(value);
  const { address } = value.reference;
  if (hit?.handle !== handle || value.route.connection !== hit.connectionID || !isPlainObject(address) ||
      !shownText(address.id) || !shownText(address.provider) || !shownText(address.type)) {
    return undefined;
  }

  return { name: hit.name, identifierOnly: hit.name === hit.id, scopeValue: hit.scopeValue, kind: hit.kindLabel ?? address.type, plugin: hit.pluginID, connection: hit.connectionID,
    id: address.id, addressKey: hit.addressKey, provider: address.provider, type: address.type };
}

// Calibrated against a single word on the shell's title scale. The backend's order within Resources is authoritative.
const RANK = { exact: 600, prefix: 528, phrase: 456, tokens: 420, substring: 348, typo: 144, context: 60 } as const;
const eligibleKind = (kind: PaletteScope['kind']): boolean => kind === 'all' || kind === 'goto';

export function observedResourceSource(transport: ObservedResourceTransport, plugins: PluginSource, context: ObservedRankingContextSource, connectionName?: (plugin: string, id: string) => string | undefined): PaletteSource {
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
      const terms = answer.nameWordCount;
      const hits: readonly unknown[] = answer.hits;
      for (let index = 0, end = Math.min(hits.length, LIMITS.rowsPerProvider); index < end; index += 1) {
        const hit = readHit(hits[index]);
        if (hit?.tier === undefined || !Object.hasOwn(RANK, hit.tier)) {
          continue;
        }

        const tier = hit.tier as keyof typeof RANK;
        const rank = RANK[tier] * terms + (terms > 1 && (tier === 'exact' || tier === 'prefix') ? 120 : 0);
        rows.push({
          id: hit.handle, kind: 'resource', title: hit.name, openRef: hit.handle, rank,
          context: [hit.name === hit.id ? 'Identifier' : '', hit.kindLabel ?? hit.resourceKey, hit.scopeValue, connectionName?.(hit.pluginID, hit.connectionID), observedPluginName(plugins, hit.pluginID)].filter(Boolean).join(' · '),
          icon: 'box', subject: { visual: resourceVisualKey(hit.addressKey), fallback: 'box' },
        });
      }

      const limited = answer.limited === true;
      return {
        rows,
        partial: true,
        coverage: limited ? 'Observed results limited' : 'Observed resources only',
        message: limited ? 'Only previously observed resources are searched. Results reached a local search limit.' : 'Only previously observed resources are searched. This is not a full inventory.',
      };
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

export function openObservedResource(transport: ObservedResourceTransport, tabs: TabsStore, ask: AskDiscard, refused: (message: string) => void): NonNullable<PaletteSeam['openDeferred']> {
  let visit = 0;
  return async (handle, options, signal, current) => {
    const origin = navigationOrigin(tabs.getSnapshot());
    const identity = await resolveObserved(transport, handle, signal);
    if (identity === undefined || !current() || staleOrigin(tabs.getSnapshot(), origin)) {
      return undefined;
    }

    // The visit number is not a locator. Only the verified public identity reaches the transient reveal.
    const destination: Destination = { route: { plugin: HOST_PLUGIN, contribution: OBSERVED_RESOURCE_PAGE, params: { visit: ++visit } }, reveal: identity };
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

          const opened = tabs.open({ ...destination, reveal: resolved }, { ...options, origin, confirmed: true });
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
