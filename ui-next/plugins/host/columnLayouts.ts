import { WindowClient } from '@omniviewdev/runtime/api';
import { pluginData } from '@omniviewdev/runtime/ui/v2';
import { createColumnLayouts, HOST_OWNER, LAYOUT_KEY, type ColumnLayouts } from '../../page/columnLayout';
import { browserLifecycle, type WindowState } from '../../shell/session';
import type { PluginEntry } from './pluginStore';
import { columnsSlot, slotBackend } from './windowColumnLayout';

// Where the window keeps the columns a person chose for its lists, and when it starts reading them. The stores are the page's (`page/columnLayout`); this is the host's side of them: the runtime's saved data of each plugin as the backend
// of the plugin's lists, a slot of the window service's saved state as the backend of the host's own tables (`windowColumnLayout.ts`), and the moment each store starts reading.

/**
 * The window's stores of column choices: one key of each owner plugin's saved data (`LAYOUT_KEY`, read and written through the host's data service) for the lists of a plugin, and the main window's `columns` slot of the window service for the
 * tables of the host itself (`HOST_OWNER`).
 */
export function productionColumnLayouts(client: WindowState = WindowClient): ColumnLayouts {
  return createColumnLayouts({
    backend: (owner) => (owner === HOST_OWNER ? slotBackend(columnsSlot(client)) : pluginData({ pluginID: owner, key: LAYOUT_KEY })),
    lifecycle: browserLifecycle(),
  });
}

/** The window's plugin store, as far as the activation reads it. */
export type ActivatingPlugins = {
  readonly getSnapshot: () => readonly PluginEntry[];
  readonly subscribe: (listener: () => void) => () => void;
};

/**
 * Starts the host's own store of column choices with the window, and each plugin's when the plugin's interface comes up: its entry is `ready`, which is when a page of it can be drawn. The read is on its way before any page renders, because it is
 * started in the plugin store's own notification, which runs before React draws what that notification changed, so a list that opens finds its choices (or waits for them, a moment at most) and does not draw the declared columns and then move.
 * The plugins that are ready now are started at once. A plugin that is loading or failed is not read for: it has no list to draw. Returns what stops the watch (the stores are the caller's to dispose).
 */
export function activateColumnLayouts(plugins: ActivatingPlugins, layouts: Pick<ColumnLayouts, 'activate'>): () => void {
  layouts.activate(HOST_OWNER);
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
