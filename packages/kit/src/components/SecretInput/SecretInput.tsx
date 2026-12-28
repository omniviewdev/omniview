import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ChangeEvent,
  type ClipboardEvent,
  type CompositionEvent,
  type DragEvent,
  type FocusEvent,
  type KeyboardEvent,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import faceStyles from '../FormControl/control.module.css';
import { FieldButton } from '../FormControl/FieldButton';
import { bulletsOf, deletionRange, replaceRange } from '../FormControl/maskedText';
import { pasteExactly } from '../FormControl/pasteExactly';
import {
  describeSize,
  normalised,
  pasteRefusal,
  textSize,
  type TextSize,
} from '../FormControl/textSize';
import { useFieldControl } from '../FormControl/useFieldControl';
import { useRefuseHistory } from '../FormControl/useRefuseHistory';
import { Icon } from '../Icon';
import styles from './SecretInput.module.css';

/**
 * The mock's widths of a field in a settings row that a secret can be, or the width of its place: 280 px, 320 px, or the place.
 *
 * Not `short` (112 px): a secret always carries the Show button (28 px), and a saved one carries Replace beside it (at least 64 px), and a state
 * never changes the box's size, so the room is counted in every state — 28 + 64 + two 4 px gaps is 100 of 112, leaving 12 px of field, which its own
 * padding and border already exceed. A view that wants a secret that narrow has a field too narrow to type into whatever its presence.
 */
export type SecretInputWidth = 'normal' | 'wide' | 'fill';

type SecretInputBase = {
  /** Whether the host holds a secret for this field: the model's `secret.presence`. It is all a view may know of one. */
  readonly presence: 'set' | 'unset';
  /** What an empty field of an `unset` presence says where the word is not "Not set": the view was not told whether one is saved, and leaving it empty keeps what is. */
  readonly unsetLabel?: string | undefined;
  /**
   * The user has typed a new value (or cleared the saved one) that is not applied yet: the model's `secret.changed`. This is also how the
   * part is told to let go: when it turns false (the value was applied, reverted, or the field is gone) the part empties its field.
   */
  readonly changed: boolean;
  /** Called with the whole text after every change: the one place the typed secret goes, into the model. The part keeps no copy. */
  readonly onValueChange: (value: string) => void;
  /** Enter, plain and not confirming a composition: commit (design S125). */
  readonly onCommit?: (() => void) | undefined;
  /** Focus left the control (not for a button of it), and no composition is open. */
  readonly onBlur?: (() => void) | undefined;
  /** Escape or Cancel while something is typed: the model drops the typed secret. */
  readonly onRevert?: (() => void) | undefined;
  /** The accessible name when the field has no Field around it; inside a Field the Field's label names it, and it names every button of the part. */
  readonly label?: string | undefined;
  readonly width?: SecretInputWidth | undefined;
  readonly invalid?: boolean | undefined;
  /** A fact that cannot be changed: read-only, and nothing to replace it with (design 14 F-4). */
  readonly readOnly?: boolean | undefined;
  /** Why the field cannot change. It stays focusable with `aria-disabled`, and so does Replace, which does nothing; this is the description. Print the same reason in the lane (design P2, 04 DR1). */
  readonly disabledReason?: string | undefined;
} & DataAttributes;

/** The secret of one line: a password field, the default. */
type SingleLine = {
  readonly multiline?: false | undefined;
  readonly rows?: undefined;
  readonly maxBytes?: undefined;
};

/** The secret of several lines (a private key, a certificate): a masked textarea that keeps a paste exactly. Enter is a line break and Ctrl or Cmd with Enter commits. */
type MultiLine = {
  readonly multiline: true;
  /** The lines the field shows before it scrolls. The person can pull its lower edge to see more. */
  readonly rows?: number | undefined;
  /**
   * The limit of the secret in UTF-8 bytes, which is how a host writes it. The line under the field says "N lines, N of LIMIT bytes", and the field is invalid
   * past it. A paste that would take the secret past it is refused whole: nothing goes in, and an alert says how big the paste was and by how much it would
   * pass. It is never cut, because a key that lost its end is worse than none. Typing can still pass the limit, and the field says so.
   */
  readonly maxBytes?: number | undefined;
};

