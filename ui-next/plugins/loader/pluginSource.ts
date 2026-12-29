import type { PluginEntry } from './pluginStore';

/** What the host reads of its plugins: the entries now, and a way to hear that they changed. `PluginStore` is one. */
export type PluginSource = {
  readonly getSnapshot: () => readonly PluginEntry[];
  readonly subscribe: (listener: () => void) => () => void;
  /** What an installed plugin is called, whether or not it is on. */
  readonly nameOf?: ((id: string) => string | undefined) | undefined;
  /** Says when a plugin is uninstalled (`PluginStore.onUninstalled`). */
  readonly onUninstalled?: ((listener: (id: string) => void) => () => void) | undefined;
};
