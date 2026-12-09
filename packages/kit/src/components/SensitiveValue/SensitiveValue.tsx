import { useEffect, useRef, useState, type ReactElement } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import hidden from '../../shared/visuallyHidden.module.css';
import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import { MissingValue } from '../MissingValue';
import { tip } from '../TooltipHost';
import styles from './SensitiveValue.module.css';
import { bytesText, readValue, type Read, type SensitiveValueEncoding } from './value';

export type SensitiveValueProps = {
  /** The name of what is stored ("DB_PASSWORD"): the names of Reveal, Hide and Copy are built from it, and it names the field that holds the value once it is shown. */
  readonly label: string;
  /** The size of the stored value in bytes, written beside the mask ("32 B"). Absent, or not a size: nothing is written. */
  readonly size?: number | undefined;
  /**
   * Asks for the value: called only when the person presses Reveal, once for a press, and never to prepare or to check. What it resolves to is the one copy the part holds, in its own state, until the value is covered again.
   * The signal is the value's time: it is aborted when the value is covered again, for whatever reason (Hide, a new `resetKey`, the part leaving, its page hidden), so a read that is still out is cancelled at its source and not only
   * ignored when it ends. Hand it on to the call that reads (`callAction({ ..., signal })`), which then does not run on, and does not deliver, after the value is covered. A read that honours it rejects with the signal's reason
   * when it is aborted, and that is no failure of the part. Absent: there is no Reveal.
   */
  readonly reveal?: ((signal: AbortSignal) => Promise<string>) | undefined;
  /** What `reveal` resolves to: `text` (default) is the value itself; `base64` is its bytes, which are shown as text when they are readable UTF-8, and otherwise by their size, with the base64 text as what Copy writes. */
  readonly encoding?: SensitiveValueEncoding | undefined;
  /** Why Reveal cannot run (no access). Reveal stays where it is, focusable, with a lock for its glyph and this as its tip and description, and does nothing. */
  readonly unavailable?: string | undefined;
  /** What the value was read for (a Secret's version, a container). A new key covers a value that is shown again, in the render that carries it, and drops a read that was out. */
  readonly resetKey: string;
  /** The value is an identifier or a token: the code face. */
  readonly mono?: boolean | undefined;
} & DataAttributes;

/** What the part draws for a value that is covered: a fixed mask, never as long as the value, so that the page does not tell how long it is. */
const MASK = '••••••••';

/** How long the copy glyph says Copied (or that the copy failed) before it is the copy glyph again. */
const FEEDBACK_MS = 2000;

type Held = { readonly key: string; readonly read: Read };
type Wait = 'idle' | 'pending' | 'failed';
type Copying = 'copied' | 'failed' | undefined;

/** The value as the part shows it: a field that holds the text; the size of bytes that are not text; a dash for an empty value. */
function Shown({ label, read, size }: { readonly label: string; readonly read: Read; readonly size: number | undefined }) {
  if (read.text === '') {
    return (
      <span className={styles.text}>
        <MissingValue name="Empty value" />
      </span>
    );
  }

  const bytes = read.bytes ?? size;
  const text = read.text ?? (bytes === undefined || !Number.isFinite(bytes) || bytes < 0 ? 'binary' : `binary · ${bytesText(bytes)}`);
  return (
    <span className={styles.value} role="textbox" aria-readonly="true" aria-multiline={text.includes('\n') ? 'true' : undefined} aria-label={label} tabIndex={0} data-ov-part="value" data-ov-selectable="">
      {text}
    </span>
  );
}

