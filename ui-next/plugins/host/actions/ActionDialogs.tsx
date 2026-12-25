import { FormActions, KeyValue, Notice, Sheet, Stack, Text } from '@omniviewdev/kit';
import { lazy, Suspense, useId, useSyncExternalStore } from 'react';
import type { ActionRunner } from './run';
import { drawnText, worded } from './title';
import styles from './ActionDialogs.module.css';

// The form, its preview and its schema model load when the first form opens.
const ActionParameters = lazy(async () => import('./ActionParameters').then(module => ({ default: module.ActionParameters }),
  // A form that did not load says so and can be closed, which ends the run that waits for it.
  () => ({ default: ({ onCancel }: { readonly onCancel: () => void }) => (
    <Sheet title="Action parameters" size="narrow" onClose={onCancel} footer={<FormActions cancel={{ label: 'Cancel', onSelect: onCancel }} autoFocus="cancel" />}>
      <Notice tone="error" live="alert">The parameters cannot be shown.</Notice>
    </Sheet>
  ) })));

export function ActionDialogs({ runner, pluginName }: { readonly runner: ActionRunner; readonly pluginName?: (id: string) => string }) {
  const dialog = useSyncExternalStore(runner.subscribe, runner.getSnapshot);
  const messageId = useId();
  if (dialog === null) {
    return null;
  }

  if (dialog.kind === 'parameters') {
    return (
      <Suspense fallback={null}>
        <ActionParameters
          key={dialog.id}
          item={dialog.item}
          subject={dialog.subject}
          pluginName={pluginName?.(dialog.item.ref.target.pluginID)}
          validateInput={dialog.validateInput}
          preview={dialog.preview?.ask}
          autoPreview={dialog.preview?.auto}
          blocked={dialog.blocked}
          refused={dialog.refused}
          keep={dialog.keep}
          onEdit={dialog.edit}
          onSubmit={dialog.submit}
          onCancel={dialog.dismiss}
        />
      </Suspense>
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
        {dialog.kind === 'result' && dialog.facts !== undefined
          ? <KeyValue rows={dialog.facts.map(([key, value]) => ({ id: key, label: worded(key), value: value === undefined ? undefined : drawnText(value) }))} />
          : null}
      </Stack>
    </Sheet>
  );
}
