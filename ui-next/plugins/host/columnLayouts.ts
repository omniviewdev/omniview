import { pluginData } from '@omniviewdev/runtime/ui/v2';
import { createColumnLayouts, LAYOUT_KEY, type ColumnLayouts } from '../../page/columnLayout';
import { browserLifecycle } from '../../shell/session';
import type { PluginEntry } from './pluginStore';

// Where the window keeps the columns a person chose for the lists of each plugin, and when it starts reading them. The stores are the page's (`page/columnLayout`); this is the host's side of them: the runtime's saved data of
// each plugin as their backend, and the moment a plugin's interface is up as the moment to subscribe.

/** The window's stores of column choices, over the runtime's saved data: one key of each owner plugin (`LAYOUT_KEY`), read and written through the host's data service. */
export function productionColumnLayouts(): ColumnLayouts {
  return createColumnLayouts({
    backend: (plugin) => pluginData({ pluginID: plugin, key: LAYOUT_KEY }),
    lifecycle: browserLifecycle(),
  });
}

/** The window's plugin store, as far as the activation reads it. */
export type ActivatingPlugins = {
  readonly getSnapshot: () => readonly PluginEntry[];
  readonly subscribe: (listener: () => void) => () => void;
};

/**
 * Starts each plugin's store of column choices when the plugin's interface comes up: its entry is `ready`, which is when a page of it can be drawn. The read is on its way before any page of the plugin renders, because it is started in
 * the store's own notification, which runs before React draws what that notification changed, so a list that opens finds its choices (or waits for them, a moment at most) and does not draw the declared columns and then move.
 * The plugins that are ready now are started at once. A plugin that is loading or failed is not read for: it has no list to draw. Returns what stops the watch (the stores are the caller's to dispose).
 */
export function activateColumnLayouts(plugins: ActivatingPlugins, layouts: Pick<ColumnLayouts, 'activate'>): () => void {
  const started = new Set<string>();
  const check = (): void => {
    for (const entry of plugins.getSnapshot()) {
      if (entry.phase === 'ready' && !started.has(entry.id)) {
        started.add(entry.id);
        layouts.activate(entry.id);
      }
    }
  };

  check();
  return plugins.subscribe(check);
}
