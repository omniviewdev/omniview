import { brandMarkOfIconName } from '@omniviewdev/kit';
import type {
  ExtensionAuthority,
  ExtensionSource,
  NotRunning,
} from '../extensions/extensionAuthority';
import { declaredCapabilities, type InstalledPlugin } from './inventory';
import { categoryGlyphOf } from '../../../shell/pluginRail';
import type { PluginStore } from '../../loader/pluginStore';
import { STATE_CHANGE_EVENT, UNLOADED_EVENT, type EventSource } from '../../loader/lifecycle';

export const inventoryEvents = [
  'plugin/init_complete',
  'plugin/inventory_changed',
  'plugin/install_finished',
  'plugin/update_complete',
  'plugin/enablement_changed',
] as const;

/**
 * What an installed plugin that could publish extensions says of why the window reads none of them: the sentence that the Extensions page (for one that is not running) and the Plugins page (for any) give in the place of what it would add. Nothing for a plugin of the product's, one with no
 * interface, and one that runs and is read. `startupOff`: the host was started with every extension off, which it does by publishing no manifest, so a plugin that runs is not read either.
 */
function absentOf(
  row: InstalledPlugin,
  startupOff: boolean,
): { readonly running: boolean; readonly plugin: NotRunning } | undefined {
  if (row.origin === 'builtin' || declaredCapabilities(row)?.includes('ui') !== true) {
    return undefined;
  }

  const notRunning = !row.enabled
    ? 'Turned off, so nothing of its extensions is read. Turn it on to read them.'
    : row.incompatible != null
      ? 'Incompatible with this version of Omniview, so it does not run.'
      : row.phase === 'Failed' || row.phase === 'BuildFailed'
        ? 'Failed to start, so nothing of its extensions is read.'
        : row.phase === 'Running'
          ? undefined
          : 'Not running, so nothing of its extensions is read.';
  const sentence =
    notRunning ??
    (startupOff
      ? 'Started with every extension off for this run, so nothing of its extensions is read.'
      : undefined);
  const state = !row.enabled
    ? 'off'
    : row.incompatible != null || row.phase === 'Failed' || row.phase === 'BuildFailed'
      ? 'failed'
      : 'starting';
  return sentence === undefined
    ? undefined
    : {
        running: notRunning === undefined,
        plugin: {
          id: row.id,
          name: row.metadata.name === '' ? row.id : row.metadata.name,
          ...(row.metadata.version ? { version: row.metadata.version } : {}),
          sentence,
          state,
        },
      };
}

/** What the manifest says the plugin is drawn by, by the rules the window's list of plugins reads it by (`describePlugins`). */
function markOf({ iconUrl, metadata }: InstalledPlugin): Pick<ExtensionSource, 'mark'> {
  const brand = brandMarkOfIconName(metadata.icon);
  const glyph = categoryGlyphOf(metadata.category);
  const mark = {
    ...(iconUrl ? { image: iconUrl } : {}),
    ...(brand === undefined ? {} : { brand }),
    ...(glyph === undefined ? {} : { glyph }),
  };
  return Object.keys(mark).length === 0 ? {} : { mark };
}

/** One instance per mounted window. Never accept query-cache data as proof of a live generation. */
export class ExtensionWindow {
  private epoch = 0;
  private live = false;
  private admitted = new Map<string, string>();
  /** The plugins the host said it began to install, and those of them it has ended: they are no longer updating once a list read after that is applied. */
  private readonly installing = new Set<string>();
  private readonly installed = new Set<string>();

  constructor(
    private readonly authority: ExtensionAuthority,
    private readonly pages: PluginStore,
  ) {}

  async inventory<T extends InstalledPlugin>(
    list: () => Promise<readonly T[]>,
  ): Promise<readonly T[]> {
    const epoch = this.epoch;
    const subscribed = this.live;
    const settled = [...this.installed];
    let rows: readonly T[];
    try {
      rows = await list();
    } catch (error) {
      if (epoch === this.epoch) {
        this.authority.clearSources();
      }

      throw error;
    }

    if (!subscribed || !this.live) {
      return rows;
    }

    if (epoch !== this.epoch) {
      throw new Error('Plugin inventory changed during read');
    }

    const ready = this.readyPages();
    const sources: ExtensionSource[] = [];
    const owners = new Map<string, string>();
    for (const row of rows) {
      const { extension } = row;
      if (
        !extension ||
        row.phase !== 'Running' ||
        !row.enabled ||
        row.origin === 'builtin' ||
        row.incompatible != null
      ) {
        continue;
      }

      // A load that ships no extension manifest and says nothing of one has no extensions. One whose manifest the host could not read is refused, with the host's own sentence.
      if (extension.error === undefined && extension.manifest === undefined) {
        continue;
      }

      const owner = row.hasPage === true;
      if (owner) {
        owners.set(row.id, extension.generation);
      }

      const { name, version } = row.metadata;
      sources.push({
        id: row.id,
        generation: extension.generation,
        manifest: extension.manifest ?? '',
        ordinaryReady: owner && ready.get(row.id) === extension.generation,
        name: name === '' ? row.id : name,
        ...(version ? { version } : {}),
        requires: row.metadata.requires,
        ...(extension.error === undefined ? {} : { error: extension.error }),
        ...(Array.isArray(row.capabilities) ? { backend: row.capabilities.length > 0 } : {}),
        ...(row.devMode === true ? { dev: true } : {}),
        ...markOf(row),
      });
    }

    const startupOff = rows.some((row) => row.extensionsOff === true);
    const absent = rows.flatMap((row) => absentOf(row, startupOff) ?? []);
    this.authority.setStartupOverride(startupOff);
    // One that runs and gave no source publishes nothing: there is nothing of it to wait for.
    const silent = rows.filter(
      (row) => row.phase === 'Running' && !sources.some((source) => source.id === row.id),
    );
    this.authority.setListed(
      rows.filter((row) => row.enabled && row.idRefused == null).map((row) => row.id),
      silent.map((row) => row.id),
    );
    this.authority.setNotRunning(
      absent.filter(({ running }) => !running).map(({ plugin }) => plugin),
    );
    this.authority.setNotRead(absent.filter(({ running }) => running).map(({ plugin }) => plugin));
    this.admitted = owners;
    // Ordinary page discovery never waits for extension metadata to be decoded.
    void this.authority.replaceSources(sources).then(
      () => {
        for (const id of settled) {
          // Another install that began while the list was read took it out of `installed`: it is still updating.
          if (!this.installed.delete(id)) {
            continue;
          }

          this.installing.delete(id);
          this.authority.setUpdating(id, false);
        }
      },
      () => {
        if (epoch === this.epoch) {
          this.authority.clearSources();
        }
      },
    );
    return rows;
  }

