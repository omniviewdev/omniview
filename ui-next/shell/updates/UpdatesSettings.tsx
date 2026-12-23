import { Button, Text } from '@omniviewdev/kit';
import { useContext, useEffect, useState, useSyncExternalStore } from 'react';
import { UpdatesContext } from './context';
import { createUpdates } from './store';
import type { UpdateClient } from './types';
import styles from './UpdatesDialog.module.css';
import { channelName, checkedLine, stateSentence } from './words';

/** The end of Settings' group of updates: where the app stands, and the way to the dialog. The Settings window has no shell, so there it follows the host itself and asks the main window. */
export function UpdatesSettings({ client }: { readonly client: UpdateClient }) {
  const shell = useContext(UpdatesContext);
  const [own] = useState(() => (shell === undefined ? createUpdates(client) : undefined));
  const updates = shell?.updates ?? own!;
  useEffect(() => own?.attach({ main: false }), [own]);
  const { status } = useSyncExternalStore(updates.subscribe, updates.getSnapshot);
  return (
    <div className={styles.settings}>
      {status === undefined ? null : (
        <>
          <Text>{`Omniview ${status.version} · ${channelName(status.channel)}`}</Text>
          {checkedLine(status) === '' ? null : <Text tone="muted">{checkedLine(status)}</Text>}
          <Text>{stateSentence(status)}</Text>
        </>
      )}
      <Button size="row" onClick={() => {
        shell?.leave();
        updates.request({ check: true });
      }}>Check for updates…</Button>
    </div>
  );
}
