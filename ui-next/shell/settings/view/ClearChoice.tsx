import { Chip, Text, type IdentityRef } from '@omniviewdev/kit';
import { CHOICE, CLEAR } from './historyWords';
import styles from './ClearChoice.module.css';
import { Question } from '../../Question';

// The warning of a choice about the clearing of a history, shown when a person makes it and not before. A choice to clear says what is deleted and that it cannot be undone, in two lines, and how many histories there are when the
// connection has more than one. A choice to stop says that the history is left partly deleted, in two, or that it is left as it was when nothing was deleted yet. The connection whose row was pressed is the subject, and every other
// connection that has the same history is a chip of the dialog, because the choice is for them too. A name is the plugin's to give, so two connections of a dialog that have the same name are told apart by their ids. Nothing is sent
// before the person confirms, and what is sent names exactly the connections the dialog showed.

/**
 * A connection as the dialog names it: the name its plugin gave it, and its id, which is what the host knows it by. `key` tells it from every other connection of every plugin. `gone` is true for a connection that was removed and whose
 * history the host keeps: its name is the one it had, which a connection that is there now may have as well, so the dialog marks it and says its id.
 */
export type ChoiceConnection = {
  readonly key: string;
  readonly name: string;
  readonly id: string;
  readonly gone: boolean;
  /** What stands for it, while it is there. */
  readonly identity?: IdentityRef | undefined;
};

export type ClearChoiceProps = {
  /** What the person chose: to clear the history, or to stop a clearing that cannot go on. */
  readonly kind: 'clear' | 'stop';
  /** The connection whose row was pressed. */
  readonly connection: ChoiceConnection;
  /** The id of its plugin. */
  readonly plugin: string;
  /** How many histories the connection has: a choice to clear says how many when there is more than one. */
  readonly histories: number;
  /** Whether the history has answered a step of the clearing: it may have deleted rows then, whatever it counted, and a stop leaves the history partly deleted. A stop of a clearing that has not begun leaves it as it was. */
  readonly begun: boolean;
  /** The other connections that have the same history: the choice is for them too. */
  readonly shared: readonly ChoiceConnection[];
  readonly saving: boolean;
  /** Why the choice could not be saved, in one line. The dialog stays open: the person tries again or leaves. */
  readonly error: string | undefined;
  readonly onConfirm: () => void;
  readonly onCancel: () => void;
};

/** A connection by its name, and by its id as well when another connection of the dialog has the same name, or when it was removed and its name is one it had. */
function labelOf(one: ChoiceConnection, all: readonly ChoiceConnection[]): string {
  const told = one.gone && one.name !== one.id;
  return told || all.some((other) => other.key !== one.key && other.name === one.name)
    ? `${one.name} (${one.id})`
    : one.name;
}

export function ClearChoice({
  kind,
  connection,
  plugin,
  histories,
  begun,
  shared,
  saving,
  error,
  onConfirm,
  onCancel,
}: ClearChoiceProps) {
  const all = [connection, ...shared];
  const stopping = kind === 'stop';
  const untouched = stopping && !begun;
  return (
    <Question
      of={{ plugin, key: connection.id, name: connection.name }}
      title={stopping ? CLEAR.stopDialog.title : CLEAR.dialog.title}
      icon={stopping ? 'archive' : 'eraser'}
      tone={stopping ? 'neutral' : 'danger'}
      subject={{
        name: labelOf(connection, all),
        identity: connection.identity,
        kind: connection.gone ? CHOICE.removedConnection : CHOICE.connection,
        meta: plugin,
      }}
      message={
        stopping
          ? untouched
            ? CLEAR.stopDialog.untouched
            : CLEAR.stopDialog.message
          : histories > 1
            ? CLEAR.dialog.many(histories)
            : CLEAR.dialog.message
      }
      details={
        <div className={styles.details}>
          {untouched ? null : (
            <Text as="p" tone="muted">
              {stopping ? CLEAR.stopDialog.stays : CLEAR.dialog.cannotUndo}
            </Text>
          )}
          {shared.length === 0 ? null : (
            <div
              className={styles.chips}
              role="group"
              aria-label={stopping ? CLEAR.alsoStops : CLEAR.also}
            >
              <Text variant="caption" tone="muted">
                {stopping ? CLEAR.alsoStops : CLEAR.also}
              </Text>
              {shared.map((one) => (
                <Chip
                  key={one.key}
                  icon={one.gone ? 'circle-dashed' : 'server'}
                  identity={one.identity}
                  tone="muted"
                  tip={one.gone ? CHOICE.removedConnection : undefined}
                >
                  {labelOf(one, all)}
                </Chip>
              ))}
            </div>
          )}
        </div>
      }
      confirmLabel={stopping ? CLEAR.stopDialog.confirm : CLEAR.dialog.confirm}
      busy={saving}
      error={error}
      onConfirm={onConfirm}
      onCancel={onCancel}
    />
  );
}
