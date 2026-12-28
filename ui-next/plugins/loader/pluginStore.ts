import type { IconName } from '@omniviewdev/kit';
import { admitOrThrow } from '../contract/admit';
import type { ContributionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import {
  canRetry,
  classify,
  DevServerError,
  incompatibleFailure,
  unloadedFailure,
  type GoneCause,
  type Incompatibility,
  type LoadFailure,
  type UnloadCause,
} from './failure';
import { telemetryBlockOf } from './pageTelemetry';
import type { PluginTelemetryManifest } from '../../telemetry/pluginAttribution';

// What the host knows about each installed plugin's interface: loading, ready with its contribution, or failed with why. Framework-free (React reads it
// through `useSyncExternalStore`), and the loader is injected, so the rules here (bounded parallel loads, one load per plugin at a time, a retry that
// supersedes a stale answer) are tests with no bundle and no browser. The engine properties are the old shell's (docs/ui-next/optimisations.md
// HSH-9, HSH-11): loads run in a bounded pool, the shell never waits for them, and an upgrade clears the plugin's modules before it loads again.

export type PluginDescriptor = {
  readonly id: string;
  /** The name the plugin's manifest gives it: how a frame is named before (or without) its contribution. */
  readonly name: string;
  /** Whether the inventory says the plugin has a resource provider; absent for older inventory. */
  readonly resourceProvider?: boolean | undefined;
  /**
   * Where the host serves the plugin's own icon, an address on the window's origin (`PluginInfo.iconUrl`, `inventory.ts`): the image the plugin's manifest names, whether or not the plugin runs. It stays on the plugin's entry in every phase, so a plugin
   * that did not load, or is starting again, is still found by its own mark. Absent: the plugin declares none, and the places that draw it draw a glyph.
   */
  readonly iconUrl?: string | undefined;
  /** The brand the plugin's manifest says it is the product of (`brandMarkOfIconName` of its `icon`, the kit's): its mark is the plugin's wherever the plugin has no image of its own, in place of any glyph. Absent: the manifest names no brand the kit has a mark for. */
  readonly brand?: string | undefined;
  /** The glyph the plugin's manifest `category` stands for (`categoryGlyphOf`): what draws the plugin when it has no image, no brand and its interface names no glyph. Absent: the category says none. */
  readonly categoryGlyph?: IconName | undefined;
  /** The generation the host issued when it loaded the plugin, present only for a page that is also a source of extensions. A new generation is a new load: the page is loaded again with it. */
  readonly generation?: string;
  /**
   * The plugin is linked to its source tree and served by its own dev server (`inventory.ts`): its bundle is imported from there, and an edit of the source is a new generation. It stays on the plugin's entry, so that a retry or a reload after a
   * restart reads the bundle from the same place.
   */
  readonly dev?: boolean | undefined;
  /**
   * The host holds the plugin as failed (`inventory.ts`): its load failed before the window asked, at the start of the host or while the window was away. The store shows it so from the first and reads no interface until the plugin runs: a
   * plugin that did not start has no process behind its pages, and the host's events do not reach a window that was not open.
   */
  readonly failed?: boolean | undefined;
  /**
   * The host refused the plugin because its process speaks a plugin protocol this Omniview does not run (`inventory.ts`): the two numbers it decided on. The entry says so from the first, in the words of `incompatibleFailure`, and no
   * Retry is offered: the host's events do not reach a window that was not open, so this is how a window that opens after the refusal learns it.
   */
  readonly incompatible?: Incompatibility | undefined;
  /**
   * A plugin linked to its source tree whose dev server has not answered yet (`inventory.ts`): nothing is known of its page, so the entry is held as loading and nothing is imported, until the host's next answer says that there is a page
   * (it loads, under its generation) or that there is none (`retract`). A tab restored from the window's session for such a plugin waits for it, where a tab of a plugin the store does not know says that it is not installed.
   */
  readonly pending?: boolean | undefined;
  /** The host serves no load of the plugin's extension files now (`inventory.ts`): its process does not run. A plugin the window already holds stays as it is until the host does. */
  readonly unserved?: boolean | undefined;
};

/** What an entry says of the plugin it is for: the identity of its descriptor and no more. */
type Named = Pick<
  PluginDescriptor,
  'id' | 'name' | 'generation' | 'dev' | 'iconUrl' | 'brand' | 'categoryGlyph' | 'resourceProvider'
>;

/** The entry with its place: the same entry when it has that place already, so that what did not move is not replaced. */
function placed(entry: PluginEntry, place: number | undefined): PluginEntry {
  if (entry.place === place) {
    return entry;
  }

  const { place: _was, ...rest } = entry;
  return place === undefined ? rest : { ...rest, place };
}

/**
 * Whether `now` is the load that `held` is of: the plugin's interface as it was read (its contribution) under the generation the host issued. The entry object is not the identity of a load: the store gives a plugin another object when the host's
 * rail puts it elsewhere (`arrange`) or its icon changes, and the load is the same. A load that ended is another contribution, another generation, or no longer ready.
 */
export function sameLoad(now: PluginEntry | undefined, held: PluginEntry): boolean {
  return (
    now?.phase === 'ready' &&
    held.phase === 'ready' &&
    now.contribution === held.contribution &&
    now.generation === held.generation
  );
}

const named = ({
  id,
  name,
  generation,
  dev,
  iconUrl,
  brand,
  categoryGlyph,
  resourceProvider,
}: PluginDescriptor): Named => ({
  id,
  name,
  ...(resourceProvider === undefined ? {} : { resourceProvider }),
  ...(generation === undefined ? {} : { generation }),
  ...(dev === true ? { dev } : {}),
  ...(iconUrl === undefined ? {} : { iconUrl }),
  ...(brand === undefined ? {} : { brand }),
  ...(categoryGlyph === undefined ? {} : { categoryGlyph }),
});

export type PluginEntry = Named & {
  /**
   * Where the host's rail puts the plugin: its place in the order the host keeps (`railLayout.ts`, told by `PluginStore.arrange`), counted from 0. Absent for a plugin the host has not placed (the order has not
   * been read, or the plugin is new to it). The rail, and every list that takes its order from the rail (`shell/pluginRail.ts`, `inRailOrder`), is in this order.
   */
  readonly place?: number | undefined;
} & (
    | { readonly phase: 'loading' }
    | { readonly phase: 'ready'; readonly contribution: ContributionV1 }
    | { readonly phase: 'failed'; readonly failure: LoadFailure }
  );

export type LoaderDeps = {
  /** `dev` is a plugin linked to its source tree: its bundle is the one its dev server builds. */
  readonly importBundle: (id: string, dev: boolean, signal: AbortSignal) => Promise<unknown>;
  readonly clearBundle: (id: string) => void;
  readonly log: (message: string, detail: unknown) => void;
};

/** Five plugins at once, as many as the old window imported. */
export const MAX_CONCURRENT_LOADS = 5;

/**
 * The address of the dev server the host started for a plugin linked to its source tree, read when the plugin is loaded (not before: a dev server can be restarted
 * on another port). `viteURL` is empty until its Vite server answers. The bindings are imported on the first dev load, as the loader is on the first load.
 */
async function developmentOrigin(id: string): Promise<string> {
  const { DevServerManager } = await import('@omniviewdev/runtime/api');
  const { viteURL } = await DevServerManager.GetDevServerState(id);
  if (viteURL === '') {
    throw new DevServerError("The plugin's dev server is not ready.");
  }

  return viteURL;
}

/**
 * The `telemetry.ui` block of the plugin's manifest, as the host loaded it (`PluginManager.GetPluginMeta`: a block that failed the host's validation was dropped there), read
 * alongside the bundle. It never rejects: a plugin whose manifest could not be read gets telemetry that declares nothing, and its page loads as before.
 */
async function manifestTelemetry(id: string): Promise<PluginTelemetryManifest | undefined> {
  try {
    const { PluginManager } = await import('@omniviewdev/runtime/api');
    return telemetryBlockOf(await PluginManager.GetPluginMeta(id));
  } catch {
    return undefined;
  }
}

/**
 * The production loader. SystemJS and the shared list are imported on the first load, so a screen that loads no plugin does not carry them: this is the
 * one place a static import cannot serve, because the point is to keep the loader out of the entry chunk.
 */
export const productionDeps: LoaderDeps = {
  importBundle: async (id, dev, signal) => {
    const telemetry = manifestTelemetry(id);
    const loader = await import('./importBundle');
    signal.throwIfAborted();
    return dev
      ? loader.importDevBundle(id, await developmentOrigin(id), undefined, signal, telemetry)
      : loader.importBundle(id, undefined, signal, telemetry);
  },
  clearBundle: (id) => {
    void import('./importBundle').then((loader) => {
      loader.clearBundle(id);
    });
  },
  log: (message, detail) => {
    console.warn(`[plugins] ${message}`, detail);
  },
};

/**
 * Asks the host to start a plugin again: the host's own retry (`PluginManager.RetryFailedPlugin`), which cancels the recovery of a crash it may be running, stops what is left of the plugin and loads it. Resolves whether the plugin runs
 * when the call ends; rejects when the host could not. Its answer is a phase and its failure is the host's text, which the store never shows.
 */
export type HostRetry = (id: string) => Promise<boolean>;

/** The production host retry. The runtime's bindings are imported on the first Retry, as the loader is on the first load: a store that retries nothing does not carry them. */
export const productionRetry: HostRetry = async (id) => {
  const { PluginManager } = await import('@omniviewdev/runtime/api');
  return (await PluginManager.RetryFailedPlugin(id)).phase === 'Running';
};

/**
 * Whether what the host says of a plugin that is already gone replaces what its entry says. The first cause of a crash stands against what follows it, which is the host recovering the plugin (a reload, and each attempt that
 * fails): the plugin still stopped unexpectedly, until the host says it refused the plugin (`incompatible`: the recovery stops there, so nothing is coming back). A reload that is under way ends in what the host says of its load; a load
 * that failed, or was refused, gives way to the next attempt when the host reloads the plugin again; what the host says twice changes nothing.
 */
function supersedes(told: GoneCause, held: GoneCause | undefined): boolean {
  switch (held) {
    case 'reloaded':
      return told === 'failed' || told === 'timeout' || told === 'incompatible';
    case 'failed':
    case 'timeout':
    case 'incompatible':
      return told !== 'crashed' && told !== held;
    case 'crashed':
      // The one thing that ends a crash's standing is the host saying why the plugin will not come back: it refused it, and its recovery does not try again.
      return told === 'incompatible';
    case undefined:
      return false;
  }
}

export class PluginStore {
  private names: ReadonlyMap<string, string> = new Map();
  private entries: ReadonlyMap<string, PluginEntry> = new Map();
  private places: ReadonlyMap<string, number> = new Map();
  private snapshot: readonly PluginEntry[] = [];
  private readonly listeners = new Set<() => void>();
  private readonly uninstalls = new Set<(id: string) => void>();
  private readonly lifetimes = new Map<string, AbortController>();
  private readonly waiting: Array<() => void> = [];
  private running = 0;

  constructor(
    private readonly deps: LoaderDeps = productionDeps,
    private readonly limit: number = MAX_CONCURRENT_LOADS,
    private readonly retryHost: HostRetry = productionRetry,
  ) {}

  /** The entries, by id. The same array until something changes. */
  getSnapshot = (): readonly PluginEntry[] => this.snapshot;

  nameOf = (id: string): string | undefined => this.names.get(id);

  /** What the installed plugins are called. The listeners are told when a name is another one. */
  know(names: ReadonlyMap<string, string>): void {
    const isSame =
      names.size === this.names.size &&
      [...names].every(([id, name]) => this.names.get(id) === name);
    if (!isSame) {
      this.names = names;
      this.publish(this.entries);
    }
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  /**
   * Tells the store where the host's rail puts each plugin: `order` is the ids in the order the host keeps them. An entry carries its place (`PluginEntry.place`), also for a plugin that is not here yet when it arrives, and
   * one the order does not name has none. Nothing is loaded or unloaded by it, and an order that puts every entry where it is already changes nothing, so the rail is told only of what moved.
   */
  arrange(order: readonly string[]): void {
    const places = new Map(order.map((id, index) => [id, index]));
    let next: Map<string, PluginEntry> | undefined;
    for (const [id, entry] of this.entries) {
      const place = places.get(id);
      if (entry.place !== place) {
        next ??= new Map(this.entries);
        next.set(id, placed(entry, place));
      }
    }

    this.places = places;
    if (next !== undefined) {
      this.publish(next);
    }
  }

  /**
   * Starts loading a plugin that is not known yet. A plugin that is loading, ready or failed is left alone: retry is explicit. A plugin the host holds as failed (`PluginDescriptor.failed`) is a failed entry of the kind `unloaded` from the
   * first and its interface is not read: `revive` loads it when the host says it runs, and `retry` asks the host to start it. One the host refused by protocol number (`PluginDescriptor.incompatible`) is the same, in the words of
   * its refusal, with nothing to retry.
   */
  async load(descriptor: PluginDescriptor): Promise<void> {
    const held = this.entries.get(descriptor.id);
    if (held) {
      // No generation because nothing is served is no other generation: a plugin that crashed is not read while its process is gone, which would draw it as running. One the host now holds as failed, or refused, is still taken as that.
      // A reload that was announced ends in what the host says of it, also where the window was not told and reads it in the list: without that it says "Starting again" for good, with no Retry.
      const ended =
        descriptor.failed === true &&
        held.phase === 'failed' &&
        held.failure.kind === 'unloaded' &&
        held.failure.cause === 'reloaded';
      if (
        descriptor.unserved === true &&
        descriptor.incompatible === undefined &&
        !ended &&
        (descriptor.failed !== true || held.phase === 'failed')
      ) {
        return;
      }

      // A plugin that waits for its dev server keeps waiting: asking again changes nothing.
      if (
        !ended &&
        held.generation === descriptor.generation &&
        (descriptor.pending !== true || held.phase === 'loading')
      ) {
        // Metadata can change without reloading the bundle, including the capability reported by a backend that just started.
        if (
          held.iconUrl !== descriptor.iconUrl ||
          held.brand !== descriptor.brand ||
          held.categoryGlyph !== descriptor.categoryGlyph ||
          held.resourceProvider !== descriptor.resourceProvider
        ) {
          this.set({
            ...held,
            iconUrl: descriptor.iconUrl,
            brand: descriptor.brand,
            categoryGlyph: descriptor.categoryGlyph,
            resourceProvider: descriptor.resourceProvider,
          });
        }

        return;
      }

      this.supersede(descriptor.id);
    }

    if (descriptor.incompatible !== undefined) {
      this.set({
        ...named(descriptor),
        phase: 'failed',
        failure: incompatibleFailure(descriptor.incompatible),
      });
      return Promise.resolve();
    }

    if (descriptor.failed === true) {
      this.set({ ...named(descriptor), phase: 'failed', failure: unloadedFailure('failed') });
      return Promise.resolve();
    }

    if (descriptor.pending === true) {
      this.set({ ...named(descriptor), phase: 'loading' });
      return Promise.resolve();
    }

    return this.start(descriptor);
  }

  /**
   * The Retry of a plugin that did not come up. A plugin the host says is not there (it crashed, or its load failed or ran out of time: the kind `unloaded`) is the host's to start again, so the host is asked and the entry says it is
   * starting again until the host answers (`restart`). Any other plugin that did not load had an interface that failed, which is read again from its files. A plugin the host refused by protocol number is asked for nothing: the same
   * process would say the same number (`canRetry`).
   */
  async retry(descriptor: PluginDescriptor): Promise<void> {
    const entry = this.entries.get(descriptor.id);
    if (entry?.phase === 'failed' && !canRetry(entry.failure)) {
      return Promise.resolve();
    }

    if (entry?.phase === 'failed' && entry.failure.kind === 'unloaded') {
      // A plugin the host is already starting again is not asked twice: two presses of the Retry in a frame are one request.
      return entry.failure.cause === 'reloaded' ? Promise.resolve() : this.restart(descriptor);
    }

    return this.reload(descriptor);
  }

  /** Told of each plugin that is uninstalled, for what the window keeps of it beside its entry: what its views wrote in the addresses of tabs. */
  onUninstalled = (listener: (id: string) => void): (() => void) => {
    this.uninstalls.add(listener);
    return () => {
      this.uninstalls.delete(listener);
    };
  };

  /**
   * The plugin stopped serving the window or could not start (`plugin/unloaded`, `lifecycle.ts`): what it drew goes through the paths that already know a plugin with no contribution, in the same transaction, and its modules
   * are dropped. A plugin whose process crashed, one that is reloading and one whose load failed or ran out of time are plugins the window will want again, so they stay as a failed entry of the kind `unloaded` that says why in the
   * host's own words (`revive` loads it when it runs, `retry` asks the host to start it). What an entry already says gives way to what the host says next only where that is news (`supersedes`): the first cause of a crash stands until the
   * plugin runs, so the recovery of a crash, which reloads the plugin, does not turn "stopped unexpectedly" into "reloading" or into "did not start". A plugin that was uninstalled or turned off is not a failure: the store forgets it, as it would
   * not have it if the window had opened now, and what loads it again is the inventory. A load that was on its way is dropped, and a plugin the store has no entry for has nothing to drop. A plugin the host refused (`incompatible`)
   * stays as a failed entry that says so with the host's two numbers, which come with that cause and no other: a refusal told without them says nothing true and is not taken for one.
   */
  unload(id: string, cause: UnloadCause, incompatibility?: Incompatibility): void {
    if (cause === 'uninstalled') {
      for (const listener of this.uninstalls) {
        listener(id);
      }
    }

    const entry = this.entries.get(id);
    if (entry === undefined) {
      return;
    }

    if (cause === 'uninstalled' || cause === 'disabled') {
      this.retract(id);
      return;
    }

    const failure =
      cause === 'incompatible'
        ? incompatibility === undefined
          ? undefined
          : incompatibleFailure(incompatibility)
        : unloadedFailure(cause);
    if (failure === undefined) {
      return;
    }

    // A refusal that says another thing is news under the same cause: a plugin that waited for another now answers for itself.
    if (
      entry.phase === 'failed' &&
      entry.failure.kind === 'unloaded' &&
      !supersedes(cause, entry.failure.cause) &&
      !(cause === 'incompatible' && failure.message !== entry.failure.message)
    ) {
      return;
    }

    this.supersede(id);
    this.set({ ...named(entry), phase: 'failed', failure });
  }

  /**
   * The host says the plugin has no page of its own (`inventory.ts`, `pluginsWithoutPage`): whatever the store holds of an interface of it goes, a load that was on its way is no longer wanted and its modules are dropped, as for a plugin that
   * was uninstalled. It is how a plugin that was asked for a page before the host knew it had none (a route-less contributor linked to its source tree, while its dev server was down) stops being shown as one that did not load.
   */
  retract(id: string): void {
    if (this.entries.has(id)) {
      this.supersede(id);
      this.forget(id);
    }
  }

  /**
   * The plugin runs again (`plugin/state_change` to Running): a plugin that was gone loads again from its files. A plugin that is ready, loading, or failed to load on its own is left alone (a retry is
   * explicit), as is one the store has no entry for: the inventory loads that.
   */
  async revive(id: string): Promise<void> {
    const entry = this.entries.get(id);
    if (
      entry?.phase !== 'failed' ||
      entry.failure.kind !== 'unloaded' ||
      entry.generation !== undefined
    ) {
      return;
    }

    return this.reload(named(entry));
  }

  /**
   * The host starts a plugin that is gone again. The entry says it is starting again from the moment the Retry is pressed, so there is progress to see and no second Retry to press, and it ends in what the host says: that the plugin runs (the call
   * answers it, and `plugin/state_change` says it; whichever comes first loads the interface, `revive` once), or that its load failed again (`plugin/unloaded`, told while the call is in flight). When the host says neither, the end of the call is the
   * exit: a call that fails or answers that the plugin does not run is a load that failed. The words of a failed call are the log's, never the entry's. What the host said while the call was in flight (that it refused the plugin, that its load
   * failed) is what it said last, so an answer that the plugin runs loads the interface only of the entry this Retry made, and never of one the host has told over since.
   */
  private async restart(descriptor: PluginDescriptor): Promise<void> {
    const { id } = descriptor;
    this.set({ ...named(descriptor), phase: 'failed', failure: unloadedFailure('reloaded') });
    let runs = false;
    try {
      runs = await this.retryHost(id);
    } catch (error) {
      this.deps.log(`plugin "${id}" did not start again`, { error });
    }

    const entry = this.entries.get(id);
    const restarting =
      entry?.phase === 'failed' &&
      entry.failure.kind === 'unloaded' &&
      entry.failure.cause === 'reloaded';
    if (runs) {
      return restarting ? this.revive(id) : undefined;
    }

    if (entry !== undefined && restarting) {
      this.set({ ...named(entry), phase: 'failed', failure: unloadedFailure('failed') });
    }
  }

  /** Loads a plugin again from its files: the failed one, or one whose files changed. Its modules are dropped first, so no chunk of the old files is linked to the new. */
  private async reload(descriptor: PluginDescriptor): Promise<void> {
    this.supersede(descriptor.id);
    return this.start(descriptor);
  }

  /** The answers of loads that are on their way are stale from now on, and so are the modules of what they were loading. */
  private supersede(id: string): void {
    this.lifetimes.get(id)?.abort();
    this.lifetimes.delete(id);
    this.deps.clearBundle(id);
  }

  private async start(descriptor: PluginDescriptor): Promise<void> {
    const life = new AbortController();
    this.lifetimes.set(descriptor.id, life);
    this.set({ ...named(descriptor), phase: 'loading' });
    return this.run(descriptor, life);
  }

  private async run(descriptor: PluginDescriptor, life: AbortController): Promise<void> {
    await this.acquire();
    try {
      if (life.signal.aborted) {
        return;
      }

      const exports = await this.deps.importBundle(
        descriptor.id,
        descriptor.dev === true,
        life.signal,
      );
      if (life.signal.aborted) {
        return;
      }

      const contribution = admitOrThrow(exports, descriptor.id);
      this.set({
        ...named(this.entries.get(descriptor.id) ?? descriptor),
        phase: 'ready',
        contribution,
      });
    } catch (error) {
      if (life.signal.aborted) {
        return;
      }

      life.abort();
      const failure = classify(error);
      this.deps.log(`plugin "${descriptor.id}" did not load (${failure.kind})`, { failure, error });
      this.set({
        ...named(this.entries.get(descriptor.id) ?? descriptor),
        phase: 'failed',
        failure,
      });
    } finally {
      this.release();
    }
  }

  /** A slot of the pool. When the pool is full the slot is handed over by whoever finishes, so the count never exceeds the limit between the two. */
  private async acquire(): Promise<void> {
    if (this.running < this.limit) {
      this.running += 1;
      return;
    }

    await new Promise<void>((resolve) => {
      this.waiting.push(resolve);
    });
  }

  private release(): void {
    const next = this.waiting.shift();
    if (next === undefined) {
      this.running -= 1;
    } else {
      next();
    }
  }

  private set(entry: PluginEntry): void {
    this.publish(new Map(this.entries).set(entry.id, placed(entry, this.places.get(entry.id))));
  }

  private forget(id: string): void {
    const next = new Map(this.entries);
    next.delete(id);
    this.publish(next);
  }

  private publish(entries: ReadonlyMap<string, PluginEntry>): void {
    this.entries = entries;
    this.snapshot = [...entries.values()].sort((a, b) => a.id.localeCompare(b.id));
    for (const listener of this.listeners) {
      listener();
    }
  }
}
