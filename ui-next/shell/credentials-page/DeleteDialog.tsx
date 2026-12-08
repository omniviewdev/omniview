import { ConfirmDialog } from '@omniviewdev/kit';
import { deleteMessage, DELETE } from './core/words';
import type { Row } from './core/types';

// The confirmation of the deletion of a credential: kit `ConfirmDialog`, danger tone, the credential named above the message. A credential that something uses (connections bound to it, issued credentials that read it) asks for its name to be typed before
// Delete works (the destructive tier); one that nothing uses is confirmed in one press. The page asks for a deletion here and nowhere else. A refusal of the host is said in the dialog, which stays.

type DeleteDialogProps = {
  readonly row: Row;
  /** The host is deleting: the dialog stays and cannot be dismissed. */
  readonly pending: boolean;
  /** Why the host could not, in words; absent until it said so. */
  readonly failure: string | undefined;
  readonly onConfirm: () => void;
  readonly onCancel: () => void;
};

export function DeleteDialog({ row, pending, failure, onConfirm, onCancel }: DeleteDialogProps) {
  const used = row.usedBy.length > 0 || row.readBy.length > 0;
  const subject = { name: row.label, ...(row.kindWord === '' ? {} : { kind: row.kindWord }) };
  const message = deleteMessage(row.kind === 'issued', row.usedBy.length, row.readBy.length);
  const phase = pending ? 'pending' : undefined;
  return used ? (
    <ConfirmDialog tier="destructive" tone="danger" icon="trash" title={DELETE.title} subject={subject} message={message} confirmLabel={DELETE.confirm} phase={phase} error={failure} data-cu-part="delete-dialog" onConfirm={onConfirm} onCancel={onCancel} />
  ) : (
    <ConfirmDialog tone="danger" icon="trash" title={DELETE.title} subject={subject} message={message} confirmLabel={DELETE.confirm} phase={phase} error={failure} data-cu-part="delete-dialog" onConfirm={onConfirm} onCancel={onCancel} />
  );
}
