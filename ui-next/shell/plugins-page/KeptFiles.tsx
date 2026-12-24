import { Button, Text } from '@omniviewdev/kit';
import { useState } from 'react';
import { ConfirmUninstall } from './ConfirmUninstall';
import type { KeptFiles as Kept } from './core/types';
import styles from './KeptFiles.module.css';

// What recoveries of interrupted installations set aside (`PluginManager.ListKeptPluginFiles`): where it is, and the person's way to delete it. Read with the first such folder.

export type KeptFilesProps = {
  readonly files: readonly Kept[];
  readonly nameOf: (id: string) => string;
  readonly onDelete: (id: string) => void;
};

export default function KeptFiles({ files, nameOf, onDelete }: KeptFilesProps) {
  const [asked, setAsked] = useState<string | null>(null);

  return (
    <section className={styles.kept} aria-label="Kept files" data-pl-part="kept">
      <Text as="p">Files were kept after an interrupted install. Omniview does not use them.</Text>
      {files.map(({ pluginID, folders }) => (
        <div key={pluginID} className={styles.plugin}>
          {folders?.map((folder) => <p key={folder} className={styles.folder}>{folder}</p>)}
          <Button onClick={() => {
            setAsked(pluginID);
          }}>{`Delete the files kept for ${nameOf(pluginID)}…`}</Button>
        </div>
      ))}
      {asked === null ? null : (
        <ConfirmUninstall
          words={{ title: `Delete the files kept for ${nameOf(asked)}?`, confirm: 'Delete', intro: 'They are removed from this computer and can\'t come back.', sections: [] }}
          version=""
          onConfirm={() => {
            setAsked(null);
            onDelete(asked);
          }}
          onCancel={() => {
            setAsked(null);
          }}
        />
      )}
    </section>
  );
}
