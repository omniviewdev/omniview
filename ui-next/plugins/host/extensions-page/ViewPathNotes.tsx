import { Notice } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { PluginSource } from '../contributions';
import { onViewPathNotes, viewPathNotes, type ViewPathNote } from '../viewPathNotes';

/** The paths of view files that their type does not have, of the plugins that are being written and whose page of an object was opened in this window. Nothing where there is none. */
export function ViewPathNotes({ plugins }: { readonly plugins: PluginSource }) {
  const notes = useSyncExternalStore(onViewPathNotes, viewPathNotes);
  return notes.length === 0 ? null : <Notes notes={notes} plugins={plugins} />;
}

function Notes({ notes, plugins }: { readonly notes: readonly ViewPathNote[]; readonly plugins: PluginSource }) {
  const entries = useSyncExternalStore(plugins.subscribe, plugins.getSnapshot);
  return notes.map(({ plugin, type, paths }) => (
    <Notice key={`${plugin}\u0000${type}`} tone="warning" title={`${entries.find(({ id }) => id === plugin)?.name ?? plugin}: ${type} has no ${paths.join(', ')}`} data-ext-part="view-paths">
      The view file names a path that the schema of the type does not have.
    </Notice>
  ));
}
