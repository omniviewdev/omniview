import type { ExtensionAuthority, ExtensionSource } from './extensionAuthority';
import type { InstalledPlugin } from './inventory';
import type { PluginStore } from './pluginStore';
import { STATE_CHANGE_EVENT, UNLOADED_EVENT, type EventSource } from './lifecycle';

type Listed = InstalledPlugin & { readonly extension?: Omit<ExtensionSource, 'id' | 'ordinaryReady'> | null; readonly extensionRefused?: boolean };
export const inventoryEvents = ['plugin/init_complete', 'plugin/inventory_changed', 'plugin/install_finished', 'plugin/update_complete', 'plugin/enablement_changed'] as const;

/** One instance per mounted window. Never accept query-cache data as proof of a live generation. */
export class ExtensionWindow {
  private epoch = 0;
  private live = false;
  private admitted = new Map<string, string>();

  constructor(private readonly authority: ExtensionAuthority, private readonly pages: PluginStore) {}

  async inventory<T extends Listed>(list: () => Promise<readonly T[]>): Promise<readonly T[]> {
    const epoch = this.epoch;
    const subscribed = this.live;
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
      if (!row.extension || row.extensionRefused === true || row.phase !== 'Running' || !row.enabled || row.origin === 'builtin' || row.incompatible != null) {
        continue;
      }

      const owner = row.hasPage === true && !!row.extension.pageDigest;
      if (owner) {
        owners.set(row.id, row.extension.generation);
      }

      sources.push({ ...row.extension, id: row.id, ordinaryReady: owner && ready.get(row.id) === row.extension.generation });
    }

    this.admitted = owners;
    // Ordinary page discovery never waits for extension metadata hashing.
    void this.authority.replaceSources(sources).catch(() => {
      if (epoch === this.epoch) {
        this.authority.clearSources();
      } 
    });
    return rows;
  }

  listen(events: EventSource, refresh: () => void, transport: (fn: (connected: boolean) => void) => () => void): () => void {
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
      const id = data && typeof data === 'object'
        ? 'pluginID' in data ? data.pluginID : 'id' in data ? data.id : undefined
        : undefined;
      if (typeof id === 'string' && id) {
        this.authority.retireSource(id);
      } else {
        this.authority.clearSources();
      }

      schedule();
    };

    const stop = () => {
      this.live = false; this.epoch++; queued = false;
      this.admitted.clear(); this.authority.clearSources();
      for (const unsubscribe of stops) {
        unsubscribe();
      }
    };

    try {
      for (const event of [...inventoryEvents, STATE_CHANGE_EVENT, UNLOADED_EVENT]) {
        stops.push(events.On(event, ({ data }) => {
          invalidate(data); 
        }));
      }

      let initialTransport = true;
      stops.push(transport(connected => {
        this.live = connected;
        if (!initialTransport) {
          invalidate();
        }

        initialTransport = false;
      }));
      stops.push(this.pages.subscribe(() => {
        if (!this.admitted.size) {
          return;
        }

        const ready = this.readyPages();
        for (const [id, generation] of this.admitted) {
          this.authority.setOrdinaryReady(id, ready.get(id) === generation);
        }
      }));
    } catch {
      stop(); 
    }

    return stop;
  }

  private readyPages(): Map<string, string> {
    const ready = new Map<string, string>();
    for (const page of this.pages.getSnapshot()) {
      if (page.phase === 'ready' && page.artifact) {
        ready.set(page.id, page.artifact.generation);
      }
    }

    return ready;
  }
}
