import { lazy, Suspense, useCallback, useSyncExternalStore } from 'react';
import type { ExtensionAuthority } from './extensionAuthority';

// Followers that cannot be loaded leave `serves` not known: nothing is drawn in their place, and the window stays.
const ServesFollowers = lazy(async () => import('./ServesFollowers').catch(() => ({ default: (_: { readonly authority: ExtensionAuthority }) => null as never })));

/** The followers of what placements ask of catalogs, loaded and mounted when an offer in the window asks. */
export function ServesGate({ authority }: { readonly authority: ExtensionAuthority }) {
  const asks = useSyncExternalStore(useCallback((notify: () => void) => authority.subscribeSlots(notify), [authority]), () => authority.asks());
  return asks ? <Suspense fallback={null}><ServesFollowers authority={authority} /></Suspense> : null;
}
