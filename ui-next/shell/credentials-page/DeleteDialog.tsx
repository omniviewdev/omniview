import { Notice } from '@omniviewdev/kit';
import { deleteRevocationsSaid, leasesOf, stakesOf } from './core/revocations';
import { deleteMessage, DELETE } from './core/words';
import type { Row } from './core/types';
import styles from './CredentialsPage.module.css';
import type { Revocations } from './store';
import { Question } from '../Question';

// The confirmation of the deletion of a credential: kit `ConfirmDialog`, danger tone, the credential named above the message. A credential that something uses (connections bound to it, issued credentials that read it) asks for its name to be typed before
// Delete works (the destructive tier); one that nothing uses is confirmed in one press. The page asks for a deletion here and nowhere else. A refusal of the host is said in the dialog, which stays. Under the message the dialog says what the host does about the leases that
// concern the credential, from the host's journal of the leases that are revoked: what it asks the issuer to revoke, and what it cannot revoke once the credential is gone (`core/revocations.ts`).

type DeleteDialogProps = {
  readonly row: Row;
  /** The leases of the issuers that revoke, as the page holds them. */
  readonly revocations: Revocations;
  /** The host is deleting: the dialog stays and cannot be dismissed. */
  readonly pending: boolean;
  /** Why the host could not, in words; absent until it said so. */
  readonly failure: string | undefined;
  readonly onConfirm: () => void;
  readonly onCancel: () => void;
};

export function DeleteDialog({
  row,
  revocations,
  pending,
  failure,
  onConfirm,
  onCancel,
}: DeleteDialogProps) {
  const used = row.usedBy.length > 0 || row.readBy.length > 0;
  const issued = row.kind === 'issued';
  const subject = { name: row.label, ...(row.kindWord === '' ? {} : { kind: row.kindWord }) };
  // The leases the deletion concerns: the ones an issued credential made, or, for a credential that issuers sign in with, the ones its readers made (once each, whatever number of inputs read it).
  const own = leasesOf(revocations.entries, row.id);
  const concerned = issued
    ? own
    : [...new Set(row.readBy.map((reader) => reader.credential))].flatMap((recipe) =>
        leasesOf(revocations.entries, recipe),
      );
  const said = deleteRevocationsSaid(issued, stakesOf(concerned, revocations.now()));
  const message = deleteMessage(issued, row.usedBy.length, row.readBy.length, own.length > 0);
  const details =
    said.length === 0 ? undefined : (
      <div className={styles.said} data-cu-part="delete-revocations">
        {said.map((line) => (
          <Notice key={line.text} tone={line.tone}>
            {line.text}
          </Notice>
        ))}
      </div>
    );
  const phase = pending ? 'pending' : undefined;
  return used ? (
    <Question
      of="credential"
      tier="destructive"
      tone="danger"
      icon="trash"
      title={DELETE.title}
      subject={subject}
      message={message}
      details={details}
      confirmLabel={DELETE.confirm}
      phase={phase}
      error={failure}
      data-cu-part="delete-dialog"
      onConfirm={onConfirm}
      onCancel={onCancel}
    />
  ) : (
    <Question
      of="credential"
      tone="danger"
      icon="trash"
      title={DELETE.title}
      subject={subject}
      message={message}
      details={details}
      confirmLabel={DELETE.confirm}
      phase={phase}
      error={failure}
      data-cu-part="delete-dialog"
      onConfirm={onConfirm}
      onCancel={onCancel}
    />
  );
}
