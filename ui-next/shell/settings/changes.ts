import type { EventSource } from '../../plugins/loader/lifecycle';
import { touches, type SettingsChange } from './model/types';

// What the host says when settings changed, read once for everyone who listens to it (`backend/pkg/settings` `Change`). A commit names the categories it wrote to, and a reader follows only the ones it reads: a commit of the layout document is
// news to the columns and none to the plugin registry, and a change of the registry's address is none to the columns. A reader that truly needs every change of a scope says why where it listens.

/** The host's event that settings changed. */
export const SETTINGS_CHANGED = 'settings/changed';

/**
 * What the data of the event says: a commit of the host's settings and the categories it wrote to (none, when the data names none), or a change of a plugin's settings. Nothing for data that says neither: one that is malformed, a change of a
 * connection's settings, a plugin's with no id, or a host's with one.
 */
export function changeOf(data: unknown): SettingsChange | undefined {
  if (typeof data !== 'object' || data === null || !('kind' in data)) {
    return undefined;
  }

  const pluginId: unknown = 'pluginId' in data ? data.pluginId : undefined;
  if (data.kind === 'host' && (pluginId === undefined || pluginId === '')) {
    const named: unknown = 'categories' in data ? data.categories : undefined;
    return {
      kind: 'host',
      categories: Array.isArray(named)
        ? named.filter((id): id is string => typeof id === 'string')
        : [],
    };
  }

  return data.kind === 'plugin' && typeof pluginId === 'string' && pluginId !== ''
    ? { kind: 'plugin', pluginId }
    : undefined;
}

/** Calls `listener` for each commit of the host's settings that wrote to one of `categories`. `events` is the runtime's `Events`, or a window's stand-in. Answers the function that stops it. */
export function onHostCategories(
  events: EventSource,
  categories: readonly string[],
  listener: () => void,
): () => void {
  return events.On(SETTINGS_CHANGED, ({ data }) => {
    const change = changeOf(data);
    if (change !== undefined && touches(change, ...categories)) {
      listener();
    }
  });
}
