import { ConfirmDialog } from '@omniviewdev/kit';
import { RESET } from './core/words';

// The confirmation of the reset of the credential store: kit `ConfirmDialog`, destructive tier, the phrase typed before Reset works, one line of what it erases. The reset is asked for here and nowhere else: the page's only path to `store.reset` is this
// dialog's confirm command (or Enter in its field once the phrase matches). It says nothing of how the reset ended: the main area does (`StatePanel`).

type ResetDialogProps = {
  /** The reset is running: the dialog stays and cannot be dismissed. */
  readonly pending: boolean;
  readonly onConfirm: () => void;
  readonly onCancel: () => void;
};

export function ResetDialog({ pending, onConfirm, onCancel }: ResetDialogProps) {
  return (
    <ConfirmDialog
      tier="destructive"
      tone="danger"
      icon="triangle-alert"
      title={RESET.title}
      subject={{ name: RESET.phrase }}
      message={RESET.message}
      confirmLabel={RESET.confirm}
      phase={pending ? 'pending' : undefined}
      data-cu-part="reset-dialog"
      onConfirm={onConfirm}
      onCancel={onCancel}
    />
  );
}
