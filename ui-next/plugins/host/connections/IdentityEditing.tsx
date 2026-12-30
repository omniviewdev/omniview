import { lazy, Suspense, useEffect, useState, useSyncExternalStore } from 'react';
import { PlacementBoundary } from '../../../page/PlacementBoundary';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import type { EditedConnection, IdentityEdits } from '../../../shell/connections/contracts';

const Editor = lazy(async () =>
  import('./IdentityEditor').then((module) => ({ default: module.IdentityEditor })),
);

type EditingProps = { readonly edits: IdentityEdits; readonly connections: ConnectionsStore };

/** The editor of one connection. It stays with what was typed when the list is without the connection for a while. */
function Editing({
  edited: { plugin, key },
  edits,
  connections,
}: EditingProps & { readonly edited: EditedConnection }) {
  const [connection] = useState(() =>
    connections.getSnapshot().connections.find((one) => one.plugin === plugin && one.key === key),
  );
  const { close } = edits;
  // One that is not listed is not edited, and is not kept for when it is.
  const gone = connection === undefined;
  useEffect(() => {
    if (gone) {
      close(plugin, key);
    }
  }, [gone, close, plugin, key]);
  return gone ? null : (
    <PlacementBoundary placement="The identity editor" fallback={() => null}>
      <Suspense fallback={null}>
        <Editor
          connection={connection}
          looks={edits.looks}
          onSaved={connections.changed}
          onClose={() => {
            close(plugin, key);
          }}
        />
      </Suspense>
    </PlacementBoundary>
  );
}

/** Draws the editor of a connection's look while the window has it open. A chunk of its own: most windows never draw it. */
export function IdentityEditing({ edits, connections }: EditingProps) {
  const edited = useSyncExternalStore(edits.subscribe, edits.getSnapshot);
  return edited === null ? null : (
    <Editing
      key={JSON.stringify([edited.plugin, edited.key])}
      edited={edited}
      edits={edits}
      connections={connections}
    />
  );
}
