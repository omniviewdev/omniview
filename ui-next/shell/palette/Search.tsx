import { Icon, tip } from '@omniviewdev/kit';
import { useCommandChord } from '../chords/useKeymap';
import { usePalette } from './context';
import styles from './Search.module.css';

/**
 * The top row's Search control (ch16 S6, the Window actions): a 30 px icon button, the size of its neighbours on the row, which opens the palette. It is a button and a Tab stop (decision A14),
 * named Search. The chord is not drawn beside the glyph — a tool of the row keeps its size and padding — it is said by the tip, as a key, and by `aria-keyshortcuts`. It takes the focus when it
 * is pressed: Safari does not focus a button it was clicked on, and the palette gives the focus back to the element that had it when it opened, so the control must be that element.
 */
export function Search() {
  const { store, opening } = usePalette();
  const bound = useCommandChord('host.search');
  return (
    <button
      type="button"
      className={styles.search}
      aria-label="Search"
      aria-haspopup="dialog"
      aria-keyshortcuts={bound?.keys}
      data-shell-part="search"
      {...tip('Search', { shortcut: bound?.text })}
      onClick={(event) => {
        event.currentTarget.focus({ preventScroll: true });
        if (!store.getSnapshot().open) {
          store.open(opening());
        }
      }}
    >
      <Icon name="search" size={20} />
    </button>
  );
}
