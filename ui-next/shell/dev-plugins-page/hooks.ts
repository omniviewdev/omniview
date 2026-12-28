import { useSyncExternalStore } from 'react';
import type { DevPluginsSnapshot, DevPluginsStore } from './store';

// How the page's components read its store (`store.ts`): the whole state as one snapshot, the same object until something in it changes. The store listens to the host only while this is mounted.

/** The page's state. */
export function useDevPlugins(
  store: Pick<DevPluginsStore, 'getSnapshot' | 'subscribe'>,
): DevPluginsSnapshot {
  return useSyncExternalStore(store.subscribe, store.getSnapshot);
}
