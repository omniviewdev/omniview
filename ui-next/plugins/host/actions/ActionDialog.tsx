import { FormActions, KeyValue, Notice, Text } from '@omniviewdev/kit';
import { useId } from 'react';
import type { ConnectionNames } from '../../../shell/connections/connectionName';
import { ActionParameters } from './ActionParameters';
import { ActionSheet, useActionTitle } from './ActionPlace';
import { QuestionDialog } from './QuestionDialog';
import type { ActionDialog as Dialog, ResultFacts } from './run';
import { drawnText, wordedKeys } from '../../../consent/words';
import styles from './ActionDialogs.module.css';

export type ActionDialogProps = {
  readonly dialog: Dialog;
  readonly pluginName?: ((id: string) => string) | undefined;
  readonly names?: ConnectionNames | undefined;
};

/** A result's text as it is drawn: its lines stay lines, and an empty text is said, since no value is another thing. */
function factValue(value: string) {
  return value === '' ? (
    <Text as="span" tone="muted">
      Empty
    </Text>
  ) : (
    <span className={styles.lines}>
      {value
        .split(/\r?\n/)
        .map((line) => drawnText(line.replaceAll('\t', ' ')))
        .join('\n')}
    </span>
  );
}

function factRows(facts: ResultFacts) {
  const labels = wordedKeys(facts.map(([key]) => key));
  return facts.map(([key, value], at) => ({
    id: key,
    label: labels[at],
    value: value === undefined ? undefined : factValue(value),
  }));
}

/** What an action answered, or why it did not. */
function Outcome({
  dialog,
  names,
}: {
  readonly dialog: Extract<Dialog, { readonly kind: 'result' | 'failure' }>;
  readonly names: ConnectionNames | undefined;
}) {
  const messageId = useId();
  const { about } = dialog;
  const title = useActionTitle(about.items, about.items.length, about.subject);
  const failed = dialog.kind === 'failure';
  return (
    <ActionSheet
      // "20 resources failed" reads as if they had been changed and each had failed: a batch's title does not say it, and its message does.
      title={failed && about.items.length === 1 ? `${title} failed` : title}
      items={about.items}
      names={names}
      describedBy={messageId}
      onClose={dialog.dismiss}
      footer={
        <FormActions cancel={{ label: 'Done', onSelect: dialog.dismiss }} autoFocus="cancel" />
      }
    >
      <div id={messageId}>
        {failed ? (
          <Notice tone="error" live="alert">
            {dialog.message}
          </Notice>
        ) : (
          <Text>{dialog.message}</Text>
        )}
      </div>
      {dialog.kind === 'result' && dialog.facts === undefined && dialog.text !== undefined ? (
        <pre className={styles.result}>{dialog.text}</pre>
      ) : null}
      {dialog.kind === 'result' && dialog.facts !== undefined ? (
        <KeyValue rows={factRows(dialog.facts)} />
      ) : null}
    </ActionSheet>
  );
}

/** The run of an action on chosen objects, from the press to its end. The host's question opens in its own window; closing this one stops the run. One line says where it is, so that the sheet stays as it is from one to the next. */
function planningSays({ asked, writing }: Extract<Dialog, { readonly kind: 'planning' }>): string {
  if (writing !== undefined) {
    return `Writing ${String(writing.at)} of ${String(writing.of)}…`;
  }

  return asked === true
    ? 'Waiting for your yes in the window that opened…'
    : 'Working out what would change…';
}

function Planning({
  dialog,
  names,
}: {
  readonly dialog: Extract<Dialog, { readonly kind: 'planning' }>;
  readonly names: ConnectionNames | undefined;
}) {
  const messageId = useId();
  const { about } = dialog;
  const title = useActionTitle(about.items, about.items.length, about.subject);
  return (
    <ActionSheet
      title={title}
      items={about.items}
      names={names}
      describedBy={messageId}
      onClose={dialog.dismiss}
      footer={
        <FormActions cancel={{ label: 'Cancel', onSelect: dialog.dismiss }} autoFocus="cancel" />
      }
    >
      <div id={messageId}>
        <Text>{dialog.stopping ? 'Cancelling…' : planningSays(dialog)}</Text>
      </div>
    </ActionSheet>
  );
}

/** Every dialog of an action: its form, the host's question, and what came of it. One part, so that the outcome takes the form's place in the same commit. */
export function ActionDialog({ dialog, pluginName, names }: ActionDialogProps) {
  if (dialog.kind === 'question') {
    // A new question starts clean: nothing typed for another one counts.
    return (
      <QuestionDialog key={dialog.mount ?? dialog.question.id} dialog={dialog} names={names} />
    );
  }

  if (dialog.kind === 'planning') {
    return <Planning key={dialog.id} dialog={dialog} names={names} />;
  }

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
      again={dialog.again}
      typed={dialog.draft}
      refused={dialog.refused}
      sending={dialog.sending}
      stops={dialog.stops}
      failure={dialog.failure}
      state={dialog.state}
      keep={dialog.keep}
      onEdit={dialog.edit}
      onSubmit={dialog.submit}
      onCancel={dialog.dismiss}
    />
  );
}