export type SecretInputProps = SecretInputBase & (SingleLine | MultiLine);

/**
 * A field for a secret (design 16 S125, FM1 "Secrets"): it shows whether one is saved ("Saved · hidden") or not ("Not set"), the mock's own words (`shell-page-settings.js:727`), and never what it is; the user
 * replaces it with Replace, which opens an empty field, or types one into a field that was never set. It has no `value` prop, and the typed
 * text lives in one place: the `value` of the input in the page. The input is uncontrolled and the part keeps no copy of the text in state, in
 * markup or in an attribute; the one way out is `onValueChange`, into the model. Paste is allowed, and the browser is asked to save nothing
 * (`autocomplete="new-password"`). Show and Hide reveal only what is typed, and exist only while something can be typed: there is no reveal
 * for a secret that is only stored. When `changed` turns false the part empties the input and covers it again; when it goes, the input goes.
 *
 * `multiline` makes the field a textarea for a key or a certificate. A CSS mask is paint, and a textarea's text is its value in the accessibility
 * tree (a password field reports none), so while it is masked the textarea does not hold the secret: it holds a bullet for each unit of it and the
 * line breaks (`FormControl/maskedText.ts`), which keeps the caret, the selection and the scrolling, and the part holds the secret outside the page
 * until Show, which puts the text into the textarea and takes it out again on Hide. Typing, deleting and pasting are done by the part on its own
 * copy; the one place the typed text is in the page is the textarea while it is shown. A masked textarea cannot be copied from or dragged out of, as a
 * password field cannot, and takes no undo or redo (a paste is not an editing step of the engine). An IME composition shows its text in the field
 * until it ends. Under the field the part says how much was typed, as "N lines, N bytes" and against `maxBytes`: this is how the person sees that
 * a paste landed. A paste is taken from the clipboard as it is (`FormControl/pasteExactly.ts`), and one that would take the text past `maxBytes` is refused whole: nothing goes in and an alert says how big it was and by how much it would pass. Clear empties what is typed and keeps the field open.
 * Props are closed: no `className`, no `style`; `data-*` passes through to the root.
 */
/** The deletions of a covered field that the part maps to the secret (`deletionRange`); any other type of edit is refused. */
const DELETIONS: ReadonlySet<string> = new Set([
  'deleteContentBackward',
  'deleteContentForward',
  'deleteWordBackward',
  'deleteWordForward',
  'deleteSoftLineBackward',
  'deleteSoftLineForward',
  'deleteHardLineBackward',
  'deleteHardLineForward',
]);

const NOTHING_TYPED: TextSize = { lines: 0, bytes: 0 };

/**
 * A masked field to set or replace a secret (a password, key or token) without holding the saved one: the host says only whether one is set, the part passes what is typed to
 * `onValueChange` and keeps no copy. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Inputs
 * @icon key-round
 */
