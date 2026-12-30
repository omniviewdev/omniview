import { createContext, useContext, useId, type KeyboardEvent, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { useCommand } from '../../shared/useCommand';
import commandStyles from '../../shared/command.module.css';
import { Count, countText } from '../Count/Count';
import { Icon, type IconName } from '../Icon';
import styles from './Toolbar.module.css';

/** `standard` is the 28 px control lane; `compact` the row target, 24 px (22 in compact density), for a lane inside a pane. */
export type ToolbarSize = 'compact' | 'standard';

export type ToolbarProps = {
  /** Names the lane for assistive technology: what its controls are for ("Keymap actions"). */
  readonly label: string;
  /** The controls at the start of the lane, in order. */
  readonly start?: ReactNode;
  /** The controls at the end of the lane, after the free space. */
  readonly end?: ReactNode;
  readonly size?: ToolbarSize | undefined;
} & DataAttributes;

export type ToolbarToggleProps = {
  /** Its accessible name: one fixed name, whatever the state. Required: the glyph is never the name. */
  readonly label: string;
  readonly icon: IconName;
  readonly pressed: boolean;
  /** The caller owns the state; this reports the value a press asks for. */
  readonly onPressedChange: (pressed: boolean) => void;
  /** A figure after the glyph (how many conflicts), or `'dot'` for a small mark that says the control is doing something. Zero draws nothing. */
  readonly badge?: number | 'dot' | undefined;
} & DataAttributes;

const SizeContext = createContext<ToolbarSize>('standard');

// Every control of the lane stays a Tab stop (a toolbar here is not a roving group); the arrows move between them as well.
const CONTROLS = 'button:not([hidden], [aria-hidden="true"])';

function onKeyDown(event: KeyboardEvent<HTMLDivElement>): void {
  const { key, altKey, ctrlKey, metaKey, shiftKey } = event;
  if (altKey || ctrlKey || metaKey || shiftKey || !(event.target instanceof HTMLButtonElement)) {
    return;
  }

  const forward =
    getComputedStyle(event.currentTarget).direction === 'rtl' ? 'ArrowLeft' : 'ArrowRight';
  const backward = forward === 'ArrowRight' ? 'ArrowLeft' : 'ArrowRight';
  const controls = event.currentTarget.querySelectorAll<HTMLButtonElement>(CONTROLS);
  const from = Array.from(controls).indexOf(event.target);
  const next =
    key === forward
      ? from + 1
      : key === backward
        ? from - 1
        : key === 'Home'
          ? 0
          : key === 'End'
            ? controls.length - 1
            : undefined;
  if (next === undefined || from < 0) {
    return;
  }

  event.preventDefault();
  controls[(next + controls.length) % controls.length]?.focus();
}

/**
 * One command lane of a pane: controls at the start, free space, controls at the end. It is a `role="toolbar"` whose controls all stay in the
 * Tab order; the arrow keys, Home and End move focus between its buttons as well, wrapping at the ends (a field inside it keeps its own
 * arrows). Put `ToolbarToggle`, `IconButton`, `Button` and `ToolbarSeparator` in it. It paints nothing and has no margin. Props are closed: no
 * `className`, no `style`; `data-*` passes through.
 * @category Page structure
 * @icon settings-2
 */
export function Toolbar({ label, start, end, size = 'standard', ...rest }: ToolbarProps) {
  return (
    <SizeContext value={size}>
      <div
        {...dataAttributes(rest)}
        className={styles.root}
        role="toolbar"
        aria-label={label}
        aria-orientation="horizontal"
        data-ov-size={size}
        onKeyDown={onKeyDown}
      >
        {start}
        {end === undefined || end === null ? null : (
          <div className={styles.end} data-ov-part="end">
            {end}
          </div>
        )}
      </div>
    </SizeContext>
  );
}

/** A thin vertical rule between two groups of a toolbar's controls. */
export function ToolbarSeparator() {
  return <span className={styles.separator} role="separator" aria-orientation="vertical" />;
}

/**
 * A quiet icon button that stays on or off: `aria-pressed`, filled while on, with an optional count or dot that sits on its corner. It takes
 * the size of the toolbar that holds it. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Actions
 * @icon settings-2
 */
export function ToolbarToggle({
  label,
  icon,
  pressed,
  onPressedChange,
  badge,
  ...rest
}: ToolbarToggleProps) {
  const size = useContext(SizeContext);
  const command = useCommand({
    busy: undefined,
    disabledReason: undefined,
    onClick: () => {
      onPressedChange(!pressed);
    },
  });
  const noteId = useId();
  const figure = typeof badge === 'number' && badge > 0 ? badge : undefined;
  const dot = badge === 'dot';
  return (
    <button
      {...dataAttributes(rest)}
      type="button"
      tabIndex={0}
      className={`${commandStyles.root} ${styles.toggle}`}
      data-ov-shape="icon"
      data-ov-variant="ghost"
      data-ov-tone="neutral"
      data-ov-size={size === 'compact' ? 'row' : 'standard'}
      aria-label={label}
      aria-pressed={pressed}
      aria-describedby={figure === undefined && !dot ? undefined : noteId}
      onClick={command.onClick}
    >
      <Icon name={icon} />
      {figure === undefined ? null : (
        <span className={styles.badge} data-ov-part="badge" aria-hidden="true">
          <Count value={figure} />
        </span>
      )}
      {dot ? <span className={styles.dot} data-ov-part="dot" aria-hidden="true" /> : null}
      {figure === undefined && !dot ? null : (
        <span id={noteId} hidden>
          {figure === undefined ? 'Active' : countText(figure)}
        </span>
      )}
    </button>
  );
}
