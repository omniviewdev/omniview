import { useSyncExternalStore } from 'react';
import type { CredentialsSnapshot, CredentialsStore } from './store';

// How the page's components read its store (`store.ts`): the whole state as one snapshot, the same object until something in it changes. The store listens to the host only while this is mounted.

/** The page's state. */
export function useCredentials(store: CredentialsStore): CredentialsSnapshot {
  return useSyncExternalStore(store.subscribe, store.getSnapshot);
}
