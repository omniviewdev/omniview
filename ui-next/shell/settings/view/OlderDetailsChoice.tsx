import { Chip, Text, type IdentityRef } from '@omniviewdev/kit';
import type {
  GraphHistoryConnectionOlderDetails,
  GraphHistoryOlderDetails,
} from '@omniviewdev/runtime/models';
import { CHOICE } from './historyWords';
import styles from './OlderDetailsChoice.module.css';
import { Question } from '../../Question';

// The warning of a choice about older details, shown when a person makes it and not before: what removing deletes and what stays, that keeping leaves the older details readable, and what stopping keeps. Nothing is sent before the person
// confirms, and the types the choice is for (and the other connections whose history it is) are the chips of the dialog, so that the person confirms exactly what the row showed.

/** What a person chose to do about the older details of some types of a connection. `stop` is a keeping too: it stops a removal that is under way and keeps what is not removed yet. */
export type Choice = {
  readonly kind: 'remove' | 'keep' | 'stop';
  readonly entry: GraphHistoryConnectionOlderDetails;
  readonly types: readonly GraphHistoryOlderDetails[];
};

export type OlderDetailsChoiceProps = {
  readonly choice: Choice;
  readonly connection: IdentityRef;
  /** The other connections whose history this is: a choice is for them too. */
  readonly shared: readonly IdentityRef[];
  readonly saving: boolean;
  /** Why the choice could not be saved, in one line. The dialog stays open: the person tries again or leaves. */
  readonly error: string | undefined;
  readonly onConfirm: () => void;
  readonly onCancel: () => void;
};

export function OlderDetailsChoice({
  choice,
  connection,
  shared,
  saving,
  error,
  onConfirm,
  onCancel,
}: OlderDetailsChoiceProps) {
  const words = CHOICE[choice.kind];
  const removed = choice.types.reduce((sum, { removed: n }) => sum + n, 0);
  // Stopping a removal that has removed nothing has nothing that stays removed to say.
  const stays = choice.kind === 'stop' && removed === 0 ? undefined : words.stays;
  return (
    <Question
      of={{ plugin: choice.entry.pluginID, key: choice.entry.connection, name: connection.name }}
      title={words.title}
      icon={choice.kind === 'remove' ? 'eraser' : 'archive'}
      tone={choice.kind === 'remove' ? 'danger' : 'neutral'}
      subject={{
        name: connection.name,
        identity: connection,
        kind: CHOICE.connection,
        meta: choice.entry.pluginID,
      }}
      message={words.message}
      details={
        <div className={styles.details}>
          {stays === undefined ? null : (
            <Text as="p" tone="muted">
              {stays}
            </Text>
          )}
          <div
            className={styles.chips}
            role="group"
            aria-label={choice.types.map(({ name }) => name).join(', ')}
          >
            {choice.types.map(({ type, name }) => (
              <Chip key={type} icon="shield" tone="neutral">
                {name}
              </Chip>
            ))}
          </div>
          {shared.length === 0 ? null : (
            <div className={styles.chips} role="group" aria-label={CHOICE.also}>
              <Text variant="caption" tone="muted">
                {CHOICE.also}
              </Text>
              {shared.map((one) => (
                <Chip key={one.visual} identity={one} tone="muted">
                  {one.name}
                </Chip>
              ))}
            </div>
          )}
        </div>
      }
      confirmLabel={words.confirm}
      busy={saving}
      error={error}
      onConfirm={onConfirm}
      onCancel={onCancel}
    />
  );
}
