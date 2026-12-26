import { ConfirmDialog, Notice, Stack, Text, tip } from '@omniviewdev/kit';
import { useEffect, useSyncExternalStore } from 'react';
import { drawnText } from '../../../consent/words';
import type { ConnectionNames } from '../connectionName';
import { ActionPlace, useHeldType } from './ActionPlace';
import type { ActionDialog } from './run';
import { counted } from './counted';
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

/**
 * What a delete's dialog says from what the window holds. Before the host has asked: its title, and the text to type where the type's delete takes its contents, or where there are many. After: the count of many in
 * the plural that the page declares, where the host's title only counts them, as it is told no plural.
 */
function useHeldWords({ about: { items, many }, reading, question }: Question) {
  const [{ descriptor, ref: { target } }] = items;
  const count = items.length;
  const early = reading === true;
  const type = useHeldType(descriptor.connectionOwner ?? target.pluginID, target.route, early || count > 1 ? target.reference?.address.type : undefined);
  const plain = `Delete ${type === undefined ? `${String(count)} resources` : counted(count, type.displayName)}?`;
  const declared = many === undefined ? plain : `Delete ${String(count)} ${many}?`;
  if (!early) {
    return count > 1 && question.title === plain ? { title: declared, typedName: question.typedName } : undefined;
  }

  const name = target.reference?.address.id ?? '';
  const typed = count > MANY || type?.deletesContents === true ? (count > 1 ? String(count) : name) : undefined;
  return { title: count > 1 ? declared : ['Delete', type?.displayName, name].filter(Boolean).join(' ') + '?', typedName: typed };
}

/** A name cut in the middle to fit one line of a tip: what tells two apart is at its end as at its start. */
const oneLine = (name: string) => (name.length <= 36 ? name : `${name.slice(0, 20)}…${name.slice(-15)}`);

/** The host's question before a run: one small dialog. Nothing has run, and only its verb runs it. */
export function QuestionDialog({ dialog, names }: { readonly dialog: Question; readonly names: ConnectionNames | undefined }) {
  const { question, about: { items }, notice, mount } = dialog;
  const { message, dependents, label, destructive, given, warning, usedBy } = question;
  const users = (question.usedByNames ?? []).map(drawnText);
  const held = useHeldWords(dialog);
  const title = held?.title ?? question.title;
  const typedName = held === undefined ? question.typedName : held.typedName;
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
          {quiet === undefined && usedBy === undefined && !early ? null : (
            <div data-ov-dependents="" className={styles.consequences}>
              {quiet === undefined && usedBy !== undefined ? null : (
                <span className={styles.quiet} data-ov-clip=""><Text tone="muted">{quiet === undefined ? '\u00a0' : drawnText(quiet)}</Text></span>
              )}
              {/* Who it names is in the tip and the name: a press does nothing. */}
              {usedBy === undefined ? null : (
                <button type="button" tabIndex={0} className={styles.usedBy} aria-label={`${drawnText(usedBy)}: ${users.join(', ')}`} {...tip(users.map(oneLine).join('\n'), { side: 'top' })}>
                  <Text tone="muted">{drawnText(usedBy)}</Text>
                </button>
              )}
            </div>
          )}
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
