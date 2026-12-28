import { Button, Text } from '@omniviewdev/kit';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import type { EventSource } from '../../plugins/loader/lifecycle';
import { useNotices } from '../notices/context';
import { ConfirmUninstall } from './ConfirmUninstall';
import { KEPT_FILES, useKeptFiles, type KeptSource } from './keptSource';
import styles from './KeptFiles.module.css';

// What recoveries of interrupted installations set aside (`PluginManager.ListKeptPluginFiles`): where it is, and the person's way to delete it.

export type { KeptSource };

export type KeptFilesProps = {
  readonly source: KeptSource;
  readonly events: EventSource;
  /** The name of a plugin that is listed; one that is not is called as its kept package says, or by its id. */
  readonly nameOf: (id: string) => string | undefined;
};

// The host's events after which what a recovery kept may be other than it was.
const CHANGES = ['plugin/inventory_changed', 'plugin/unloaded'] as const;

// One plugin's folders. They go when they are deleted, and the button that had the focus with them: the focus goes to the list.
function KeptPlugin({ children }: { readonly children: ReactNode }) {
  const entry = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const element = entry.current;
    return () => {
      if (element === null || !element.contains(element.ownerDocument.activeElement)) {
        return;
      }

      const list = element.closest<HTMLElement>('[data-pl-part="list"]');
      queueMicrotask(() => {
        if (
          list?.isConnected === true &&
          list.ownerDocument.activeElement === list.ownerDocument.body
        ) {
          (
            list.querySelector<HTMLElement>('[data-pl-part="row"][aria-current="true"]') ??
            list.querySelector<HTMLElement>('[data-pl-part="row"], button')
          )?.focus();
        }
      });
    };
  }, []);
  return (
    <div ref={entry} className={styles.plugin}>
      {children}
    </div>
  );
}

export default function KeptFiles({ source, events, nameOf }: KeptFilesProps) {
  const files = useKeptFiles(source) ?? [];
  const queryClient = useQueryClient();
  const { store } = useNotices();
  const [asked, setAsked] = useState<string | null>(null);
  useEffect(() => {
    const stops = CHANGES.map((name) =>
      events.On(name, () => {
        void queryClient.invalidateQueries({ queryKey: KEPT_FILES });
      }),
    );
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
      store.notify({
        severity: 'error',
        title: 'Couldn’t delete the kept files',
        detail: 'Some of them may be left. Try again.',
        initiator: 'user',
      });
    },
  });

  const called = (id: string): string =>
    nameOf(id) ?? files.find((kept) => kept.pluginID === id)?.name ?? id;

  if (files.length === 0) {
    return null;
  }

  return (
    <section className={styles.kept} aria-label="Kept files" data-pl-part="kept">
      <Text as="p">Files were kept after an interrupted install. Omniview does not use them.</Text>
      {files.map(({ pluginID, folders }) => (
        <KeptPlugin key={pluginID}>
          {folders?.map((folder) => (
            <p key={folder} className={styles.folder}>
              {folder}
            </p>
          ))}
          <Button
            onClick={() => {
              setAsked(pluginID);
            }}
          >{`Delete the files kept for ${called(pluginID)}…`}</Button>
        </KeptPlugin>
      ))}
      {asked === null ? null : (
        <ConfirmUninstall
          words={{
            title: `Delete the files kept for ${called(asked)}?`,
            confirm: 'Delete',
            intro: "They are removed from this computer and can't come back.",
            sections: [],
          }}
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
