import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactElement,
  type RefObject,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import hidden from '../../shared/visuallyHidden.module.css';
import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import { MissingValue } from '../MissingValue';
import { tip } from '../TooltipHost';
import styles from './SensitiveValue.module.css';
import { formatUnit } from '../../signals/formatUnit';
import { readValue, type Read, type SensitiveValueEncoding } from './value';

/** A size as the kit says every amount of bytes, to one decimal. */
const sizeOf = (bytes: number): string => formatUnit(bytes, 'bytes', { precision: 1 });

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
  /**
   * Everything the read depended on, as one string: where the value is read from (the connection and the scope), which stored thing it is (its name and its identity, so that one made again under the same name is another),
   * which entry of it, its version, and the context it is read for. Whatever would make `reveal` return something else must change it: a value that is shown is kept for as long as the key stays the same, so a part of the read
   * that is left out of the key leaves the value of the old read on the screen beside the new source. A new key (or another `label`) covers a value that is shown again, in the render that carries it, and drops and cancels a read that was out.
   */
  readonly resetKey: string;
  /** Told whenever the value comes to be shown or is covered again, for a caller that names what holds the part. It is told no value. */
  readonly onShownChange?: ((shown: boolean) => void) | undefined;
  /** The value is read letter by letter, as a token or a line of a file is: the code face. */
  readonly code?: boolean | undefined;
  /** @deprecated Since 0.39 nothing is drawn for it: a name, a number, an address and a version are text. Say `code` for a command, an expression or a hash. */
  readonly mono?: boolean | undefined;
} & DataAttributes;

/** What the part draws for a value that is covered: a fixed mask, never as long as the value, so that the page does not tell how long it is. */
const MASK = '••••••••';

/** The dots of a value that is not here to be revealed, as a cell of a list draws it: `label` says why, as the tip and as the name. */
export function HiddenValue({ label }: { readonly label: string }) {
  return (
    <span
      className={styles.mask}
      role="img"
      aria-label={label}
      data-ov-tip={label}
      data-ov-part="mask"
    >
      {MASK}
    </span>
  );
}

/** How long the copy glyph says Copied (or that the copy failed) before it is the copy glyph again. */
const FEEDBACK_MS = 2000;

type Held = { readonly key: string; readonly label: string; readonly read: Read };
type Wait = 'idle' | 'pending' | 'failed';
/** What the last copy came to, and which copy it was: a second copy is a new state, so that it is said again and its moment starts again. */
type Copying = { readonly result: 'copied' | 'failed'; readonly count: number } | undefined;

type ShownProps = {
  readonly label: string;
  readonly read: Read;
  readonly size: number | undefined;
  /** The element that holds the text of the value: the part blanks it when its page is hidden. */
  readonly fieldRef: RefObject<HTMLSpanElement | null>;
  readonly rootRef: RefObject<HTMLSpanElement | null>;
};

/** The value as the part shows it: a field that holds the text; the size of bytes that are not text; a dash for an empty value. */
function Shown({ label, read, size, fieldRef, rootRef }: ShownProps) {
  // The value goes while the part stays (Hide, a new key, another label): what of the part has the focus (the field, Copy) goes with it, so the toggle takes the focus, which a keyboard user would otherwise lose to the page.
  // Not when the part itself is leaving or is hidden with its page: the toggle goes too, and a tip must not open for it. React detaches the ref of an element that is removed or hidden before it cleans up the effects of what is in it,
  // so the root is gone (null) by then; the tests pin both ways.
  useLayoutEffect(
    () => () => {
      const root = rootRef.current;
      if (root === null) {
        return;
      }

      const toggle = root.querySelector('button');
      const active = root.ownerDocument.activeElement;
      if (toggle !== null && active !== null && active !== toggle && root.contains(active)) {
        toggle.focus();
      }
    },
    [rootRef],
  );

  if (read.text === '') {
    return (
      <span className={styles.text}>
        <MissingValue name="Empty value" />
      </span>
    );
  }

  const bytes = read.bytes ?? size;
  const text =
    read.text ??
    (bytes === undefined || !Number.isFinite(bytes) || bytes < 0
      ? 'binary'
      : `binary · ${sizeOf(bytes)}`);
  return (
    <span
      ref={fieldRef}
      className={styles.value}
      role="textbox"
      aria-readonly="true"
      aria-multiline={text.includes('\n') ? 'true' : undefined}
      aria-label={label}
      tabIndex={0}
      data-ov-part="value"
      data-ov-selectable=""
    >
      {text}
    </span>
  );
}

/**
 * A stored value that the page does not hold until it is asked for: a Reveal button, a fixed mask and the size. The button leads, so that it stays where the pointer found it whatever the state. The press is the consent: there is no dialog. It asks for the value once (`reveal`), shows it in one field, and
 * covers it again on Hide, when `resetKey` changes (in the very render that carries the new key), when the part is hidden with its page or leaves, and drops a read that was out when any of those happened: the read is handed a signal that
 * is aborted at the same moment, so the call is cancelled at its source. The value lives in
 * the part's own state and nowhere else: in no attribute, name, tip or description, in nothing a tooltip copies, and in no store of the caller's. Copy is offered only while the value is shown, copies exactly it, and says Copied
 * only when the clipboard has taken it. A failure to reveal or to copy says that it failed and never why (the cause could carry the value). The part carries `data-ov-sensitive`: the tooltip honours it (it says nothing from the text of an
 * element that holds the part, unless a caller named the element), and a snapshot or a recording of the window should leave the content out for it (none reads it yet). Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Inputs
 * @icon eye-off
 */
