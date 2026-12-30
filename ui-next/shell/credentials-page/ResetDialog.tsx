import { Notice } from '@omniviewdev/kit';
import { resetRevocationsSaid, stakesOf } from './core/revocations';
import { RESET } from './core/words';
import styles from './CredentialsPage.module.css';
import type { Revocations } from './store';
import { Question } from '../Question';

// The confirmation of the reset of the credential store: kit `ConfirmDialog`, destructive tier, the phrase typed before Reset works, one line of what it erases. The reset is asked for here and nowhere else: the page's only path to `store.reset` is this
// dialog's confirm command (or Enter in its field once the phrase matches). It says nothing of how the reset ended: the main area does (`StatePanel`). Under the line it says what the host does about the leases that are revoked, from the host's journal: what it
// asks the issuers to revoke first, and what it cannot revoke once the store is erased (`core/revocations.ts`).

type ResetDialogProps = {
  /** The leases of the issuers that revoke, as the page holds them: what it read while the store could be used, or none. */
  readonly revocations: Revocations;
  /** The store can be used: the host can sign in to the issuers, and asks them first. Where it cannot (a reset is offered only where it cannot), nothing can be revoked before the store is erased. */
  readonly usable: boolean;
  /** The reset is running: the dialog stays and cannot be dismissed. */
  readonly pending: boolean;
  readonly onConfirm: () => void;
  readonly onCancel: () => void;
};

export function ResetDialog({
  revocations,
  usable,
  pending,
  onConfirm,
  onCancel,
}: ResetDialogProps) {
  const said = resetRevocationsSaid(stakesOf(revocations.entries, revocations.now()), usable);
  return (
    <Question
      of="credential store"
      tier="destructive"
      tone="danger"
      icon="triangle-alert"
      title={RESET.title}
      subject={{ name: RESET.phrase }}
      message={RESET.message}
      details={
        said.length === 0 ? undefined : (
          <div className={styles.said} data-cu-part="reset-revocations">
            {said.map((line) => (
              <Notice key={line.text} tone={line.tone}>
                {line.text}
              </Notice>
            ))}
          </div>
        )
      }
      confirmLabel={RESET.confirm}
      phase={pending ? 'pending' : undefined}
      data-cu-part="reset-dialog"
      onConfirm={onConfirm}
      onCancel={onCancel}
    />
  );
}
