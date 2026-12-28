import type { KeyboardEvent, MouseEvent, PointerEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { useCommand } from '../../shared/useCommand';
import styles from '../../shared/command.module.css';
import { Icon, type IconName } from '../Icon';

/** `primary` is the one filled command of a surface; `secondary` the neutral outlined default; `ghost` the quiet command of a toolbar or lane. */
export type ButtonVariant = 'secondary' | 'primary' | 'ghost';
/** `danger` paints the command in the error role: red text, or with `primary` the solid error control. */
export type ButtonTone = 'neutral' | 'danger';
/** `standard` is 28 px with a roomy side; `compact` the same height with a tight side (toolbars, lanes); `row` the row target, 24 px (22 compact density). */
export type ButtonSize = 'standard' | 'compact' | 'row';

export type ButtonProps = {
  /** The label: a verb in sentence case. It names the button. A face holds no status, count or timer (design 13 M1). */
  readonly children: string;
  readonly variant?: ButtonVariant | undefined;
  readonly tone?: ButtonTone | undefined;
  readonly size?: ButtonSize | undefined;
  /** A 16 px glyph before the label. Decorative: the label is the name. */
  readonly icon?: IconName | undefined;
  /** A 12 px chevron after the label for a popup trigger. Decorative, including when the command is unavailable. */
  readonly chevron?: boolean | undefined;
  /** The command's own request is in flight: `aria-busy` at once; after a second the icon becomes the loader, and a button with no icon draws it over its label, which keeps the button's size. The label never changes and input is not blocked. */
  readonly busy?: boolean | undefined;
  /** A toggle owns its pressed state. A disclosure can be open without applying a choice. */
  readonly pressed?: boolean | undefined;
  readonly 'aria-expanded'?: boolean | undefined;
  readonly 'aria-controls'?: string | undefined;
  /** A short description in addition to the label. An unavailable command describes its reason instead. */
  readonly description?: string | undefined;
  /** Why the command is unavailable. The button stays focusable with `aria-disabled`, does nothing, and has this as its description. Print the same reason where the user reads the page (design 14 P2, 04 DR1). */
  readonly disabledReason?: string | undefined;
  /** The kind of popup this button opens. The caller owns expanded and controls state. */
  readonly 'aria-haspopup'?: 'menu' | 'listbox' | undefined;
  readonly onClick?: ((event: MouseEvent<HTMLButtonElement>) => void) | undefined;
  readonly onKeyDown?: ((event: KeyboardEvent<HTMLButtonElement>) => void) | undefined;
  readonly onPointerDown?: ((event: PointerEvent<HTMLButtonElement>) => void) | undefined;
} & DataAttributes;

/**
 * A command in a native button: a label, an optional icon before it and chevron after it, three variants, a danger tone, three sizes. Props are closed: no
 * `className`, no `style`; `data-*` passes through. It is never natively disabled and never submits a form.
 * @category Actions
 */
export function Button({
  children,
  variant = 'secondary',
  tone = 'neutral',
  size = 'standard',
  icon,
  chevron,
  busy,
  pressed,
  disabledReason,
  description,
  'aria-haspopup': hasPopup,
  'aria-expanded': expanded,
  'aria-controls': controls,
  onClick,
  onKeyDown,
  onPointerDown,
  ...rest
}: ButtonProps) {
  const command = useCommand({ busy, disabledReason, onClick });
  const detail = command.reason ?? description;
  return (
    <button
      {...dataAttributes(rest)}
      type="button"
      tabIndex={0}
      className={styles.root}
      data-ov-variant={variant}
      data-ov-tone={tone}
      data-ov-size={size}
      aria-disabled={command.reason === undefined ? undefined : 'true'}
      aria-haspopup={hasPopup}
      aria-pressed={pressed}
      aria-expanded={expanded}
      aria-controls={controls}
      aria-busy={busy === true ? 'true' : undefined}
      aria-describedby={detail === undefined ? undefined : command.reasonId}
      data-ov-waiting={command.loader && icon === undefined ? '' : undefined}
      onClick={command.onClick}
      onKeyDown={command.reason === undefined ? onKeyDown : undefined}
      onPointerDown={command.reason === undefined ? onPointerDown : undefined}
    >
      {icon === undefined ? null : (
        <Icon
          name={command.loader ? 'loader' : icon}
          motion={command.loader ? 'spin' : undefined}
          data-ov-busy={command.loader ? 'true' : undefined}
        />
      )}
      {children}
      {command.loader && icon === undefined ? (
        <span className={styles.waiting}>
          <Icon name="loader" motion="spin" data-ov-busy="true" />
        </span>
      ) : null}
      {chevron === true ? <Icon name="chevron-down" size={12} data-ov-chevron="" /> : null}
      {detail === undefined ? null : (
        <span id={command.reasonId} hidden>
          {detail}
        </span>
      )}
    </button>
  );
}
