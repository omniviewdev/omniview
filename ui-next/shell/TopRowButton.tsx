import { Icon, tip, type IconName } from '@omniviewdev/kit';
import { useEffect, useState, type MouseEvent } from 'react';
import { useCommandChord } from './chords/useKeymap';
import type { WindowCommand } from './palette/host';
import styles from './TopRowButton.module.css';

type TopRowButtonProps = {
  /** The `data-shell-part` the button says it is (`search`, `settings`, `home`...): the row places it by this, and a probe finds it. */
  readonly part: string;
  /** The button's name, and the first line of its tip. */
  readonly label: string;
  readonly icon: IconName;
  /** The host command the button runs: its chord, if the keymap binds one, is said in the tip and as `aria-keyshortcuts`. */
  readonly command: string;
  /** The button opens a dialog (the palette, the Settings sheet). */
  readonly opens?: 'dialog' | undefined;
  /** What the button follows of the things that need the person (`WindowCommand.needs`): it says how many in its name, and shows a dot. */
  readonly needs?: WindowCommand['needs'];
  readonly onPress: () => void;
};

/**
 * One tool of the top row's window actions (ch16 S6): a 30 px face around a 20 px glyph, a native button and a Tab stop (decision A14), named by its label, with its command's chord in its tip and as `aria-keyshortcuts` (the chord
 * is not drawn beside the glyph: a tool of the row keeps its size and padding). It takes the focus when it is pressed: Safari does not focus a button it was clicked on, and what a dialog it opens gives the focus back to is the element
 * that had it when it opened, so the control must be that element. Kit part it should become: the window actions' button.
 */
export function TopRowButton({
  part,
  label,
  icon,
  command,
  opens,
  needs,
  onPress,
}: TopRowButtonProps) {
  const chord = useCommandChord(command);
  const [{ count, show }, setNeeded] = useState<{
    readonly count: number;
    readonly show?: (() => void) | undefined;
  }>({ count: 0 });
  useEffect(
    () =>
      needs?.((next, lead) => {
        setNeeded({ count: next, show: lead });
      }),
    [needs],
  );
  const name =
    count === 0 ? label : `${label}, ${String(count)} ${count === 1 ? 'needs' : 'need'} you`;
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.button}
      aria-label={name}
      aria-haspopup={opens}
      aria-keyshortcuts={chord?.keys}
      data-shell-part={part}
      {...tip(name, { shortcut: chord?.text })}
      onClick={(event: MouseEvent<HTMLButtonElement>) => {
        event.currentTarget.focus({ preventScroll: true });
        show?.();
        onPress();
      }}
    >
      <Icon name={icon} size={20} />
      {needs === undefined ? null : (
        <i
          className={styles.dot}
          data-shell-part="needsDot"
          data-on={count === 0 ? undefined : ''}
          aria-hidden="true"
        />
      )}
    </button>
  );
}
