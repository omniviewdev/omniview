import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import type { HostConnection } from '../../plugins/host/connections';
import { keyOf, nameOf, sourceKey, type Keeper, type Source } from './model';
import type { Binding, CatalogSignal, DatasourcesClient, Form, Health, Preference, Provider, Target } from './types';
import { sentenceOf } from './words';

// What the page read of the host, kept while it is drawn: the plugins that serve signals, the sources of each of their connections, the connections that read them, and what the host heard of each. Nothing here reads a source.

/** One connection's datasources as far as they were read. */
export type Kept = {
  readonly keeper: Keeper;
  /** `none`: the connection's plugin takes no datasource. */
  readonly kind: 'loading' | 'ready' | 'none' | 'failed';
  readonly form?: Form | undefined;
  readonly sources: readonly Source[];
  readonly droppedValues: number;
  /** Why the list or the form was not read, in the host's words. */
  readonly unread?: string | undefined;
};

export type Routes = { readonly bindings: readonly Binding[]; readonly preferences: readonly Preference[]; readonly signals: readonly CatalogSignal[]; readonly unread?: string | undefined };

export type Snapshot = {
  readonly phase: 'loading' | 'failed' | 'ready';
  readonly providers: readonly Provider[];
  /** The names of the plugins that serve signals and do not run. */
  readonly idle: readonly string[];
  /** By the connection's key, in the order of the providers. */
  readonly kept: ReadonlyMap<string, Kept>;
  readonly health: readonly Health[];
  /** By the key of the connection that reads (`about`). */
  readonly routes: ReadonlyMap<string, Routes>;
};

export type Reader = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => Snapshot;
  /** Reads everything, for the connections the window lists now. What was read stays on screen until its new answer comes. */
  readonly load: (connections: readonly HostConnection[]) => Promise<void>;
  /** Reads one connection's list again. */
  readonly relist: (target: Target) => Promise<readonly Source[] | undefined>;
  /** Reads again what one connection reads from. */
  readonly reroute: (about: Target) => Promise<void>;
  /** Follows the health of the sources; answers what stops it. */
  readonly follow: () => () => void;
};

export const NOTHING: Snapshot = { phase: 'loading', providers: [], idle: [], kept: new Map(), health: [], routes: new Map() };

export function createReader(client: DatasourcesClient): Reader {
  let snapshot = NOTHING;
  let turn = 0;
  const listeners = new Set<() => void>();
  const set = (next: Partial<Snapshot>): void => {
    snapshot = { ...snapshot, ...next };
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const put = (kept: Kept): void => {
    set({ kept: new Map(snapshot.kept).set(keyOf(kept.keeper.target), kept) });
  };

  const sourcesOf = (keeper: Keeper, form: Form, datasources: Awaited<ReturnType<DatasourcesClient['list']>>['datasources']): readonly Source[] =>
    datasources.map((datasource) => ({ key: sourceKey(keeper.target, datasource.id), keeper, form, datasource }));

  const list = async (kept: Kept, form: Form): Promise<readonly Source[] | undefined> => {
    try {
      const answer = await client.list(kept.keeper.target);
      const sources = sourcesOf(kept.keeper, form, answer.datasources);
      put({ keeper: kept.keeper, kind: 'ready', form, sources, droppedValues: answer.droppedValues });
      return sources;
    } catch (error) {
      put({ keeper: kept.keeper, kind: 'failed', form, sources: [], droppedValues: 0, unread: sentenceOf(error) });
      return undefined;
    }
  };

  const read = async (keeper: Keeper): Promise<void> => {
    let form: Form;
    try {
      form = await client.settings(keeper.target);
    } catch (error) {
      // Only a plugin that serves no datasources has none: every other failure may pass, and a form that was answered before stays.
      const before = snapshot.kept.get(keyOf(keeper.target));
      const none = parseAppError(error).code === 'UNSUPPORTED';
      put({ keeper, kind: none ? 'none' : 'failed', form: before?.form, sources: none ? [] : before?.sources ?? [], droppedValues: 0, unread: none ? undefined : sentenceOf(error) });
      return;
    }

    await list({ keeper, kind: 'loading', sources: [], droppedValues: 0 }, form);
  };

  const heed = async (): Promise<void> => {
    // A health that cannot be read leaves what was heard: the sources say what is known of them.
    const health = await client.health().catch((error: unknown) => {
      console.warn('[data-sources] the health of the sources could not be read', error);
      return snapshot.health;
    });
    set({ health });
  };

  const reroute = async (about: Target): Promise<void> => {
    try {
      const [bindings, preferences] = [await client.bindings(about), await client.preferences(about)];
      // What is bound and chosen is shown whether or not the catalogue answers.
      let unread: string | undefined;
      const signals = await client.signals(about).catch((error: unknown) => {
        unread = sentenceOf(error);
        return [];
      });
      set({ routes: new Map(snapshot.routes).set(keyOf(about), { bindings, preferences, signals, unread }) });
    } catch (error) {
      set({ routes: new Map(snapshot.routes).set(keyOf(about), { bindings: [], preferences: [], signals: [], unread: sentenceOf(error) }) });
    }
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => snapshot,
    load: async (connections) => {
      turn += 1;
      const mine = turn;
      // What does not run only words the page: a list that cannot be read leaves the plain words.
      const idle = client.notRunning().catch((error: unknown) => {
        console.warn('[data-sources] the plugins that do not run could not be read', error);
        return [];
      });
      let providers: readonly Provider[];
      try {
        providers = await client.providers();
      } catch {
        set({ phase: 'failed' });
        return;
      }

      const names = (await idle).map(nameOf);
      if (mine !== turn) {
        return;
      }

      const keepers = providers.flatMap((provider): Keeper[] => (provider.connections.length > 0
        ? provider.connections.map(({ connection, name }) => ({ target: { plugin: provider.pluginId, connection }, name: nameOf(name), provider, fixed: true, connected: false }))
        : connections.filter((each) => each.plugin === provider.pluginId).map((each) => ({ target: { plugin: each.plugin, connection: each.key }, name: nameOf(each.name), provider, fixed: false, connected: each.state === 'connected' }))));
      const kept = new Map(keepers.map((keeper) => {
        const before = snapshot.kept.get(keyOf(keeper.target));
        return [keyOf(keeper.target), before === undefined ? { keeper, kind: 'loading' as const, sources: [], droppedValues: 0 } : { ...before, keeper }];
      }));
      set({ providers, idle: names, kept });
      // Every connection of a plugin that serves signals can read a source.
      const readers = connections.filter((each) => providers.some((provider) => provider.pluginId === each.plugin));
      await Promise.all([...keepers.map(read), heed()]);
      if (mine === turn) {
        set({ phase: 'ready' });
      }

      await Promise.all(readers.map(async (each) => reroute({ plugin: each.plugin, connection: each.key })));
    },
    relist: async (target) => {
      const kept = snapshot.kept.get(keyOf(target));
      return kept?.form === undefined ? undefined : list(kept, kept.form);
    },
    reroute,
    follow: () => client.onHealth(() => {
      void heed();
    }),
  };
}
