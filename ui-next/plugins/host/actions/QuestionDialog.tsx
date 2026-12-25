import { ConfirmDialog, Stack, Text } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import { drawnText } from '../../../consent/words';
import type { ConnectionNames } from '../connectionName';
import { ActionPlace } from './ActionPlace';
import type { ActionDialog } from './run';
import styles from './ActionDialogs.module.css';

/** The most targets of a batch that the question names; the rest are counted. */
const NAMED = 5;

const followVisibility = (changed: () => void) => {
  document.addEventListener('visibilitychange', changed);
  return () => {
    document.removeEventListener('visibilitychange', changed);
  };
};

const isHidden = () => document.visibilityState === 'hidden';

type Question = Extract<ActionDialog, { readonly kind: 'question' }>;

/** The host's question before a run: one small dialog. Nothing has run, and only its verb runs it. */
export function QuestionDialog({ dialog, names }: { readonly dialog: Question; readonly names: ConnectionNames | undefined }) {
  const { question: { title, message, dependents, label, destructive, typedName, given }, about: { items } } = dialog;
  // One line of what goes with it; a second is kept quiet under it.
  const line = message ?? dependents;
  const quiet = message === undefined ? undefined : dependents;
  const hidden = useSyncExternalStore(followVisibility, isHidden);
  const more = items.length - NAMED;
  return (
    <ConfirmDialog
      title={drawnText(title)}
      message={line === undefined ? undefined : drawnText(line)}
      confirmLabel={drawnText(label)}
      tone={destructive === true ? 'danger' : 'neutral'}
      typedName={typedName === '' ? undefined : typedName}
      disabledReason={dialog.blocked ?? (hidden ? 'This window is hidden.' : undefined)}
      details={
        <Stack gap={8} align="stretch">
          {quiet === undefined ? null : <Text tone="muted">{drawnText(quiet)}</Text>}
          {items.length < 2 ? null : (
            <ul className={styles.targets}>
              {items.slice(0, NAMED).map(({ ref: { target } }) => {
                const id = target.reference?.address.id ?? '';
                return <li key={JSON.stringify(target.reference?.address)}><bdi>{drawnText(id)}</bdi></li>;
              })}
            </ul>
          )}
          {more > 0 ? <Text tone="muted">{`and ${String(more)} more`}</Text> : null}
          {given === undefined || given.length === 0 ? null : (
            <dl className={styles.given}>
              {given.map((one) => (
                <div key={one.name}>
                  <dt><Text tone="muted"><bdi>{drawnText(one.label ?? one.name)}</bdi></Text></dt>
                  <dd><Text><bdi>{drawnText(one.value)}</bdi></Text></dd>
                </div>
              ))}
            </dl>
          )}
          {names === undefined ? null : <ActionPlace items={items} names={names} />}
        </Stack>
      }
      onConfirm={() => {
        dialog.answer(true);
      }}
      onCancel={dialog.dismiss}
    />
  );
}
