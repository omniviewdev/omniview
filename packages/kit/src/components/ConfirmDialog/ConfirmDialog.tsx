import { useId, useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IdentityRef } from '../../shared/identityRef';
import { Avatar } from '../Avatar';
import type { ButtonTone } from '../Button';
import { Field } from '../Field';
import { FormActions } from '../FormActions';
import { Icon, type IconName } from '../Icon';
import { Sheet } from '../Sheet';
import { Status, type StatusRefinement, type StatusRole } from '../Status';
import { TextInput } from '../TextInput';
import styles from './ConfirmDialog.module.css';

/** The object the action is on: what it is called, what it is, and what state it is in. */
export type ConfirmSubject = {
  /** Its name, in bold. With the destructive tier it is the text to type. */
  readonly name: string;
  /** The connection it is: its tile stands before the name. */
  readonly identity?: IdentityRef | undefined;
  /** A word that a person must not miss, beside the name: that the connection is production. It is read with the dialog. */
  readonly mark?: ReactNode;
  /** What it is ("Connection"): the first words of a muted line under the name. */
  readonly kind?: string | undefined;
  /** More about it, after the kind in the same line: "Region 1 · production". */
  readonly meta?: string | undefined;
  /** Its state, at the end of the row, in the platform's own word. */
  readonly status?:
    | {
        readonly role: StatusRole;
        readonly label: string;
        readonly refinement?: StatusRefinement | undefined;
      }
    | undefined;
};

type ConfirmBase = {
  /** The verb phrase that says what is asked ("Remove connection"). It names the dialog. */
  readonly title: string;
  /** A glyph in the tile before the title. */
  readonly icon?: IconName | undefined;
  /** What happens if the person confirms, in one line, where there is more to say than the title does. It describes the dialog: a screen reader reads it after the title. Never a question, and never a consent checkbox. */
  readonly message?: string | undefined;
  /** A text the person types before the verb works: the field has the focus, and Enter in it confirms once it matches. */
  readonly typedName?: string | undefined;
  /** Why the verb cannot be used: it is off, and the reason stands in the footer's lead. */
  readonly disabledReason?: string | undefined;
  /** The verb of the confirm command and only the verb ("Remove", never "Remove 3"). */
  readonly confirmLabel: string;
  /** `danger` fills the confirm command with the error role and starts the focus on Cancel, so that Enter is the safe answer. Otherwise the focus starts on the confirm command. */
  readonly tone?: ButtonTone | undefined;
  /** Content below the message, for example the items named by a bulk action or the outcome of each item. */
  readonly details?: ReactNode;
  /** Where it happens, after the details: the connection and what is said of it. It is read with the dialog. */
  readonly place?: ReactNode;
  /** `pending` keeps the dialog open while the submitted action runs; `result` offers only dismissal. Omit for a confirmation that may be dismissed while busy. */
  readonly phase?: 'pending' | 'result' | undefined;
  /** The confirm command is busy and does nothing until the operation ends. Without a `pending` phase, Cancel and Close still ask to leave. */
  readonly busy?: boolean | undefined;
  /** Why the operation failed, in one line at the start of the footer. The dialog stays open: the person tries again or leaves. */
  readonly error?: string | undefined;
  readonly onConfirm: () => void;
  /** The person leaves without confirming: Cancel, Close or Escape. The dialog never closes itself: mounting is opening, so the caller stops rendering it. */
  readonly onCancel: () => void;
} & DataAttributes;

/** `plain` confirms in one press. `destructive` (a cascade, or an action with no way back) needs a subject: its name must be typed before the confirm command works. */
export type ConfirmDialogProps = ConfirmBase &
  (
    | {
        /** Confirms in one press. */
        readonly tier?: 'plain' | undefined;
        /** The object the action is on: its name, kind and state, above the message. Absent, the dialog is a message and a verb. */
        readonly subject?: ConfirmSubject | undefined;
      }
    | {
        /** Asks for the subject's name to be typed first: the confirm command does nothing until it matches, and the field has the focus. */
        readonly tier: 'destructive';
        /** The object the action is on. Its name is the text to type. */
        readonly subject: ConfirmSubject;
      }
  );

/**
 * The confirmation of an action, in the anatomy of the design (CT1, the mock's `H.recordDialog`): a narrow `Sheet` whose header is the verb phrase, whose body says who it is about, in one line what happens, and for the
 * destructive tier asks for the name, and whose footer is a `FormActions` with Cancel and the verb. A confirm command that is busy, or that waits for the name, does nothing and says why. Where the focus starts is the
 * dialog's decision, taken in the effects of its own content, never of the surface it is shown on: the name field, else Cancel for a danger tone, else the confirm command. Mounting is opening and unmounting is closing, so
 * the caller owns whether it is open, and what is typed goes with the dialog. Props are closed: no `className`, no `style`; `data-*` passes through to the dialog.
 * @category Overlays
 * @icon check-check
 */
