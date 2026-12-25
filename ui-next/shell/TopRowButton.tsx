import { Icon, tip, type IconName } from '@omniviewdev/kit';
import type { MouseEvent } from 'react';
import { useCommandChord } from './chords/useKeymap';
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
  readonly onPress: () => void;
};

/**
 * One tool of the top row's window actions (ch16 S6): a 30 px face around a 20 px glyph, a native button and a Tab stop (decision A14), named by its label, with its command's chord in its tip and as `aria-keyshortcuts` (the chord
 * is not drawn beside the glyph: a tool of the row keeps its size and padding). It takes the focus when it is pressed: Safari does not focus a button it was clicked on, and what a dialog it opens gives the focus back to is the element
 * that had it when it opened, so the control must be that element. Kit part it should become: the window actions' button.
 */
export function TopRowButton({ part, label, icon, command, opens, onPress }: TopRowButtonProps) {
  const chord = useCommandChord(command);
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.button}
      aria-label={label}
      aria-haspopup={opens}
      aria-keyshortcuts={chord?.keys}
      data-shell-part={part}
      {...tip(label, { shortcut: chord?.text })}
      onClick={(event: MouseEvent<HTMLButtonElement>) => {
        event.currentTarget.focus({ preventScroll: true });
        onPress();
      }}
    >
      <Icon name={icon} size={20} />
    </button>
  );
}