/**
 * A stored value that the page does not hold until it is asked for: a Reveal button, a fixed mask and the size. The button leads, so that it stays where the pointer found it whatever the state. The press is the consent: there is no dialog. It asks for the value once (`reveal`), shows it in one field, and
 * covers it again on Hide, when `resetKey` changes (in the very render that carries the new key), when the part is hidden with its page or leaves, and drops a read that was out when any of those happened: the read is handed a signal that
 * is aborted at the same moment, so the call is cancelled at its source. The value lives in
 * the part's own state and nowhere else: in no attribute, name, tip or description, in nothing a tooltip copies, and in no store of the caller's. Copy is offered only while the value is shown, copies exactly it, and says Copied
 * only when the clipboard has taken it. A failure to reveal or to copy says that it failed and never why (the cause could carry the value). The part carries `data-ov-sensitive`, the marker a snapshot of the window leaves its
 * content out for. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function SensitiveValue({ label, size, reveal, encoding = 'text', unavailable, resetKey, mono, ...rest }: SensitiveValueProps): ReactElement {
  const [held, setHeld] = useState<Held | null>(null);
  const [wait, setWait] = useState<Wait>('idle');
  const [copying, setCopying] = useState<Copying>(undefined);
  // The generation of what the person asked for: a read or a copy that finds another one when it ends was asked for something that is gone.
  const epoch = useRef(0);
  const reading = useRef(false);
  // The signal of the read the value came from, or that is out: aborted whenever the value is covered, so that the call is cancelled and not only ignored.
  const asked = useRef<AbortController | undefined>(undefined);

  // Covered again, and nothing left to finish, whenever the key changes, the part leaves, or the page it is in is hidden: the cleanup of an effect runs for each (a hidden `Activity` cleans its effects up and keeps its state).
  useEffect(
    () => () => {
      epoch.current += 1;
      reading.current = false;
      asked.current?.abort();
      asked.current = undefined;
      setHeld(null);
      setWait('idle');
      setCopying(undefined);
    },
    [resetKey],
  );

  useEffect(() => {
    if (copying === undefined) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setCopying(undefined);
    }, FEEDBACK_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [copying]);

  // A value that was read for another key is not shown, whether or not the cleanup above has run yet.
  const shown = held !== null && held.key === resetKey ? held.read : undefined;
  const revealed = shown !== undefined;
  const reason = unavailable !== undefined && unavailable.trim() !== '' ? unavailable : undefined;
  const sizeText = size !== undefined && Number.isFinite(size) && size >= 0 ? bytesText(size) : undefined;

  const toggle = () => {
    if (revealed) {
      epoch.current += 1;
      asked.current?.abort();
      asked.current = undefined;
      setHeld(null);
      setCopying(undefined);
      return;
    }

    if (reveal === undefined || reading.current) {
      return;
    }

    reading.current = true;
    const ticket = epoch.current;
    const key = resetKey;
    // Each read has a signal of its own; what a failed read left is ended as it is replaced.
    asked.current?.abort();
    const controller = new AbortController();
    asked.current = controller;
    setWait('pending');
    // A call that throws at once is a failure like one that rejects.
    new Promise<string>((resolve) => {
      resolve(reveal(controller.signal));
    }).then(
      (value) => {
        if (epoch.current === ticket) {
          reading.current = false;
          setHeld({ key, read: readValue(value, encoding) });
          setWait('idle');
        }
      },
      () => {
        if (epoch.current === ticket) {
          reading.current = false;
          setWait('failed');
        }
      },
    );
  };

  const copy = () => {
    if (shown === undefined) {
      return;
    }

    const ticket = epoch.current;
    const text = shown.copy;
    // The clipboard may be missing (an insecure page) as well as refuse: both are a copy that did not happen. Nothing is said for a value that was covered while the clipboard was answering.
    new Promise<void>((resolve) => {
      resolve(navigator.clipboard.writeText(text));
    }).then(
      () => {
        if (epoch.current === ticket) {
          setCopying('copied');
        }
      },
      () => {
        if (epoch.current === ticket) {
          setCopying('failed');
        }
      },
    );
  };

  const state = revealed ? 'revealed' : wait === 'idle' ? 'covered' : wait;
  const said = wait === 'failed' ? 'Couldn’t reveal' : copying === 'copied' ? 'Copied' : copying === 'failed' ? 'Couldn’t copy' : '';
  const hasToggle = revealed || reveal !== undefined || reason !== undefined;
  const toggleName = `${revealed ? 'Hide' : 'Reveal'} ${label}`;

  return (
    <span {...dataAttributes(rest)} className={styles.root} data-ov-part="sensitive-value" data-ov-sensitive="" data-ov-state={state} data-ov-mono={mono === true ? 'true' : undefined}>
      {hasToggle ? (
        <IconButton
          {...dataAttributes(tip(revealed ? toggleName : (reason ?? toggleName)))}
          variant="ghost"
          size="row"
          icon={revealed ? 'eye-off' : reason === undefined ? 'eye' : 'lock'}
          label={toggleName}
          busy={wait === 'pending'}
          disabledReason={revealed ? undefined : reason}
          onClick={toggle}
        />
      ) : null}
      {revealed ? (
        <Shown label={label} read={shown} size={size} />
      ) : (
        <span className={styles.text}>
          <span className={styles.mask} role="img" aria-label={`${label}, hidden`} data-ov-part="mask">
            {MASK}
          </span>
          {sizeText === undefined ? null : (
            <span className={styles.size} data-ov-part="size">
              {sizeText}
            </span>
          )}
        </span>
      )}
      {wait === 'failed' ? (
        <span {...dataAttributes(tip('Couldn’t reveal'))} className={styles.problem} role="img" aria-label="Couldn’t reveal" data-ov-part="problem">
          <Icon name="status-error" />
        </span>
      ) : null}
      {revealed ? (
        <IconButton {...dataAttributes(tip(`Copy ${label}`))} variant="ghost" size="row" icon={copying === 'copied' ? 'check' : copying === 'failed' ? 'status-error' : 'copy'} label={`Copy ${label}`} onClick={copy} />
      ) : null}
      <span className={hidden.root} role="status">
        {said}
      </span>
    </span>
  );
}
