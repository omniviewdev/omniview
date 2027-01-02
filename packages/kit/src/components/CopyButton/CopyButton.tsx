import { useEffect, useRef, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import hidden from '../../shared/visuallyHidden.module.css';
import { Button, type ButtonVariant } from '../Button';
import { IconButton, type IconButtonSize } from '../IconButton';
import { tip } from '../TooltipHost';
import styles from './CopyButton.module.css';

export type CopyButtonProps = {
  /** What is copied, in words, without the verb ("record", "name server ns-1.example.net"): the button is "Copy <label>", and "Copied <label>" once it is. */
  readonly label: string;
  /** What is written to the clipboard, or what makes it when the button is pressed, for a text that is long to make. It is in no attribute, name or tip. */
  readonly text: string | (() => string);
  /** Why there is nothing to copy now. The button stays where it is, dimmed, and says it. */
  readonly disabledReason?: string | undefined;
  /** `icon` (default): the copy glyph alone, named and tipped. `words`: a button that reads "Copy <label>", then "Copied". */
  readonly face?: 'icon' | 'words' | undefined;
  readonly variant?: ButtonVariant | undefined;
  /** `row` for a table row or a dense lane. */
  readonly size?: IconButtonSize | undefined;
} & DataAttributes;

/** How long the button says what the copy came to. */
const FEEDBACK_MS = 2000;

/** What the last copy came to, and of what. `count` tells one copy from the next, so that a second is said again and has its whole moment. */
type Copied = {
  readonly of: CopyButtonProps['text'];
  readonly done: boolean;
  readonly count: number;
};

/**
 * A button that writes a text to the clipboard and says that it did: a check and "Copied <label>" for two seconds, or until `text` is another (keep a function that makes it the same between draws). A clipboard that is missing or refuses is said as "Couldn’t copy", never as
 * Copied. Both are announced politely. Use it where the part holds the text; a part that hands its caller's rows over (`PageHeader` facts, `InspectorPanel` rows) keeps asking the caller to copy, and a stored secret is `SensitiveValue`'s.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Actions
 * @icon copy
 */
export function CopyButton({
  label,
  text,
  face = 'icon',
  variant = 'ghost',
  size = 'standard',
  disabledReason,
  ...rest
}: CopyButtonProps) {
  const [last, setLast] = useState<Copied>();
  const presses = useRef(0);
  // What was said of another text is not true of this one, also when the first one comes back.
  if (last !== undefined && last.of !== text) {
    setLast(undefined);
  }

  useEffect(() => {
    if (last === undefined) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setLast(undefined);
    }, FEEDBACK_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [last]);

  const copy = () => {
    presses.current += 1;
    const count = presses.current;
    // Only the latest press is heard.
    const end = (done: boolean) => {
      if (presses.current === count) {
        setLast({ of: text, done, count });
      }
    };

    // The clipboard may be missing (an insecure page) as well as refuse: both are a copy that did not happen.
    new Promise<void>((resolve) => {
      resolve(navigator.clipboard.writeText(typeof text === 'string' ? text : text()));
    }).then(
      () => {
        end(true);
      },
      () => {
        end(false);
      },
    );
  };

  const shown = last?.of === text ? last : undefined;
  const name = `${shown?.done === true ? 'Copied' : 'Copy'} ${label}`;
  const icon = shown === undefined ? 'copy' : shown.done ? 'check' : 'status-error';
  // A reader announces a change of text: a second copy ends in a no-break space, which nobody sees.
  const said =
    shown === undefined
      ? ''
      : `${shown.done ? 'Copied' : 'Couldn’t copy'} ${label}${shown.count % 2 === 0 ? '\u00A0' : ''}`;

  return (
    <span {...dataAttributes(rest)} className={styles.root} data-ov-part="copy-button">
      {face === 'words' ? (
        <Button
          variant={variant}
          size={size}
          icon={icon}
          disabledReason={disabledReason}
          onClick={copy}
        >
          {shown?.done === true ? 'Copied' : `Copy ${label}`}
        </Button>
      ) : (
        <IconButton
          {...dataAttributes(disabledReason === undefined ? tip(name) : {})}
          disabledReason={disabledReason}
          variant={variant}
          size={size}
          icon={icon}
          label={name}
          onClick={copy}
        />
      )}
      <span className={hidden.root} role="status">
        {said}
      </span>
    </span>
  );
}