export function SecretInput({
  presence,
  unsetLabel = 'Not set',
  changed,
  onValueChange,
  onCommit,
  onBlur,
  onRevert,
  label,
  width = 'fill',
  invalid,
  readOnly,
  disabledReason,
  multiline,
  rows = 6,
  maxBytes,
  ...rest
}: SecretInputProps) {
  const control = useFieldControl({ label, invalid, readOnly, disabledReason });
  const input = useRef<HTMLInputElement | HTMLTextAreaElement | null>(null);
  const sizeId = useId();
  const action = useRef<HTMLButtonElement>(null);
  const composing = useRef(false);
  // The secret of a masked field of several lines, which the textarea does not hold then, and where the selection stood when a composition began.
  const held = useRef('');
  // A key with Ctrl or Cmd is down (and not Alt, which AltGr sets with Ctrl): what the text system inserts for it is its command and not typing.
  const commandDown = useRef(false);
  const shown = useRef(false);
  const selection = useRef<readonly [number, number]>([0, 0]);
  // The user opened the field with Replace, or the model holds a typed value; only booleans, never the text.
  const [replacing, setReplacing] = useState(changed);
  const [typed, setTyped] = useState(false);
  const [revealed, setRevealed] = useState(false);
  const [seen, setSeen] = useState(changed);
  // How much is typed, as numbers: all that a multiline field says of its text besides the text itself.
  const [size, setSize] = useState(NOTHING_TYPED);
  // The words of a paste that was refused for its size, until the text next changes.
  const [refusal, setRefusal] = useState<string | undefined>(undefined);
  const [limit, setLimit] = useState(maxBytes);
  if (limit !== maxBytes) {
    // The limit the refusal was about is not the one the field has: it is no longer true.
    setLimit(maxBytes);
    setRefusal(undefined);
  }

  if (seen !== changed) {
    // Told by the model: a typed value is held (the field opens), or it is gone (the field closes, covered and empty).
    setSeen(changed);
    setReplacing(changed);
    if (!changed) {
      setTyped(false);
      setRevealed(false);
      setSize(NOTHING_TYPED);
      setRefusal(undefined);
    }
  }

  // The text is in the DOM and nowhere else, so letting go is emptying the input: here, as soon as the model says nothing is held.
  useLayoutEffect(() => {
    if (!changed) {
      held.current = '';
      if (input.current !== null && input.current.value !== '') {
        input.current.value = '';
      }
    }
  }, [changed]);

  const editing = presence === 'unset' || replacing;
  const open = editing && !control.locked;
  const state =
    presence === 'unset'
      ? changed
        ? 'changed'
        : 'unset'
      : replacing
        ? changed
          ? 'changed'
          : 'replacing'
        : 'locked';
  const name = control.name;

  const cancel = () => {
    held.current = '';
    if (input.current !== null) {
      input.current.value = '';
    }

    setTyped(false);
    setRevealed(false);
    setReplacing(false);
    setSize(NOTHING_TYPED);
    setRefusal(undefined);
    if (changed || typed) {
      onRevert?.();
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement | HTMLTextAreaElement>) => {
    commandDown.current = (event.ctrlKey || event.metaKey) && !event.altKey;
    if (!open || event.nativeEvent.isComposing || event.shiftKey || event.altKey) {
      return;
    }

    const chord = event.metaKey || event.ctrlKey;
    if (event.key === 'Enter' && chord === (multiline === true)) {
      // One line: a plain Enter commits. Several: Enter is a line break, and a commit is Ctrl or Cmd with Enter.
      event.preventDefault();
      onCommit?.();
    } else if (
      event.key === 'Escape' &&
      !chord &&
      (changed || typed || (replacing && presence === 'set'))
    ) {
      // The key is the field's while something is typed or being replaced: the dialog or page that would close on it does not see it.
      event.preventDefault();
      event.stopPropagation();
      cancel();
    }
  };

  const masked = !(revealed && open);
  const over = multiline === true && maxBytes !== undefined && size.bytes > maxBytes;
  const describedBy = [control.describedBy, multiline === true && open ? sizeId : undefined]
    .filter((id) => id !== undefined)
    .join(' ');
  // A masked secret is copied from nowhere and dragged out to nowhere, as the browser does for a password field; a text that is shown can be.
  const keepIn =
    multiline === true && masked
      ? (event: ClipboardEvent<HTMLElement> | DragEvent<HTMLElement>) => {
          event.preventDefault();
        }
      : undefined;
  useRefuseHistory(input, multiline === true);

  // The textarea holds the secret only while it is shown: when that changes, the text moves between the field and the part, here and nowhere else.
  useLayoutEffect(() => {
    const element = input.current;
    if (multiline !== true || element === null) {
      return;
    }

    if (masked && shown.current) {
      held.current = element.value;
      element.value = bulletsOf(held.current);
      shown.current = false;
    } else if (!masked && !shown.current) {
      element.value = held.current;
      held.current = '';
      shown.current = true;
    }

    element.setSelectionRange(element.value.length, element.value.length);
  }, [masked, multiline]);

  /** The masked secret becomes `next`: the field draws its bullets, the caret goes to `caret`, the model is told. */
  const update = (next: string, caret: number) => {
    const element = input.current;
    held.current = next;
    if (element !== null) {
      element.value = bulletsOf(next);
      element.setSelectionRange(caret, caret);
    }

    setTyped(next !== '');
    setSize(textSize(next));
    setRefusal(undefined);
    onValueChange(next);
  };

  // Every edit of a masked field is the part's: the engine would put the text in the textarea. `beforeinput` is cancelable for all but a composition.
  useEffect(() => {
    const element = input.current;
    if (multiline !== true || !masked || !open || element === null) {
      return undefined;
    }

    const edit = (event: Event) => {
      if (!(event instanceof InputEvent) || event.isComposing) {
        return;
      }

      event.preventDefault();
      const type = event.inputType;
      const start = element.selectionStart ?? 0;
      const end = element.selectionEnd ?? 0;
      // An allowlist: the keyboard's text and its line breaks. Every other insertion computes its data from what the textarea holds, which is bullets
      // (a transposition, a system substitution, Writing Tools, a drop, a yank, a formatting command): applying it would write bullets into the secret.
      // WebKit reports Control+T as an `insertText` of the bullets it transposed, so a text inserted while Ctrl or Cmd is down is a command's, and is refused too.
      if (type === 'insertText' && commandDown.current) {
        return;
      }

      if (type === 'insertText' || type === 'insertLineBreak' || type === 'insertParagraph') {
        const text = type === 'insertText' ? normalised(event.data ?? '') : '\n';
        const next = replaceRange(held.current, start, end, text);
        update(next.secret, next.caret);
      } else if (DELETIONS.has(type)) {
        const range = deletionRange(held.current, start, end, type);
        if (range !== undefined) {
          const next = replaceRange(held.current, range[0], range[1], '');
          update(next.secret, next.caret);
        }
      }
    };

    element.addEventListener('beforeinput', edit);
    return () => {
      element.removeEventListener('beforeinput', edit);
    };
    // `update` reads only refs and setters, and the model's `onValueChange`, which the listener must see as it is now.
  });

  const pasteMasked = (event: ClipboardEvent<HTMLInputElement | HTMLTextAreaElement>) => {
    const text = normalised(event.clipboardData.getData('text/plain'));
    event.preventDefault();
    if (text !== '') {
      const element = event.currentTarget;
      const from = element.selectionStart ?? 0;
      const to = element.selectionEnd ?? 0;
      const refused = pasteRefusal(held.current, from, to, text, maxBytes);
      if (refused !== undefined) {
        // Refused whole, never cut: a key that lost its end is worse than none. The secret and the model are as they were.
        setRefusal(refused);
        return;
      }

      const next = replaceRange(held.current, from, to, text);
      update(next.secret, next.caret);
    }
  };

  const onPaste =
    multiline !== true || !open
      ? undefined
      : masked
        ? pasteMasked
        : (event: ClipboardEvent<HTMLInputElement | HTMLTextAreaElement>) => {
            pasteExactly(event, { maxBytes, refused: setRefusal });
          };

  const onChange = (event: ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) => {
    if (!open) {
      return;
    }

    if (multiline === true && masked) {
      // An edit that no `beforeinput` was told of (an autofill, a tool of the system): the secret is the part's, and the field goes back to drawing it.
      if (!composing.current) {
        event.target.value = bulletsOf(held.current);
      }

      return;
    }

    setTyped(event.target.value !== '');
    if (multiline === true) {
      setSize(textSize(event.target.value));
      setRefusal(undefined);
    }

    onValueChange(event.target.value);
  };

  const compositionStart = (event: CompositionEvent<HTMLInputElement | HTMLTextAreaElement>) => {
    composing.current = true;
    selection.current = [
      event.currentTarget.selectionStart ?? 0,
      event.currentTarget.selectionEnd ?? 0,
    ];
  };

  const compositionEnd = (event: CompositionEvent<HTMLInputElement | HTMLTextAreaElement>) => {
    composing.current = false;
    if (multiline === true && masked && open) {
      // The engine put the composed text in the textarea: it goes into the secret, and the field goes back to its bullets.
      const next = replaceRange(
        held.current,
        selection.current[0],
        selection.current[1],
        normalised(event.data),
      );
      update(next.secret, next.caret);
    }
  };

  const leaving = (event: FocusEvent<HTMLSpanElement>) => {
    if (
      !composing.current &&
      !control.locked &&
      !event.currentTarget.contains(event.relatedTarget)
    ) {
      onBlur?.();
    }
  };

  const Control = multiline === true ? 'textarea' : 'input';
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="secret"
      data-ov-state={state}
      data-ov-width={width}
      data-ov-multiline={multiline === true ? 'true' : undefined}
      onBlur={leaving}
    >
      <Control
        ref={(element: HTMLInputElement | HTMLTextAreaElement | null) => {
          input.current = element;
        }}
        id={control.id}
        className={`${faceStyles.face} ${styles.input}`}
        type={multiline === true ? undefined : masked ? 'password' : 'text'}
        rows={multiline === true ? rows : undefined}
        readOnly={!open}
        required={control.required && presence === 'unset'}
        placeholder={changed ? 'Changed' : presence === 'set' ? 'Saved · hidden' : unsetLabel}
        autoComplete="new-password"
        autoCapitalize="off"
        autoCorrect="off"
        spellCheck={false}
        data-ov-mono="true"
        data-ov-masked={multiline === true && masked ? 'true' : undefined}
        data-ov-validation={control.warning && !control.invalid && !over ? 'warning' : undefined}
        aria-label={control.ariaLabel}
        aria-describedby={describedBy === '' ? undefined : describedBy}
        aria-invalid={control.invalid || over ? 'true' : undefined}
        aria-disabled={control.reason === undefined ? undefined : 'true'}
        onChange={onChange}
        onKeyDown={onKeyDown}
        onKeyUp={() => {
          commandDown.current = false;
        }}
        onPaste={onPaste}
        onCopy={keepIn}
        onCut={keepIn}
        onDragStart={keepIn}
        onCompositionStart={compositionStart}
        onCompositionEnd={compositionEnd}
      />
      {multiline === true && open ? (
        <span
          id={sizeId}
          className={styles.size}
          data-ov-part="size"
          data-ov-over={over ? 'true' : undefined}
        >
          {describeSize(size, maxBytes)}
        </span>
      ) : null}
      {multiline === true && open && refusal !== undefined ? (
        <span className={styles.size} data-ov-part="refusal" data-ov-over="true" role="alert">
          {refusal}
        </span>
      ) : null}
      {open ? (
        <FieldButton
          label={name === undefined ? 'Show' : `Show ${name}`}
          tooltip={name === undefined ? 'Show' : `Show ${name}`}
          variant="ghost"
          size="standard"
          shape="icon"
          pressed={revealed}
          disabledReason={typed ? undefined : 'Type a value first.'}
          data-ov-slot="show"
          onPress={() => {
            setRevealed(!revealed);
          }}
        >
          <Icon name={revealed ? 'eye-off' : 'eye'} />
        </FieldButton>
      ) : presence === 'set' && !control.readOnly ? (
        <span className={styles.room} aria-hidden="true" />
      ) : null}
      {multiline === true && presence === 'unset' && open ? (
        <FieldButton
          label={name === undefined ? 'Clear' : `Clear ${name}`}
          variant="secondary"
          size="compact"
          disabledReason={typed ? undefined : 'Type a value first.'}
          data-ov-slot="action"
          onPress={() => {
            cancel();
            input.current?.focus({ preventScroll: true });
          }}
        >
          Clear
        </FieldButton>
      ) : null}
      {presence === 'set' && !control.readOnly ? (
        <FieldButton
          ref={action}
          label={
            name === undefined
              ? open
                ? 'Cancel replacing'
                : 'Replace'
              : open
                ? `Cancel replacing ${name}`
                : `Replace ${name}`
          }
          variant="secondary"
          size="compact"
          disabledReason={control.reason}
          data-ov-slot="action"
          onPress={() => {
            if (open) {
              cancel();
              action.current?.focus({ preventScroll: true });
            } else {
              setReplacing(true);
              input.current?.focus({ preventScroll: true });
            }
          }}
        >
          {open ? 'Cancel' : 'Replace'}
        </FieldButton>
      ) : null}
      {control.reasonId === undefined ? null : (
        <span id={control.reasonId} hidden>
          {control.reason}
        </span>
      )}
    </span>
  );
}
