import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import type { HostConnection } from '../connections/types';
import { keyOf, nameOf, sourceKey, type Keeper, type Source } from './model';
import type {
  Binding,
  CatalogSignal,
  DatasourcesClient,
  Form,
  Health,
  Idle,
  Preference,
  Provider,
  Saved,
  Target,
} from './types';
import { sentenceOf } from './words';
import { addListener, tellAll } from '../../listen';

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

export type Routes = {
  readonly bindings: readonly Binding[];
  readonly preferences: readonly Preference[];
  readonly signals: readonly CatalogSignal[];
  /** The kinds a further source could answer. */
  readonly fills: readonly string[];
  /** Whether the catalogue has answered: until then its signals say nothing, not that there are none. */
  readonly read: boolean;
  readonly unread?: string | undefined;
};

export type Snapshot = {
  readonly phase: 'loading' | 'failed' | 'ready';
  readonly providers: readonly Provider[];
  /** The plugins that serve signals and do not run. */
  readonly idle: readonly Idle[];
  /** By the connection's key, in the order of the providers. */
  readonly kept: ReadonlyMap<string, Kept>;
  readonly health: readonly Health[];
  /** By the key of the connection that reads (`about`). */
  readonly routes: ReadonlyMap<string, Routes>;
  /** Every saved binding, as the list was last read. Absent until it was. */
  readonly bindings?: Saved['bindings'] | undefined;
};

export type Reader = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => Snapshot;
  /**
   * Reads everything, for the connections the window lists now. What was read stays on screen until its new answer comes. `quietly`, as a second look: a connection that is still not connected, or still takes no source, is not asked again, a catalogue
   * that was read is not either unless something else changed, and a host that does not answer leaves the page as it is.
   */
  readonly load: (connections: readonly HostConnection[], quietly?: boolean) => Promise<void>;
  /** Reads one connection's list again. */
  readonly relist: (target: Target) => Promise<readonly Source[] | undefined>;
  /** Reads again what is saved. */
  readonly resave: () => Promise<void>;
  /** Reads again what is saved, and then, not waited for, the catalogue of one connection, or of every one. */
  readonly reroute: (about?: Target) => Promise<void>;
  /** Follows the health of the sources; answers what stops it. */
  readonly follow: () => () => void;
};

export const NOTHING: Snapshot = {
  phase: 'loading',
  providers: [],
  idle: [],
  kept: new Map(),
  health: [],
  routes: new Map(),
};

/** How many catalogues are asked for at once. Each holds one of the host's places while its plugin answers, and the host has so many. */
const AT_ONCE = 6;
/** How often a catalogue that the host or the plugin had no room for is asked. */
const TRIES = 3;

/** At most so many of the calls run at once; the rest wait their turn, and one that is `first` waits ahead of them. */
function inTurn(room: number) {
  const waiting: Array<() => void> = [];
  let running = 0;
  return async function turnOf<T>(call: () => Promise<T>, first = false): Promise<T> {
    if (running === room) {
      // Whoever ends hands its place on.
      await new Promise<void>((turn) => {
        if (first) {
          waiting.unshift(turn);
        } else {
          waiting.push(turn);
        }
      });
    } else {
      running += 1;
    }

    try {
      return await call();
    } finally {
      const next = waiting.shift();
      if (next === undefined) {
        running -= 1;
      } else {
        next();
      }
    }
  };
}

/** The host holds as much as it can (429), or the connection runs something (503): the same question may be answered later. */
const passing = (error: unknown): boolean => {
  const { status } = parseAppError(error);
  return status === 429 || status === 503;
};

type Read = {
  readonly signals: readonly CatalogSignal[];
  readonly fills: readonly string[];
  readonly unread?: string | undefined;
};

/** The first connection of each plugin ahead of the rest: what a plugin's connections give is then known early. */
function oneOfEachFirst(targets: readonly Target[]): readonly Target[] {
  const seen = new Set<string>();
  const first: Target[] = [];
  const rest: Target[] = [];
  for (const target of targets) {
    (seen.has(target.plugin) ? rest : first).push(target);
    seen.add(target.plugin);
  }

  return [...first, ...rest];
}

const about = <
  T extends { readonly about: { readonly pluginId: string; readonly connection: string } },
>(
  all: readonly T[],
): ReadonlyMap<string, readonly T[]> => {
  const by = new Map<string, T[]>();
  for (const each of all) {
    const key = keyOf({ plugin: each.about.pluginId, connection: each.about.connection });
    const held = by.get(key);
    if (held === undefined) {
      by.set(key, [each]);
    } else {
      held.push(each);
    }
  }

  return by;
};

