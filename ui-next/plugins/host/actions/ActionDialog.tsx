import { FormActions, KeyValue, Notice, Text } from '@omniviewdev/kit';
import { useId } from 'react';
import type { ConnectionNames } from '../connectionName';
import { ActionParameters } from './ActionParameters';
import { ActionSheet } from './ActionPlace';
import type { ActionDialog as Dialog } from './run';
import { actionTitle, drawnText, worded } from './title';
import styles from './ActionDialogs.module.css';

export type ActionDialogProps = { readonly dialog: Dialog; readonly pluginName?: ((id: string) => string) | undefined; readonly names?: ConnectionNames | undefined };

/** What an action answered, or why it did not. */
function Outcome({ dialog, names }: { readonly dialog: Exclude<Dialog, { readonly kind: 'parameters' }>; readonly names: ConnectionNames | undefined }) {
  const messageId = useId();
  const { about } = dialog;
  const title = actionTitle(about.items[0], about.items.length, about.subject);
  const failed = dialog.kind === 'failure';
  return (
    <ActionSheet
      // "20 resources failed" reads as if they had been changed and each had failed: a batch's title does not say it, and its message does.
      title={failed && about.items.length === 1 ? `${title} failed` : title}
      items={about.items}
      names={names}
      describedBy={messageId}
      onClose={dialog.dismiss}
      footer={<FormActions cancel={{ label: 'Done', onSelect: dialog.dismiss }} autoFocus="cancel" />}
    >
      <div id={messageId}>{failed ? <Notice tone="error" live="alert">{dialog.message}</Notice> : <Text>{dialog.message}</Text>}</div>
      {dialog.kind === 'result' && dialog.facts === undefined && dialog.text !== undefined ? <pre className={styles.result}>{dialog.text}</pre> : null}
      {dialog.kind === 'result' && dialog.facts !== undefined
        ? <KeyValue rows={dialog.facts.map(([key, value]) => ({ id: key, label: worded(key), value: value === undefined ? undefined : drawnText(value) }))} />
        : null}
    </ActionSheet>
  );
}

/** Every dialog of an action: its form, and what came of it. One part, so that the outcome takes the form's place in the same commit. */
export function ActionDialog({ dialog, pluginName, names }: ActionDialogProps) {
  if (dialog.kind !== 'parameters') {
    return <Outcome key={dialog.id} dialog={dialog} names={names} />;
  }

  return (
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
  );
}
