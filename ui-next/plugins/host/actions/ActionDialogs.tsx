import { FormActions, Sheet, Stack, Text } from '@omniviewdev/kit';
import { useId, useSyncExternalStore } from 'react';
import { ActionParameters } from './ActionParameters';
import type { ActionRunner } from './run';
import styles from './ActionDialogs.module.css';

export function ActionDialogs({ runner, pluginName }: { readonly runner: ActionRunner; readonly pluginName?: (id: string) => string }) {
  const dialog = useSyncExternalStore(runner.subscribe, runner.getSnapshot);
  const messageId = useId();
  if (dialog === null) {
    return null;
  }

  if (dialog.kind === 'parameters') {
    return (
      <ActionParameters
        key={dialog.id}
        item={dialog.item}
        subject={dialog.subject}
        pluginName={pluginName?.(dialog.item.ref.target.pluginID)}
        validateInput={dialog.validateInput}
        preview={dialog.preview?.ask}
        autoPreview={dialog.preview?.auto}
        refused={dialog.refused}
        keep={dialog.keep}
        onSubmit={dialog.submit}
        onCancel={dialog.dismiss}
      />
    );
  }

  return (
    <Sheet
      key={dialog.id}
      title={dialog.kind === 'result' ? 'Action result' : 'Action failed'}
      meta={dialog.kind === 'result' ? dialog.label : undefined}
      size="narrow"
      describedBy={messageId}
      onClose={dialog.dismiss}
      footer={<FormActions cancel={{ label: 'Done', onSelect: dialog.dismiss }} autoFocus="cancel" />}
    >
      <Stack gap={8} align="stretch">
        <div id={messageId} role={dialog.kind === 'failure' ? 'alert' : undefined}><Text>{dialog.message}</Text></div>
        {dialog.kind === 'result' && dialog.text !== undefined ? <pre className={styles.result}>{dialog.text}</pre> : null}
      </Stack>
    </Sheet>
  );
}
