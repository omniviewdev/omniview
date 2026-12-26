import { ConfirmDialog, Notice, Stack, Text } from '@omniviewdev/kit';
import { useEffect, useSyncExternalStore } from 'react';
import { drawnText } from '../../../consent/words';
import type { ConnectionNames } from '../connectionName';
import { ActionPlace, useHeldType } from './ActionPlace';
import type { ActionDialog } from './run';
import styles from './ActionDialogs.module.css';

/** The most targets of a batch that the question names; the rest are counted. */
const NAMED = 5;
/** The most targets that are deleted with nothing typed, as the host holds it. */
const MANY = 20;

const followVisibility = (changed: () => void) => {
  document.addEventListener('visibilitychange', changed);
  return () => {
    document.removeEventListener('visibilitychange', changed);
  };
};

const isHidden = () => document.visibilityState === 'hidden';

type Question = Extract<ActionDialog, { readonly kind: 'question' }>;

/** The English plural of a type's display name, as the host's question says it (`plural`, backend). */
const plural = (noun: string): string => (/(?:s|x|ch|sh)$/i.test(noun) ? `${noun}es` : /[^aeiou]y$/i.test(noun) ? `${noun.slice(0, -1)}ies` : `${noun}s`);

/** What a delete's dialog says before the host has asked, from what the window holds: its title, and the text to type where the type's delete takes its contents, or where there are many. */
function useReading({ about: { items }, reading }: Question) {
  const [{ descriptor, ref: { target } }] = items;
  const type = useHeldType(descriptor.connectionOwner ?? target.pluginID, target.route, reading === true ? target.reference?.address.type : undefined);
  if (reading !== true) {
    return undefined;
  }

  const count = items.length;
  const name = target.reference?.address.id ?? '';
  const typed = count > MANY || type?.deletesContents === true ? (count > 1 ? String(count) : name) : undefined;
  return { title: count > 1 ? `Delete ${String(count)} ${type === undefined ? 'resources' : plural(type.displayName)}?` : ['Delete', type?.displayName, name].filter(Boolean).join(' ') + '?', typedName: typed };
}

/** The host's question before a run: one small dialog. Nothing has run, and only its verb runs it. */
export function QuestionDialog({ dialog, names }: { readonly dialog: Question; readonly names: ConnectionNames | undefined }) {
  const { question, about: { items }, notice, mount } = dialog;
  const { message, dependents, label, destructive, given, warning } = question;
  const reading = useReading(dialog);
  const title = reading?.title ?? question.title;
  const typedName = reading === undefined ? question.typedName : reading.typedName;
  // A delete whose dialog is drawn before its question keeps a line for what goes with it, so that it arrives without a jump.
  const early = mount !== undefined;
  // One line of what goes with it; a second is kept quiet under it.
  const line = message ?? (early ? 'This cannot be undone.' : dependents);
  const quiet = early || message !== undefined ? dependents : undefined;
  // A question that shows more than was pressed for starts again from Cancel.
  useEffect(() => {
    if (notice !== undefined) {
      document.querySelector<HTMLElement>('dialog [data-ov-part="cancel"]')?.focus();
    }
  }, [notice]);
  const hidden = useSyncExternalStore(followVisibility, isHidden);
  const more = items.length - NAMED;
  return (
    <ConfirmDialog
      title={drawnText(title)}
      message={line === undefined ? undefined : drawnText(line)}
      confirmLabel={drawnText(label)}
      tone={destructive === true ? 'danger' : 'neutral'}
      typedName={typedName === '' ? undefined : typedName}
      busy={dialog.pressed}
      disabledReason={dialog.blocked ?? (hidden ? 'This window is hidden.' : undefined)}
      details={
        <Stack gap={8} align="stretch">
          {quiet === undefined && !early ? null : <div data-ov-dependents=""><Text tone="muted">{quiet === undefined ? '\u00a0' : drawnText(quiet)}</Text></div>}
          {warning === undefined || warning === '' ? null : <Notice tone="warning" live="alert">{drawnText(warning)}</Notice>}
          {notice === undefined ? null : <div role="status"><Text>{notice}</Text></div>}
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
        dialog.answer(true, typedName);
      }}
      onCancel={dialog.dismiss}
    />
  );
}
