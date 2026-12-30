import { useId, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import faceStyles from '../FormControl/control.module.css';
import { pasteExactly } from '../FormControl/pasteExactly';
import { describeSize, textSize } from '../FormControl/textSize';
import { useFieldControl } from '../FormControl/useFieldControl';
import { useRefuseHistory } from '../FormControl/useRefuseHistory';
import styles from './TextArea.module.css';

/** The mock's three widths of a text field in a settings row (112, 280 and 320 px), or the width of its place (the default). */
export type TextAreaWidth = 'short' | 'normal' | 'wide' | 'fill';

export type TextAreaProps = {
  /** What the field shows. The caller owns it: the draft, which the model keeps. */
  readonly value: string;
  /** Called at once with the whole text after every change. A text area commits on blur or Mod+Enter, never per keystroke: this is only the draft. */
  readonly onValueChange: (value: string) => void;
  /** Ctrl+Enter or Cmd+Enter, and not confirming a composition: commit what the field holds. A plain Enter is a line break. */
  readonly onCommit?: ((value: string) => void) | undefined;
  /** Focus left the field, and no composition is open: commit and mark it touched. Blur does not call `onCommit`: a caller that commits on blur wires this. */
  readonly onBlur?: (() => void) | undefined;
  /** Escape while the field has a draft: put the applied value back. With no draft Escape goes on to the dialog or page. */
  readonly onRevert?: (() => void) | undefined;
  /** The draft differs from the applied value: Escape reverts it, and stops there. */
  readonly dirty?: boolean | undefined;
  /** The accessible name when the field has no Field around it; inside a Field the Field's label names it. */
  readonly label?: string | undefined;
  /** What the field is for, shown until there is text. Not a label. */
  readonly placeholder?: string | undefined;
  /** An identifier, a certificate, a key: the code face. */
  readonly mono?: boolean | undefined;
  readonly width?: TextAreaWidth | undefined;
  /** The lines the field shows before it scrolls. The person can pull its lower edge to see more. */
  readonly rows?: number | undefined;
  /**
   * The limit of the text in UTF-8 bytes, which is how a host writes it. The field says "N lines, N of LIMIT bytes" under itself and is
   * invalid past it. A paste that would take the text past it is refused whole: nothing goes in, the field says how big the paste was and by how much
   * it would pass, and the text is never cut, because a key that lost its end is worse than none. Typing can still pass it, and the field says so.
   */
  readonly maxBytes?: number | undefined;
  /** The text is refused: `aria-invalid`, and the invalid paint. A Field around the control says it for an error of its lane. */
  readonly invalid?: boolean | undefined;
  /** A field of one line in use: Enter commits as it does there, and Shift+Enter breaks the line. A pasted line break is kept. */
  readonly enterCommits?: boolean | undefined;
  /** A fact that cannot be changed: read-only, selectable, not dimmed (design 14 F-4). */
  readonly readOnly?: boolean | undefined;
  /** Why the field cannot change. It stays focusable and selectable with `aria-disabled`, does nothing, and has this as its description. Print the same reason in the lane (design P2, 04 DR1). */
  readonly disabledReason?: string | undefined;
} & DataAttributes;

/**
 * Several lines of text in a native textarea (design 04 sections 1 and 3, 16 S125): the draft in, every change out, blur or Mod+Enter to commit,
 * Escape to put the applied value back. The field takes no undo or redo (`FormControl/useRefuseHistory.ts`). Enter is a line break, Tab leaves the field (every control is a Tab stop), and a paste keeps its text:
 * the field neither trims it nor cuts it, and the line breaks at its end are the clipboard's own, with line endings turned to LF (`FormControl/pasteExactly.ts`). It is controlled and changes nothing itself. Props are closed: no `className`, no `style`; `data-*`
 * passes through to the root.
 * @category Inputs
 * @icon wrap-text
 */
export function TextArea({
  value,
  onValueChange,
  onCommit,
  onBlur,
  onRevert,
  dirty,
  label,
  placeholder,
  mono,
  width = 'fill',
  rows = 4,
  maxBytes,
  invalid,
  enterCommits,
  readOnly,
  disabledReason,
  ...rest
}: TextAreaProps) {
  const control = useFieldControl({ label, invalid, readOnly, disabledReason });
  const sizeId = useId();
  const composing = useRef(false);
  const area = useRef<HTMLTextAreaElement>(null);
  // The words of a paste that was refused for its size, until the next change of the text.
  const [refusal, setRefusal] = useState<string | undefined>(undefined);
  const [judged, setJudged] = useState({ value, maxBytes });
  if (judged.value !== value || judged.maxBytes !== maxBytes) {
    // The text or the limit the refusal was about is not the one the field has: it is no longer true.
    setJudged({ value, maxBytes });
    setRefusal(undefined);
  }

  useRefuseHistory(area);
  const size = useMemo(
    () => (maxBytes === undefined ? undefined : textSize(value)),
    [maxBytes, value],
  );
  const over = size !== undefined && maxBytes !== undefined && size.bytes > maxBytes;
  const describedBy = [control.describedBy, size === undefined ? undefined : sizeId]
    .filter((id) => id !== undefined)
    .join(' ');

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (control.locked || event.nativeEvent.isComposing) {
      return;
    }

    if (
      event.key === 'Enter' &&
      (event.metaKey || event.ctrlKey || enterCommits === true) &&
      !event.shiftKey &&
      !event.altKey
    ) {
      event.preventDefault();
      onCommit?.(value);
    } else if (
      event.key === 'Escape' &&
      dirty === true &&
      !event.shiftKey &&
      !event.altKey &&
      !event.metaKey &&
      !event.ctrlKey
    ) {
      // The key is the field's while it has a draft: the dialog or page that would close on it does not see it.
      event.preventDefault();
      event.stopPropagation();
      onRevert?.();
    }
  };

  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="textarea"
      data-ov-width={width}
    >
      <textarea
        ref={area}
        id={control.id}
        className={`${faceStyles.face} ${styles.area}`}
        value={value}
        rows={rows}
        style={{ '--_rows': rows }}
        placeholder={placeholder}
        readOnly={control.locked}
        required={control.required}
        autoComplete="off"
        autoCapitalize="off"
        autoCorrect="off"
        spellCheck={false}
        data-ov-mono={mono === true ? 'true' : undefined}
        data-ov-validation={control.warning && !control.invalid && !over ? 'warning' : undefined}
        aria-label={control.ariaLabel}
        aria-describedby={describedBy === '' ? undefined : describedBy}
        aria-invalid={control.invalid || over ? 'true' : undefined}
        aria-disabled={control.reason === undefined ? undefined : 'true'}
        onChange={(event) => {
          if (!control.locked) {
            setRefusal(undefined);
            onValueChange(event.target.value);
          }
        }}
        onKeyDown={onKeyDown}
        onPaste={(event) => {
          pasteExactly(event, { maxBytes, refused: setRefusal });
        }}
        onBlur={() => {
          if (!composing.current && !control.locked) {
            onBlur?.();
          }
        }}
        onCompositionStart={() => {
          composing.current = true;
        }}
        onCompositionEnd={() => {
          composing.current = false;
        }}
      />
      {size === undefined ? null : (
        <span
          id={sizeId}
          className={styles.size}
          data-ov-part="size"
          data-ov-over={over ? 'true' : undefined}
        >
          {describeSize(size, maxBytes)}
        </span>
      )}
      {refusal === undefined ? null : (
        <span className={styles.size} data-ov-part="refusal" data-ov-over="true" role="alert">
          {refusal}
        </span>
      )}
      {control.reasonId === undefined ? null : (
        <span id={control.reasonId} hidden>
          {control.reason}
        </span>
      )}
    </span>
  );
}
