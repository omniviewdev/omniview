import { lazy, Suspense, useCallback, useEffect, useState, useSyncExternalStore } from 'react';
import type { ExtensionAuthority } from './extensionAuthority';

/** Followers that cannot be loaded draw nothing, and the window stays: what waits for them is told that they will not come. */
function Unloaded({ authority }: { readonly authority: ExtensionAuthority }) {
  useEffect(() => {
    authority.servedUnloaded();
  }, [authority]);
  return null as never;
}

const followers = () =>
  lazy(async () => import('./ServesFollowers').catch(() => ({ default: Unloaded })));
// One for the window, so that a gate that is mounted again does not wait for what is loaded.
const Followers = followers();

/** The followers of what placements ask of catalogs, loaded and mounted when an offer in the window asks. */
export function ServesGate({ authority }: { readonly authority: ExtensionAuthority }) {
  const subscribe = useCallback(
    (notify: () => void) => authority.subscribeSlots(notify),
    [authority],
  );
  const asks = useSyncExternalStore(subscribe, () => authority.asks());
  const loads = useSyncExternalStore(subscribe, () => authority.loads());
  // Loaded anew when a person asked to have read what followers that did not load were to read.
  const [held, setHeld] = useState({ loads: 0, Followers });
  if (held.loads !== loads) {
    setHeld({ loads, Followers: followers() });
  }

  return asks ? (
    <Suspense fallback={null}>
      <held.Followers authority={authority} />
    </Suspense>
  ) : null;
}
