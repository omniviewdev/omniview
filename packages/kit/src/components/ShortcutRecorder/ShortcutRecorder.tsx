import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import {
  chordFromKeyPress,
  chordHasModifier,
  keyboardPlatform,
  type KeyboardPlatform,
} from '../../shared/keys';
import { Button } from '../Button';
import faceStyles from '../FormControl/control.module.css';
import { KeyHint } from '../KeyHint';
import styles from './ShortcutRecorder.module.css';

export type ShortcutRecorderProps = {
  /** The name of the field, for assistive technology. */
  readonly label: string;
  /** The chord the recorder starts from, in the SDK's grammar (`Mod+Shift+T`). */
  readonly value: string | undefined;
  /** Called with the chosen chord: on Save in `record` mode, on every chord in `find` mode. */
  readonly onCommit: (chord: string) => void;
  /** Called when Escape is pressed with no modifier, or Cancel is pressed. */
  readonly onCancel?: (() => void) | undefined;
  /** A message when the chord cannot be used (a conflict); the part blocks Save while it returns one. Not asked in `find` mode. */
  readonly validate?: ((chord: string) => string | undefined) | undefined;
  /** The platform to write the keys for. The default is the platform this window runs on. */
  readonly platform?: KeyboardPlatform | undefined;
  /** `record` (the default) shows the chord and a Save and Cancel pair. `find` commits each chord as it is pressed, with no modifier rule and no validation, to search by shortcut. */
  readonly mode?: 'record' | 'find' | undefined;
} & DataAttributes;

const NEEDS_MODIFIER = 'Needs a modifier. Add Ctrl, Alt or ⌘, or use a function key.';
const MODIFIER_ALONE = /^(?:Alt|Control|Meta|Shift|AltGraph|OS)$/;

/**
 * A field that records a keyboard shortcut: focus it and press the keys. It shows the chord as keycaps, says why a chord cannot be used, and writes the chord in the SDK's grammar. Tab leaves it; Escape cancels it.
 * @category Inputs
 * @icon key-round
 */
export function ShortcutRecorder({
  label,
  value,
  onCommit,
  onCancel,
  validate,
  platform,
  mode = 'record',
  ...rest
}: ShortcutRecorderProps) {
  const written = platform ?? keyboardPlatform();
  const find = mode === 'find';
  const [draft, setDraft] = useState(value);
  const field = useRef<HTMLDivElement>(null);
  const messageId = useId();
  const reason =
    draft === undefined || find
      ? undefined
      : chordHasModifier(draft)
        ? validate?.(draft)
        : NEEDS_MODIFIER;

  useEffect(() => {
    field.current?.focus();
  }, []);

  const capture = (event: KeyboardEvent<HTMLDivElement>): void => {
    // Tab must always leave the recorder, so that the keyboard is never trapped in it.
    if (event.key === 'Tab' && !event.ctrlKey && !event.metaKey) {
      return;
    }

    event.preventDefault();
    event.stopPropagation();
    if (event.nativeEvent.isComposing || event.repeat || MODIFIER_ALONE.test(event.key)) {
      return;
    }

    if (
      event.key === 'Escape' &&
      !event.ctrlKey &&
      !event.metaKey &&
      !event.altKey &&
      !event.shiftKey
    ) {
      onCancel?.();
      return;
    }

    const chord = chordFromKeyPress(event.nativeEvent, written);
    if (chord === undefined) {
      return;
    }

    setDraft(chord);
    if (find) {
      onCommit(chord);
    }
  };

  return (
    <div className={styles.root} {...dataAttributes(rest)}>
      <div
        ref={field}
        className={`${faceStyles.face} ${styles.field}`}
        role="textbox"
        aria-label={label}
        aria-readonly="true"
        aria-invalid={reason === undefined ? undefined : true}
        aria-describedby={reason === undefined ? undefined : messageId}
        tabIndex={0}
        onKeyDown={capture}
      >
        {draft === undefined ? (
          <span className={styles.placeholder}>Press keys</span>
        ) : (
          <KeyHint keys={draft} platform={written} variant="caps" />
        )}
      </div>
      {reason === undefined ? null : (
        <div id={messageId} className={styles.message} role="alert">
          {reason}
        </div>
      )}
      {find ? null : (
        <div className={styles.controls}>
          <Button
            variant="primary"
            disabledReason={draft === undefined ? 'Press keys' : reason}
            onClick={() => {
              if (draft !== undefined) {
                onCommit(draft);
              }
            }}
          >
            Save shortcut
          </Button>
          <Button onClick={() => onCancel?.()}>Cancel</Button>
        </div>
      )}
    </div>
  );
}
