import { SectionCard } from '@omniviewdev/kit';
import { typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { useSyncExternalStore } from 'react';
import type { PluginSource } from '../../plugins/host/contributions';
import { claimsDetail } from '../../plugins/host/schemaPages/claims';
import type { ViewFiles } from '../../plugins/host/viewFiles';
import styles from './ExtensionsCard.module.css';

// What the host does not use of a plugin's view files, on its page of the Plugins page: what it refused, with the file, the line, the place in it and what to write, and a view of a type that the plugin draws a page for itself. Nothing is drawn for a
// plugin whose files are all used.
export function ViewFilesCard({ files, id, plugins }: { readonly files: () => ViewFiles; readonly id: string; readonly plugins: PluginSource }) {
  const held = files();
  const listing = useSyncExternalStore(held.subscribe, held.getSnapshot);
  const entry = useSyncExternalStore(plugins.subscribe, plugins.getSnapshot).find((one) => one.id === id);
  const pages = entry?.phase === 'ready' ? entry.contribution.pages : undefined;
  const refused = [
    ...(listing?.refused?.filter((one) => one.plugin === id) ?? []),
    ...(listing?.views?.filter((view) => view.plugin === id && pages !== undefined && claimsDetail(pages, typeVisualKey(view.provider, view.type))) ?? [])
      .map((view) => ({ file: view.type, line: undefined, path: undefined, message: 'The plugin draws this type with a page of its own, so its view file is not used.', hint: undefined })),
  ];
  if (refused.length === 0) {
    return null;
  }

  return (
    <section aria-label="View files" data-pl-part="view-files">
      <SectionCard title="View files that are not used" level={3} pad>
        <ul className={styles.list}>
          {refused.map(({ file, line, path, message, hint }) => (
            <li key={`${file ?? ''}:${String(line ?? 0)}:${path ?? ''}:${message}`} className={styles.item} data-ov-selectable>
              {file === undefined ? null : <span className={styles.name}>{line === undefined ? file : `${file}:${String(line)}`}</span>}
              {path === undefined ? null : <span className={styles.detail}>{path}</span>}
              <span className={styles.name}>{message}</span>
              {hint === undefined ? null : <span className={styles.detail}>{hint}</span>}
            </li>
          ))}
        </ul>
      </SectionCard>
    </section>
  );
}