export function SensitiveValue({
  label,
  size,
  reveal,
  encoding = 'text',
  unavailable,
  resetKey,
  onShownChange,
  code,
  ...rest
}: SensitiveValueProps): ReactElement {
  const [held, setHeld] = useState<Held | null>(null);
  const [wait, setWait] = useState<Wait>('idle');
  const [copying, setCopying] = useState<Copying>(undefined);
  // The generation of what the person asked for: a read or a copy that finds another one when it ends was asked for something that is gone.
  const epoch = useRef(0);
  const reading = useRef(false);
  const copies = useRef(0);
  // The signal of the read the value came from, or that is out: aborted whenever the value is covered, so that the call is cancelled and not only ignored.
  const asked = useRef<AbortController | undefined>(undefined);
  const rootRef = useRef<HTMLSpanElement>(null);
  const fieldRef = useRef<HTMLSpanElement>(null);

  // Covered again, and nothing left to finish, whenever the key or the label changes, the part leaves, or the page it is in is hidden: the cleanup of an effect runs for each (a hidden `Activity` cleans its effects up and keeps its state).
  // A layout effect, so that it is done inside the commit that carries the new key: a press cannot land between that commit and a passive cleanup, and be cancelled by it.
  useLayoutEffect(() => {
    // Read when the cleanup runs, not when the effect is set up: the field is rendered after the part is, and it is the element that is there then that is blanked.
    const blank = () => {
      const field = fieldRef.current;
      if (field !== null) {
        field.textContent = '';
      }
    };

    return () => {
      epoch.current += 1;
      reading.current = false;
      asked.current?.abort();
      asked.current = undefined;
      // A page that is hidden is not rendered again until the browser is idle, which a busy page can put off for long: what its field holds goes now.
      blank();
      setHeld(null);
      setWait('idle');
      setCopying(undefined);
    };
  }, [resetKey, label]);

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

  // A value that was read for another key, or for another name, is not shown, whether or not the cleanup above has run yet.
  const shown = held?.label === label && held.key === resetKey ? held.read : undefined;
  const revealed = shown !== undefined;
  useEffect(() => {
    onShownChange?.(revealed);
  }, [revealed, onShownChange]);
  const reason = unavailable !== undefined && unavailable.trim() !== '' ? unavailable : undefined;
  const sizeText =
    size !== undefined && Number.isFinite(size) && size >= 0 ? sizeOf(size) : undefined;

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
          setHeld({ key, label, read: readValue(value, encoding) });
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
          copies.current += 1;
          setCopying({ result: 'copied', count: copies.current });
        }
      },
      () => {
        if (epoch.current === ticket) {
          copies.current += 1;
          setCopying({ result: 'failed', count: copies.current });
        }
      },
    );
  };

  const state = revealed ? 'revealed' : wait === 'idle' ? 'covered' : wait;
  // The live region says a second copy again because its text is another text: it ends in a no-break space for every second copy (a change that a reader announces, and that nobody sees).
  const said =
    wait === 'failed'
      ? 'Couldn’t reveal'
      : copying === undefined
        ? ''
        : `${copying.result === 'copied' ? 'Copied' : 'Couldn’t copy'}${copying.count % 2 === 0 ? '\u00A0' : ''}`;
  const hasToggle = revealed || reveal !== undefined || reason !== undefined;
  const toggleName = `${revealed ? 'Hide' : 'Reveal'} ${label}`;

  return (
    <span
      ref={rootRef}
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="sensitive-value"
      data-ov-sensitive=""
      data-ov-state={state}
      data-ov-code={code === true ? 'true' : undefined}
    >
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
        <Shown label={label} read={shown} size={size} fieldRef={fieldRef} rootRef={rootRef} />
      ) : (
        <span className={styles.text}>
          <span
            className={styles.mask}
            role="img"
            aria-label={`${label}, hidden`}
            data-ov-part="mask"
          >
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
        <span
          {...dataAttributes(tip('Couldn’t reveal'))}
          className={styles.problem}
          role="img"
          aria-label="Couldn’t reveal"
          data-ov-part="problem"
        >
          <Icon name="status-error" />
        </span>
      ) : null}
      {revealed ? (
        <IconButton
          {...dataAttributes(tip(`Copy ${label}`))}
          variant="ghost"
          size="row"
          icon={
            copying?.result === 'copied'
              ? 'check'
              : copying?.result === 'failed'
                ? 'status-error'
                : 'copy'
          }
          label={`Copy ${label}`}
          onClick={copy}
        />
      ) : null}
      <span className={hidden.root} role="status">
        {said}
      </span>
    </span>
  );
}
