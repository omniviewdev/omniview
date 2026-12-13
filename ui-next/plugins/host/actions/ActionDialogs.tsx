import { FormActions, Sheet, Stack, Text } from '@omniviewdev/kit';
import { useId, useSyncExternalStore } from 'react';
import { ActionParameters } from './ActionParameters';
import type { ActionRunner } from './run';
import styles from './ActionDialogs.module.css';

export function ActionDialogs({ runner }: { readonly runner: ActionRunner }) {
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
        validateInput={dialog.validateInput}
        onSubmit={dialog.submit}
        onCancel={dialog.dismiss}
      />
    );
  }

  if (dialog.kind === 'running') {
    const { dismiss } = dialog;
    return (
      <Sheet
        key={dialog.id}
        title="Running action"
        meta={dialog.label}
        size="narrow"
        describedBy={messageId}
        onClose={dismiss ?? ignoreClose}
        closeDisabledReason={dismiss === undefined ? 'Waiting for the host' : undefined}
        footer={dismiss === undefined ? undefined : <FormActions cancel={{ label: 'Cancel', onSelect: dismiss }} autoFocus="cancel" />}
      >
        <div id={messageId} role="status"><Text>Waiting for the host.</Text></div>
      </Sheet>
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

function ignoreClose(): void {
  // The native action broker owns any pending decision for a tracked dispatch.
}
