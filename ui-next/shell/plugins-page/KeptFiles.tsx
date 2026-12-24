import { Button, Text } from '@omniviewdev/kit';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import type { EventSource } from '../../plugins/host/lifecycle';
import { useNotices } from '../notices/context';
import { ConfirmUninstall } from './ConfirmUninstall';
import { KEPT_FILES, useKeptFiles, type KeptSource } from './keptSource';
import styles from './KeptFiles.module.css';

// What recoveries of interrupted installations set aside (`PluginManager.ListKeptPluginFiles`): where it is, and the person's way to delete it.

export type { KeptSource };

export type KeptFilesProps = {
  readonly source: KeptSource;
  readonly events: EventSource;
  readonly nameOf: (id: string) => string;
};

// The host's events after which what a recovery kept may be other than it was.
const CHANGES = ['plugin/inventory_changed', 'plugin/unloaded'] as const;

export default function KeptFiles({ source, events, nameOf }: KeptFilesProps) {
  const files = useKeptFiles(source);
  const queryClient = useQueryClient();
  const { store } = useNotices();
  const [asked, setAsked] = useState<string | null>(null);
  useEffect(() => {
    const stops = CHANGES.map((name) => events.On(name, () => {
      void queryClient.invalidateQueries({ queryKey: KEPT_FILES });
    }));
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  }, [events, queryClient]);
  const remove = useMutation({
    mutationFn: async (pluginID: string) => source.remove(pluginID),
    onSettled: async () => queryClient.invalidateQueries({ queryKey: KEPT_FILES }),
    onError: () => {
      store.notify({ severity: 'error', title: 'Couldn’t delete the kept files', detail: 'Some of them may be left. Try again.', initiator: 'user' });
    },
  });

  if (files.length === 0) {
    return null;
  }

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
            remove.mutate(asked);
          }}
          onCancel={() => {
            setAsked(null);
          }}
        />
      )}
    </section>
  );
}
