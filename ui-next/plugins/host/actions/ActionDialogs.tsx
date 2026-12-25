import { FormActions, Notice, Sheet, Text } from '@omniviewdev/kit';
import { lazy, Suspense, useId, useSyncExternalStore } from 'react';
import type { ConnectionNames } from '../connectionName';
import { ActionSheet } from './ActionPlace';
import type { ActionRunner } from './run';
import { actionTitle } from './title';
import styles from './ActionDialogs.module.css';

// The form, its preview and its schema model load when the first form opens.
const ActionParameters = lazy(async () => import('./ActionParameters').then(module => ({ default: module.ActionParameters }),
  // A form that did not load says so and can be closed, which ends the run that waits for it.
  () => ({ default: ({ onCancel }: { readonly onCancel: () => void }) => (
    <Sheet title="Action parameters" size="narrow" onClose={onCancel} footer={<FormActions cancel={{ label: 'Cancel', onSelect: onCancel }} autoFocus="cancel" />}>
      <Notice tone="error" live="alert">The parameters cannot be shown.</Notice>
    </Sheet>
  ) })));

export function ActionDialogs({ runner, pluginName, names }: {
  readonly runner: ActionRunner;
  readonly pluginName?: (id: string) => string;
  /** The window's names of its connections: what says in each dialog where its action runs (`ActionPlace`). */
  readonly names?: ConnectionNames;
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
          items={dialog.about.items}
          names={names}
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
  const failed = dialog.kind === 'failure';
  return (
    <ActionSheet
      key={dialog.id}
      // "20 resources failed" reads as if they had been changed and each had failed: a batch's title does not say it, and its message does.
      title={failed && about.items.length === 1 ? `${title} failed` : title}
      items={about.items}
      names={names}
      describedBy={messageId}
      onClose={dialog.dismiss}
      footer={<FormActions cancel={{ label: 'Done', onSelect: dialog.dismiss }} autoFocus="cancel" />}
    >
      <div id={messageId}>{failed ? <Notice tone="error" live="alert">{dialog.message}</Notice> : <Text>{dialog.message}</Text>}</div>
      {dialog.kind === 'result' && dialog.text !== undefined ? <pre className={styles.result}>{dialog.text}</pre> : null}
    </ActionSheet>
  );
}