  listen(
    events: EventSource,
    refresh: () => void,
    transport: (fn: (connected: boolean) => void) => () => void,
  ): () => void {
    this.live = false;
    let queued = false;
    const stops: Array<() => void> = [];
    const schedule = () => {
      if (queued) {
        return;
      }

      queued = true;
      queueMicrotask(() => {
        if (queued) {
          refresh();
        }

        queued = false;
      });
    };

    const invalidate = (data?: unknown) => {
      this.epoch++;
      const id =
        data && typeof data === 'object'
          ? 'pluginID' in data
            ? data.pluginID
            : 'id' in data
              ? data.id
              : undefined
          : undefined;
      if (typeof id === 'string' && id) {
        this.authority.retireSource(id);
      } else {
        this.authority.clearSources();
      }

      schedule();
    };

    const idOf = (data: unknown): string | undefined => {
      const id =
        data && typeof data === 'object'
          ? 'pluginID' in data
            ? data.pluginID
            : 'id' in data
              ? data.id
              : undefined
          : undefined;
      return typeof id === 'string' && id ? id : undefined;
    };

    const stop = () => {
      this.live = false;
      this.epoch++;
      queued = false;
      this.admitted.clear();
      this.authority.clearSources();
      for (const unsubscribe of stops) {
        unsubscribe();
      }
    };

    try {
      for (const event of [...inventoryEvents, STATE_CHANGE_EVENT, UNLOADED_EVENT]) {
        stops.push(
          events.On(event, ({ data }) => {
            // It follows `install_finished`, which already withdrew the old load: withdrawing again would mount the new build's views twice.
            if (event === 'plugin/update_complete') {
              this.epoch++;
              schedule();
            } else {
              invalidate(data);
            }
          }),
        );
      }

      // An update, a link over an install and a restart after a crash take the plugin out of the list, or list it as failed, for a while: what is open of it waits, and does not say it is gone.
      const begin = (data: unknown, how: true | 'restarting') => {
        const id = idOf(data);
        if (id !== undefined) {
          this.installed.delete(id);
          this.installing.add(id);
          this.authority.setUpdating(id, how);
        }
      };

      for (const event of ['plugin/install_started', 'plugin/dev_install_start']) {
        stops.push(
          events.On(event, ({ data }) => {
            begin(data, true);
          }),
        );
      }

      // A crashed plugin is on its way from here until the host says how the recovery ended. A reload that takes the recovery's place says neither word: that it runs ends it too.
      stops.push(
        events.On(STATE_CHANGE_EVENT, ({ data }) => {
          const to = data && typeof data === 'object' && 'to' in data ? data.to : undefined;
          const id = idOf(data);
          if (to === 'Recovering') {
            begin(data, 'restarting');
          } else if (to === 'Running' && id !== undefined && this.authority.restarting(id)) {
            this.installed.add(id);
            schedule();
          }
        }),
      );
      // `inventory_changed` also ends an install that was rolled back, and a plugin removed or turned off while it was starting again.
      for (const event of [
        'plugin/inventory_changed',
        'plugin/install_finished',
        'plugin/install_error',
        'plugin/dev_install_complete',
        'plugin/dev_install_error',
        'plugin/recovered',
        'plugin/crash_recovery_failed',
        'plugin/enablement_changed',
      ]) {
        stops.push(
          events.On(event, ({ data }) => {
            const id = idOf(data);
            if (id !== undefined && this.installing.has(id)) {
              this.installed.add(id);
              schedule();
            }
          }),
        );
      }

      let initialTransport = true;
      stops.push(
        transport((connected) => {
          this.live = connected;
          if (!initialTransport) {
            // The end of an install may have been said while nothing listened: the list read now is the word on it.
            for (const id of this.installing) {
              this.installed.add(id);
            }

            invalidate();
          }

          initialTransport = false;
        }),
      );
      stops.push(
        this.pages.subscribe(() => {
          if (!this.admitted.size) {
            return;
          }

          const ready = this.readyPages();
          for (const [id, generation] of this.admitted) {
            this.authority.setOrdinaryReady(id, ready.get(id) === generation);
          }
        }),
      );
    } catch {
      stop();
    }

    return stop;
  }

  private readyPages(): Map<string, string> {
    const ready = new Map<string, string>();
    for (const page of this.pages.getSnapshot()) {
      if (page.phase === 'ready' && page.generation !== undefined) {
        ready.set(page.id, page.generation);
      }
    }

    return ready;
  }
}
