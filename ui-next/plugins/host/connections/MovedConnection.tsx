import { lazy, Suspense, useSyncExternalStore, type ReactNode } from 'react';
import styles from './MovedConnection.module.css';
import type { ConnectionsStore } from './store';

// Loaded the first time a connection is found to point elsewhere: almost no window ever draws it.
const MovedNotice = lazy(async () => import('./MovedNotice'));

const unsubscribed = (): (() => void) => () => undefined;

/**
 * A page read in a connection, under the word that the connection now reaches another system, while the host says so (`MovedNotice.tsx`). The page itself stays as it is, so that what was typed in it stays too.
 */
export function MovedConnection({ store, plugin, connection, children }: { readonly store: ConnectionsStore | undefined; readonly plugin: string; readonly connection: string | undefined; readonly children: ReactNode }) {
  'use no memo';
  const moved = useSyncExternalStore(store?.subscribe ?? unsubscribed, () => store?.getSnapshot().connections.find((one) => one.plugin === plugin && one.key === connection)?.moved !== undefined);
  // The same two boxes with and without the word, so that the page is never mounted again.
  return (
    <div className={styles.box} data-moved={moved || undefined}>
      {moved ? <Suspense><MovedNotice store={store!} plugin={plugin} connection={connection!} /></Suspense> : null}
      <div className={styles.box}>{children}</div>
    </div>
  );
}
