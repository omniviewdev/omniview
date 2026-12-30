import { Question } from '../../../shell/Question';

/** Asks before a sheet closes over what was typed in it. `unanswered`: a change was sent and has no answer, so it may be made all the same, and this says what. */
export function CloseQuestion({
  unanswered,
  onConfirm,
  onCancel,
}: {
  readonly unanswered: string | undefined;
  readonly onConfirm: () => void;
  readonly onCancel: () => void;
}) {
  return (
    <Question
      of="draft"
      {...(unanswered === undefined
        ? { title: 'Discard changes', message: '', confirmLabel: 'Discard' }
        : {
            title: 'Close without an answer',
            message: `The host has not answered. ${unanswered}`,
            confirmLabel: 'Close anyway',
          })}
      tone="danger"
      onConfirm={onConfirm}
      onCancel={onCancel}
    />
  );
}
