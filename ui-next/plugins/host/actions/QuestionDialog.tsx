import { ConfirmDialog, Notice, Stack, Text, tip } from '@omniviewdev/kit';
import { useEffect, useSyncExternalStore } from 'react';
import { drawnText } from '../../../consent/words';
import type { ConnectionNames } from '../../../shell/connections/connectionName';
import { ActionPlace, useHeldKinds, useHeldType } from './ActionPlace';
import type { ActionDialog } from './run';
import { useUsers, type Users } from './useUsers';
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
const NOTHING: readonly never[] = [];

type Question = Extract<ActionDialog, { readonly kind: 'question' }>;

/**
 * What a delete's dialog says from what the window holds. Before the host has asked: its title, and the text to type where the type's delete takes its contents, or where there are many. After: the count of many in
 * the plural that the page declares, where the host's title only counts them, as it is told no plural.
 */
function useHeldWords({ about: { items, many }, reading, question }: Question) {
  const [
    {
      descriptor,
      ref: { target },
    },
  ] = items;
  const count = items.length;
  const early = reading === true;
  const type = useHeldType(
    descriptor.connectionOwner ?? target.pluginID,
    target.route,
    early || count > 1 ? target.reference?.address.type : undefined,
  );
  const plain = `Delete ${type === undefined ? `${String(count)} resources` : counted(count, type.displayName)}?`;
  const declared = many === undefined ? plain : `Delete ${String(count)} ${many}?`;
  if (!early) {
    return count > 1 && question.title === plain
      ? { title: declared, typedName: question.typedName }
      : undefined;
  }

  const name = target.reference?.address.id ?? '';
  const typed =
    count > MANY || type?.deletesContents === true ? (count > 1 ? String(count) : name) : undefined;
  return {
    title:
      count > 1 ? declared : ['Delete', type?.displayName, name].filter(Boolean).join(' ') + '?',
    typedName: typed,
  };
}

/** A name cut in the middle to fit one line of a tip: what tells two apart is at its end as at its start. */
const oneLine = (name: string) =>
  name.length <= 36 ? name : `${name.slice(0, 20)}…${name.slice(-15)}`;

/** The host's line where it has no count of the dependents (`dependentsLine`, backend). */
const DEPENDENTS_UNKNOWN = 'Dependents not known.';
/** The names a tip lists before it counts the rest. */
const TOLD = 10;

/** Who uses what is deleted, in the place that the dialog keeps for it from the start: that it is looked for, how many and who, or that it is not known. Nothing where nothing uses it. */
function UsedBy({ users }: { readonly users: Users }) {
  if (users.looking || users.names.length === 0) {
    const none = users.looking
      ? 'Looking for what uses it…'
      : users.more
        ? 'What uses it is not known.'
        : undefined;
    return none === undefined ? null : (
      <span>
        <Text tone="muted">{none}</Text>
      </span>
    );
  }

  const said = `Used by ${users.more ? 'at least ' : ''}${String(users.names.length)}`;
  const names = users.names.map(drawnText);
  const tipped =
    names.length > TOLD
      ? [...names.slice(0, TOLD).map(oneLine), `and ${String(names.length - TOLD)} more`]
      : names.map(oneLine);
  // Who it names is in the tip and the name: a press does nothing.
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.usedBy}
      aria-label={`${said}: ${names.join(', ')}`}
      {...tip(tipped.join('\n'), { side: 'top' })}
    >
      <Text tone="muted">{said}</Text>
    </button>
  );
}

