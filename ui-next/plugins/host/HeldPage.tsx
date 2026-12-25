import { Activity, lazy, Suspense, useSyncExternalStore, type ReactNode } from 'react';
import type { HostConnections } from './connections';

// A connection a person disconnected is held by the host: no window starts it until they connect it again. The pages read in it are not run meanwhile, so that none asks for it (a plugin's page may connect a stopped connection by
// itself), and the host says Disconnected and offers the person's Connect in their place (`Held.tsx`). A page that was on screen is hidden and not thrown away: what was typed in it stays.

const Held = lazy(async () => import('./Held'));

const NEVER = (): (() => void) => () => undefined;

export function HeldPage({ connections, plugin, connection, children }: {
  readonly connections: HostConnections | undefined;
  readonly plugin: string;
  /** The connection the page is read in; `undefined`: none. */
  readonly connection: string | undefined;
  readonly children: ReactNode;
}) {
  'use no memo'; // One read and one comparison: the compiler's cache is more of the entry bundle than it saves.
  const entry = useSyncExternalStore(connections?.store.subscribe ?? NEVER, () => connections?.store.getSnapshot().connections.find((candidate) => candidate.plugin === plugin && candidate.key === connection));
  const held = entry?.held === true && entry.state !== 'connected' ? entry : undefined;
  return (
    <>
      <Activity mode={held === undefined ? 'visible' : 'hidden'}>{children}</Activity>
      {held === undefined ? null : <Suspense><Held entry={held} store={connections?.store} /></Suspense>}
    </>
  );
}