export function ConfirmDialog({
  title,
  icon,
  subject,
  tier,
  message,
  typedName,
  disabledReason: off,
  confirmLabel,
  tone = 'neutral',
  details,
  place,
  phase,
  busy,
  error,
  onConfirm,
  onCancel,
  ...rest
}: ConfirmDialogProps) {
  const messageId = useId();
  const subjectId = useId();
  const placeId = useId();
  const [typed, setTyped] = useState('');
  const awaiting = phase === 'pending';
  const finished = phase === 'result';
  // Spaces at the ends are no part of a phrase, as they are none of what is typed.
  const phrase =
    phase === undefined
      ? (typedName ?? (tier === 'destructive' ? subject?.name : undefined))?.trim()
      : undefined;
  const isMismatch = phrase !== undefined && typed.trim() !== phrase;
  const isBusy = busy === true || awaiting;
  const disabledReason =
    off ??
    (isBusy ? 'Working' : isMismatch ? `Type ${phrase} to enable ${confirmLabel}` : undefined);
  const said = error ?? off;
  const safeAnswer = tone === 'danger' ? 'cancel' : 'primary';
  const kindLine =
    subject === undefined
      ? ''
      : [subject.kind, subject.meta]
          .filter((part) => part !== undefined && part !== '')
          .join(' · ');

  // What is said of the connection is heard before what happens to it.
  const described = [
    subject?.mark === undefined ? undefined : subjectId,
    place === undefined ? undefined : placeId,
    message === undefined ? undefined : messageId,
  ].filter((id) => id !== undefined);

  return (
    <Sheet
      {...dataAttributes(rest)}
      title={title}
      icon={icon}
      size="narrow"
      describedBy={described.length === 0 ? undefined : described.join(' ')}
      onClose={onCancel}
      closeDisabledReason={awaiting ? 'Working' : undefined}
      footer={
        <FormActions
          lead={
            said === undefined ? undefined : (
              <span className={styles.error} role="alert" data-ov-part="error">
                <Icon name="status-error" />
                {said}
              </span>
            )
          }
          cancel={
            awaiting ? undefined : { label: finished ? 'Done' : 'Cancel', onSelect: onCancel }
          }
          primary={
            finished
              ? undefined
              : {
                  label: confirmLabel,
                  onSelect: onConfirm,
                  icon: isBusy ? 'loader' : undefined,
                  busy: awaiting || busy,
                  disabledReason,
                }
          }
          tone={tone}
          autoFocus={
            finished
              ? 'cancel'
              : awaiting
                ? 'primary'
                : phrase === undefined
                  ? safeAnswer
                  : undefined
          }
        />
      }
    >
      <div className={styles.body} data-ov-part="content">
        {subject === undefined ? null : (
          <div className={styles.identity} data-ov-part="subject">
            {subject.identity === undefined ? null : (
              <Avatar identity={subject.identity} size={28} />
            )}
            <div className={styles.who}>
              {subject.mark === undefined ? (
                <strong className={styles.name}>{subject.name}</strong>
              ) : (
                <span id={subjectId} className={styles.marked}>
                  <strong className={styles.name}>{subject.name}</strong> {subject.mark}
                </span>
              )}
              {kindLine === '' ? null : <span className={styles.kind}>{kindLine}</span>}
            </div>
            {subject.status === undefined ? null : (
              <Status role={subject.status.role} refinement={subject.status.refinement}>
                {subject.status.label}
              </Status>
            )}
          </div>
        )}
        {message === undefined ? null : (
          <p id={messageId} className={styles.message} data-ov-part="message">
            {message}
          </p>
        )}
        {details}
        {place === undefined ? null : <div id={placeId}>{place}</div>}
        {phrase === undefined ? null : (
          <Field
            // A question's own text says what it does ('Type 30 to delete').
            label={
              typedName === undefined
                ? `Type ${phrase} to confirm`
                : `Type ${phrase} to ${confirmLabel.toLowerCase()}`
            }
            layout="stacked"
            // Room for the line under the field only where there is one.
            lane={typedName === undefined}
            message={
              isMismatch && typedName === undefined
                ? { kind: 'hint', text: `${confirmLabel} stays off until the name matches.` }
                : undefined
            }
          >
            <TextInput
              mono
              autoFocus
              value={typed}
              onValueChange={setTyped}
              onCommit={() => {
                // Enter confirms once the name matches, as the confirm command does: the same two reasons keep it from running.
                if (!isMismatch && !isBusy && off === undefined) {
                  onConfirm();
                }
              }}
            />
          </Field>
        )}
      </div>
    </Sheet>
  );
}
