import { Button, Notice } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { ConnectionsStore } from './store';
import { MOVED, RECONNECT } from './words';

/** What the word over a page adds: the host ends the port forwards of such a connection, which keep the address they were started with. Here, in the part that is loaded only for such a page. */
const MOVED_ENDS = 'Port forwards on it are stopped.';

/** A person's answer to this notice: the host takes it for the move that the notice names and no later one, and then starts. */
async function reconnect(store: ConnectionsStore, plugin: string, key: string, move: string): Promise<void> {
  try {
    await store.accept(plugin, key, move);
  } finally {
    // Accepted or moved again meanwhile: the list says which.
    await store.changed();
  }

  await store.connect(plugin, key);
}

/** The word over a page whose connection now points elsewhere (`MovedConnection.tsx`), with the one command that connects to it: the host starts it in no other way. */
export default function MovedNotice({ store, plugin, connection }: { readonly store: ConnectionsStore; readonly plugin: string; readonly connection: string }) {
  const busy = useSyncExternalStore(store.subscribe, () => store.getSnapshot().connections.some((one) => one.plugin === plugin && one.key === connection && one.busy !== undefined));
  const move = useSyncExternalStore(store.subscribe, () => store.getSnapshot().connections.find((one) => one.plugin === plugin && one.key === connection)?.moved);
  return (
    <Notice
      tone="warning"
      live="status"
      actions={(
        <Button size="compact" variant="secondary" busy={busy} onClick={() => {
          // A stop that failed leaves the word, and the command with it.
          if (move !== undefined) {
            reconnect(store, plugin, connection, move).catch(() => undefined);
          }
        }}>{RECONNECT}</Button>
      )}
    >
      {`${MOVED} ${MOVED_ENDS}`}
    </Notice>
  );
}