export function createReader(client: DatasourcesClient): Reader {
  let snapshot = NOTHING;
  let turn = 0;
  const listeners = new Set<() => void>();
  const set = (next: Partial<Snapshot>): void => {
    snapshot = { ...snapshot, ...next };
    tellAll(listeners);
  };

  /** Keeps what a connection answered, unless it went meanwhile. */
  const put = (kept: Kept): void => {
    if (snapshot.kept.has(keyOf(kept.keeper.target))) {
      set({ kept: new Map(snapshot.kept).set(keyOf(kept.keeper.target), kept) });
    }
  };

  const sourcesOf = (
    keeper: Keeper,
    form: Form,
    datasources: Awaited<ReturnType<DatasourcesClient['list']>>['datasources'],
  ): readonly Source[] =>
    datasources.map((datasource) => ({
      key: sourceKey(keeper.target, datasource.id),
      keeper,
      form,
      datasource,
    }));

  const list = async (kept: Kept, form: Form): Promise<readonly Source[] | undefined> => {
    try {
      const answer = await client.list(kept.keeper.target);
      const sources = sourcesOf(kept.keeper, form, answer.datasources);
      put({
        keeper: kept.keeper,
        kind: 'ready',
        form,
        sources,
        droppedValues: answer.droppedValues,
      });
      return sources;
    } catch (error) {
      put({
        keeper: kept.keeper,
        kind: 'failed',
        form,
        sources: [],
        droppedValues: 0,
        unread: sentenceOf(error),
      });
      return undefined;
    }
  };

  const read = async (keeper: Keeper): Promise<void> => {
    let form: Form | undefined;
    try {
      form = await client.settings(keeper.target);
    } catch (error) {
      // A failure may pass: a form that was answered before stays.
      const before = snapshot.kept.get(keyOf(keeper.target));
      put({
        keeper,
        kind: 'failed',
        form: before?.form,
        sources: before?.sources ?? [],
        droppedValues: 0,
        unread: sentenceOf(error),
      });
      return;
    }

    if (form === undefined) {
      put({ keeper, kind: 'none', sources: [], droppedValues: 0 });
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

  // What is saved is the host's own and quick, of every connection at once. A catalogue asks plugins, one connection at a time: who reads what is shown without it.
  let saved: Saved = { bindings: [], preferences: [] };
  let unsaved: string | undefined;
  let saves = 0;
  let readers: readonly Target[] = [];
  const catalogues = new Map<string, Read>();
  /** Whether each connection that reads was connected when it was last listed. */
  const connected = new Map<string, boolean>();
  const asked = new Map<string, number>();
  const queued = inTurn(AT_ONCE);

  const compose = (): void => {
    const bindings = about(saved.bindings);
    const preferences = about(saved.preferences);
    set({
      routes: new Map(
        readers.map((target) => {
          const key = keyOf(target);
          const catalogue = catalogues.get(key);
          return [
            key,
            {
              bindings: bindings.get(key) ?? [],
              preferences: preferences.get(key) ?? [],
              signals: catalogue?.signals ?? [],
              fills: catalogue?.fills ?? [],
              read: catalogue !== undefined,
              unread: unsaved ?? catalogue?.unread,
            },
          ];
        }),
      ),
    });
  };

  const resave = async (): Promise<void> => {
    saves += 1;
    const mine = saves;
    let answer = saved;
    let unread: string | undefined;
    try {
      answer = await client.saved();
    } catch (error) {
      unread = sentenceOf(error);
    }

    // A later question has the later answer.
    if (mine === saves) {
      saved = answer;
      unsaved = unread;
      compose();
      if (unread === undefined) {
        set({ bindings: answer.bindings });
      }
    }
  };

  const recatalogue = async (target: Target, touched = false): Promise<void> => {
    const key = keyOf(target);
    const mine = (asked.get(key) ?? 0) + 1;
    asked.set(key, mine);
    for (let tried = 1; ; tried += 1) {
      // One that was asked for again since is not read twice.
      const answer = await queued(
        async (): Promise<(Read & { readonly again?: boolean }) | undefined> => {
          if (asked.get(key) !== mine) {
            return undefined;
          }

          try {
            const { signals, fills, failures } = await client.catalogue(target);
            // Where the connection's own plugin could not be asked, what is missing of the answer is not known.
            const own = failures.some(
              ({ provider }) =>
                provider.pluginId === target.plugin && provider.connectionId === target.connection,
            );
            return { signals, fills, unread: own ? 'Could not be read.' : undefined };
          } catch (error) {
            return { signals: [], fills: [], unread: sentenceOf(error), again: passing(error) };
          }
          // What the person just changed is read before what only waits; one that was refused goes to the back.
        },
        touched && tried === 1,
      );
      if (answer === undefined || asked.get(key) !== mine) {
        return;
      }

      if (answer.again !== true || tried === TRIES) {
        catalogues.set(key, answer);
        const held = snapshot.routes.get(key);
        if (held !== undefined) {
          set({
            routes: new Map(snapshot.routes).set(key, {
              ...held,
              signals: answer.signals,
              fills: answer.fills,
              read: true,
              unread: unsaved ?? answer.unread,
            }),
          });
        }

        return;
      }
    }
  };

  const recatalogueAll = (targets: readonly Target[]): void => {
    void Promise.all(oneOfEachFirst(targets).map(async (target) => recatalogue(target)));
  };

  return {
    subscribe: (listener) => addListener(listeners, listener),
    getSnapshot: () => snapshot,
    load: async (connections, quietly = false) => {
      turn += 1;
      const mine = turn;
      /** What the catalogues answer from. */
      const made = () =>
        JSON.stringify([
          snapshot.providers,
          saved,
          [...snapshot.kept.values()].map((each) =>
            each.sources.map(({ datasource }) => datasource),
          ),
        ]);
      const before = quietly ? made() : undefined;
      // What does not run only words the page: a list that cannot be read leaves the plain words.
      const asleep = client.notRunning().catch((error: unknown) => {
        console.warn('[data-sources] the plugins that do not run could not be read', error);
        return [];
      });
      let providing: readonly Provider[];
      try {
        providing = await client.providers();
      } catch {
        if (!quietly || snapshot.phase !== 'ready') {
          set({ phase: 'failed' });
        }

        return;
      }

      const idle = (await asleep).map(({ plugin, name }) => ({ plugin, name: nameOf(name) }));
      // One that is being stopped still provides for a moment, and does not run.
      const providers = providing.filter(
        (provider) => !idle.some(({ plugin }) => plugin === provider.pluginId),
      );
      if (mine !== turn) {
        return;
      }

      const keepers = providers.flatMap((provider): Keeper[] =>
        provider.connections.length > 0
          ? provider.connections.map(({ connection, name }) => ({
              target: { plugin: provider.pluginId, connection },
              name: nameOf(name),
              provider,
              fixed: true,
              connected: false,
            }))
          : connections
              .filter((each) => each.plugin === provider.pluginId)
              .map((each) => ({
                target: { plugin: each.plugin, connection: each.key },
                name: nameOf(each.label ?? each.name),
                provider,
                fixed: false,
                connected: each.state === 'connected',
              })),
      );
      const unchanged = (keeper: Keeper): boolean => {
        const was = snapshot.kept.get(keyOf(keeper.target));
        return (
          quietly &&
          !keeper.fixed &&
          was !== undefined &&
          was.keeper.connected === keeper.connected &&
          (was.kind === 'none' || (!keeper.connected && was.kind !== 'loading'))
        );
      };

      const asking = keepers.filter((keeper) => !unchanged(keeper));
      const kept = new Map(
        keepers.map((keeper) => {
          const before = snapshot.kept.get(keyOf(keeper.target));
          return [
            keyOf(keeper.target),
            before === undefined
              ? { keeper, kind: 'loading' as const, sources: [], droppedValues: 0 }
              : { ...before, keeper },
          ];
        }),
      );
      set({ providers, idle, kept });
      // Every connection of a plugin that serves signals can read a source.
      readers = connections
        .filter((each) => providers.some((provider) => provider.pluginId === each.plugin))
        .map((each) => {
          const target = { plugin: each.plugin, connection: each.key };
          // What was read of a connection before it started or stopped says nothing of it now.
          if (connected.get(keyOf(target)) !== (each.state === 'connected')) {
            connected.set(keyOf(target), each.state === 'connected');
            catalogues.delete(keyOf(target));
            asked.delete(keyOf(target));
          }

          return target;
        });
      // Who reads what is known as the sources are first drawn: no card says "Not used" for a moment.
      await Promise.all([...asking.map(read), heed(), resave()]);
      if (mine === turn) {
        set({ phase: 'ready' });
        // Nothing else changed: only what was never answered is asked, and what failed of a connection that could answer now.
        recatalogueAll(
          before === made()
            ? readers.filter(
                (target) =>
                  !catalogues.has(keyOf(target)) ||
                  (catalogues.get(keyOf(target))?.unread !== undefined &&
                    connected.get(keyOf(target)) === true),
              )
            : readers,
        );
      }
    },
    relist: async (target) => {
      const kept = snapshot.kept.get(keyOf(target));
      return kept?.form === undefined ? undefined : list(kept, kept.form);
    },
    resave,
    reroute: async (target) => {
      await resave();
      if (target === undefined) {
        recatalogueAll(readers);
      } else {
        void recatalogue(target, true);
      }
    },
    follow: () =>
      client.onHealth(() => {
        void heed();
      }),
  };
}
