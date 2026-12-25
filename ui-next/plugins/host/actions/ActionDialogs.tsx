import { FormActions, KeyValue, Notice, Sheet, Stack, Text } from '@omniviewdev/kit';
import { lazy, Suspense, useId, useSyncExternalStore, type ReactNode } from 'react';
import type { ActionRunner } from './run';
import { actionTitle, drawnText, worded } from './title';
import type { ActionItemV1 } from './types';
import styles from './ActionDialogs.module.css';

// The form, its preview and its schema model load when the first form opens.
const ActionParameters = lazy(async () => import('./ActionParameters').then(module => ({ default: module.ActionParameters }),
  // A form that did not load says so and can be closed, which ends the run that waits for it.
  () => ({ default: ({ onCancel }: { readonly onCancel: () => void }) => (
    <Sheet title="Action parameters" size="narrow" onClose={onCancel} footer={<FormActions cancel={{ label: 'Cancel', onSelect: onCancel }} autoFocus="cancel" />}>
      <Notice tone="error" live="alert">The parameters cannot be shown.</Notice>
    </Sheet>
  ) })));

export function ActionDialogs({ runner, pluginName, where }: {
  readonly runner: ActionRunner;
  readonly pluginName?: (id: string) => string;
  /** Where an action's targets are, drawn in its dialogs (`ActionPlace`): the window's own, as the connections' names are. */
  readonly where?: (items: readonly ActionItemV1[]) => ReactNode;
}) {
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
          subject={dialog.about.subject}
          targets={dialog.about.items.length}
          where={where?.(dialog.about.items)}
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

  const { about } = dialog;
  const title = actionTitle(about.items[0], about.items.length, about.subject);
  return (
    <Sheet
      key={dialog.id}
      title={dialog.kind === 'result' ? title : `${title} failed`}
      size="narrow"
      describedBy={messageId}
      onClose={dialog.dismiss}
      footer={<FormActions cancel={{ label: 'Done', onSelect: dialog.dismiss }} autoFocus="cancel" />}
    >
      <Stack gap={8} align="stretch">
        {where?.(about.items)}
        <div id={messageId} role={dialog.kind === 'failure' ? 'alert' : undefined}><Text>{dialog.message}</Text></div>
        {dialog.kind === 'result' && dialog.text !== undefined ? <pre className={styles.result}>{dialog.text}</pre> : null}
        {dialog.kind === 'result' && dialog.facts !== undefined
          ? <KeyValue rows={dialog.facts.map(([key, value]) => ({ id: key, label: worded(key), value: value === undefined ? undefined : drawnText(value) }))} />
          : null}
      </Stack>
    </Sheet>
  );
}
