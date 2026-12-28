import { Button, Text } from '@omniviewdev/kit';
import { useContext, useEffect, useState, useSyncExternalStore } from 'react';
import type { FormStore } from '../core/fields';
import { ChannelSwitch } from './ChannelSwitch';
import { UpdatesContext } from './context';
import { createUpdates, type Intent } from './store';
import type { UpdateClient } from './types';
import styles from './UpdatesDialog.module.css';
import { channelName, checkedLine, stateSentence } from './words';

/** The end of Settings' group of updates: where the app stands, and the way to the dialog. The Settings window has no shell, so there it follows the host itself and asks the main window. */
export function UpdatesSettings({
  client,
  form,
}: {
  readonly client: UpdateClient;
  readonly form: FormStore;
}) {
  const shell = useContext(UpdatesContext);
  const [own] = useState(() => (shell === undefined ? createUpdates(client) : undefined));
  const updates = shell?.updates ?? own!;
  useEffect(() => own?.attach({ main: false }), [own]);
  const { status } = useSyncExternalStore(updates.subscribe, updates.getSnapshot);
  const show = (intent: Intent): void => {
    shell?.leave();
    updates.request(intent);
  };

  return (
    <div className={styles.settings}>
      {status === undefined ? null : (
        <>
          <Text>{`Omniview ${status.version} · ${channelName(status.channel)}`}</Text>
          {checkedLine(status) === '' ? null : <Text tone="muted">{checkedLine(status)}</Text>}
          <Text>{stateSentence(status)}</Text>
        </>
      )}
      <Button
        size="row"
        onClick={() => {
          show({ check: true });
        }}
      >
        Check for updates…
      </Button>
      {status === undefined || status.state === 'unconfigured' ? null : (
        <ChannelSwitch
          client={client}
          status={status}
          form={form}
          onShow={() => {
            show({});
          }}
        />
      )}
    </div>
  );
}
