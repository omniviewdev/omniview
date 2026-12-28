import { SectionCard } from '@omniviewdev/kit';
import { typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import {
  lazy,
  Suspense,
  useState,
  useSyncExternalStore,
  type ComponentProps,
  type ComponentType,
} from 'react';
import type { ConnectionsStore } from '../../plugins/host/connections';
import type { PluginSource } from '../../plugins/host/context/contributions';
import { claimsDetail } from './claims';
import type { ViewFiles } from './viewFiles';
import { onViewPathNotes, viewPathNotes } from './viewPathNotes';
import styles from './ExtensionsCard.module.css';
import type ViewTypesView from './ViewTypes';
import type { Unserved } from './ViewTypes';

// A chunk of its own: only the page of a plugin in development asks its connections.
const ViewTypes = lazy<ComponentType<ComponentProps<typeof ViewTypesView>>>(async () =>
  import('./ViewTypes').catch(() => ({ default: () => null })),
);
const NONE: readonly Unserved[] = [];

// All that is wrong with a plugin's view files, on its page of the Plugins page: what the host refused, with the file, the line, the place in it and what to write, and a view of a type that the plugin draws a page for itself. Of a plugin in development also a type
// that no open connection has, and a path that the schema of its type does not have, once a page of an object of the type was opened. Nothing is drawn for a plugin with none of it.
export function ViewFilesCard({
  files,
  id,
  plugins,
  connections,
}: {
  readonly files: () => ViewFiles;
  readonly id: string;
  readonly plugins: PluginSource;
  readonly connections?: ConnectionsStore | undefined;
}) {
  const held = files();
  const listing = useSyncExternalStore(held.subscribe, held.getSnapshot);
  const entry = useSyncExternalStore(plugins.subscribe, plugins.getSnapshot).find(
    (one) => one.id === id,
  );
  const notes = useSyncExternalStore(onViewPathNotes, viewPathNotes);
  const [unserved, setUnserved] = useState(NONE);
  const pages = entry?.phase === 'ready' ? entry.contribution.pages : undefined;
  const asked =
    entry?.dev === true &&
    connections !== undefined &&
    listing?.views.some((view) => view.plugin === id) === true;
  const found = [
    ...(listing?.refused?.filter((one) => one.plugin === id) ?? []),
    ...(
      listing?.views?.filter(
        (view) =>
          view.plugin === id &&
          pages !== undefined &&
          claimsDetail(pages, typeVisualKey(view.provider, view.type)),
      ) ?? []
    ).map((view) => ({
      file: view.type,
      line: undefined,
      path: undefined,
      message: 'The plugin draws this type with a page of its own, so its view file is not used.',
      hint: undefined,
    })),
    ...(asked ? unserved : NONE).map(({ type, words }) => ({
      file: type,
      line: undefined,
      path: undefined,
      message: 'No open connection has the type that the view file names.',
      hint: words,
    })),
    ...notes
      .filter((note) => note.plugin === id)
      .map(({ type, paths }) => ({
        file: type,
        line: undefined,
        path: paths.join(', '),
        message: 'The view file names a path that the schema of the type does not have.',
        hint: undefined,
      })),
  ];

  return (
    <>
      {asked && listing !== undefined ? (
        <Suspense>
          <ViewTypes
            connections={connections}
            plugin={id}
            views={listing.views}
            told={setUnserved}
          />
        </Suspense>
      ) : null}
      {found.length === 0 ? null : (
        <section aria-label="View files" data-pl-part="view-files">
          <SectionCard title="Problems of view files" level={3} pad>
            <ul className={styles.list}>
              {found.map(({ file, line, path, message, hint }) => (
                <li
                  key={`${file ?? ''}:${String(line ?? 0)}:${path ?? ''}:${message}`}
                  className={styles.item}
                  data-ov-selectable
                >
                  {file === undefined ? null : (
                    <span className={styles.name}>
                      {line === undefined ? file : `${file}:${String(line)}`}
                    </span>
                  )}
                  {path === undefined ? null : <span className={styles.detail}>{path}</span>}
                  <span className={styles.name}>{message}</span>
                  {hint === undefined ? null : <span className={styles.detail}>{hint}</span>}
                </li>
              ))}
            </ul>
          </SectionCard>
        </section>
      )}
    </>
  );
}
