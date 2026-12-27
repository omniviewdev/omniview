import { SectionCard } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { ViewFiles } from '../../plugins/host/viewFiles';
import styles from './ExtensionsCard.module.css';

// What the host refused of a plugin's view files, on its page of the Plugins page: the file, the line, the place in it and what to write. Nothing is drawn for a plugin whose files are all taken.
export function ViewFilesCard({ files, id }: { readonly files: () => ViewFiles; readonly id: string }) {
  const held = files();
  const listing = useSyncExternalStore(held.subscribe, held.getSnapshot);
  const refused = listing?.refused?.filter((one) => one.plugin === id) ?? [];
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