/** The host's question before a run: one small dialog. Nothing has run, and only its verb runs it. */
export function QuestionDialog({
  dialog,
  names,
}: {
  readonly dialog: Question;
  readonly names: ConnectionNames | undefined;
}) {
  const { question, about, notice, mount } = dialog;
  const { items } = about;
  const { message, dependents, label, destructive, given, warning } = question;
  const held = useHeldWords(dialog);
  const title = held?.title ?? question.title;
  const typedName = held === undefined ? question.typedName : held.typedName;
  // A delete whose dialog is drawn before its question keeps a line for what goes with it, so that it arrives without a jump.
  const early = mount !== undefined;
  // One line of what goes with it; a second is kept quiet under it.
  const line = message ?? (early ? 'This cannot be undone.' : dependents);
  const goes = early || message !== undefined ? dependents : undefined;
  // A question that shows more than was pressed for starts again from Cancel.
  useEffect(() => {
    if (notice !== undefined) {
      document.querySelector<HTMLElement>('dialog [data-ov-part="cancel"]')?.focus();
    }
  }, [notice]);
  const hidden = useSyncExternalStore(followVisibility, isHidden);
  // Who uses what a delete is of is read beside its question, which waits for nothing of it; the yes is held to none of it.
  const [
    {
      descriptor,
      ref: { target },
    },
  ] = items;
  const kinds = useHeldKinds(descriptor.connectionOwner ?? target.pluginID, target.route);
  const deletes = about.deletes === true;
  const users = useUsers(deletes ? items : NOTHING, kinds);
  // Beside who uses it, that the dependents are not known would read as a denial of them.
  const quiet =
    goes === DEPENDENTS_UNKNOWN && !users.looking && users.names.length > 0 ? undefined : goes;
  const more = items.length - NAMED;
  return (
    <ConfirmDialog
      data-ov-question=""
      title={drawnText(title)}
      message={line === undefined ? undefined : drawnText(line)}
      confirmLabel={drawnText(label)}
      tone={destructive === true ? 'danger' : 'neutral'}
      typedName={typedName === '' ? undefined : typedName}
      busy={dialog.pressed}
      disabledReason={dialog.blocked ?? (hidden ? 'This window is hidden.' : undefined)}
      details={
        <Stack gap={8} align="stretch">
          {quiet === undefined && !deletes ? null : (
            <div
              data-ov-dependents=""
              role={deletes ? 'status' : undefined}
              className={styles.consequences}
            >
              {quiet === undefined ? null : (
                <span className={styles.quiet} data-ov-clip="">
                  <Text tone="muted">{drawnText(quiet)}</Text>
                </span>
              )}
              {deletes ? <UsedBy users={users} /> : null}
              {quiet === undefined &&
              deletes &&
              !users.looking &&
              users.names.length === 0 &&
              !users.more ? (
                <Text tone="muted">{'\u00a0'}</Text>
              ) : null}
            </div>
          )}
          {warning === undefined || warning === '' ? null : (
            <Notice tone="warning" live="alert">
              {drawnText(warning)}
            </Notice>
          )}
          {notice === undefined ? null : (
            <div role="status">
              <Text>{notice}</Text>
            </div>
          )}
          {items.length < 2 ? null : (
            <ul className={styles.targets}>
              {items.slice(0, NAMED).map(({ ref: { target } }) => {
                const id = target.reference?.address.id ?? '';
                return (
                  <li key={JSON.stringify(target.reference?.address)}>
                    <bdi>{drawnText(id)}</bdi>
                  </li>
                );
              })}
            </ul>
          )}
          {more > 0 ? <Text tone="muted">{`and ${String(more)} more`}</Text> : null}
          {given === undefined || given.length === 0 ? null : (
            <dl className={styles.given}>
              {given.map((one) => (
                <div key={one.name}>
                  <dt>
                    <Text tone="muted">
                      <bdi>{drawnText(one.label ?? one.name)}</bdi>
                    </Text>
                  </dt>
                  <dd>
                    <Text>
                      <bdi>{drawnText(one.value)}</bdi>
                    </Text>
                  </dd>
                </div>
              ))}
            </dl>
          )}
        </Stack>
      }
      place={names === undefined ? undefined : <ActionPlace items={items} names={names} />}
      onConfirm={() => {
        dialog.answer(true, typedName);
      }}
      onCancel={dialog.dismiss}
    />
  );
}
