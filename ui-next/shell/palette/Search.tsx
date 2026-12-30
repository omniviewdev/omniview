import { usePalette } from './context';
import { TopRowButton } from '../TopRowButton';

/**
 * The top row's Search control (ch16 S6, the Window actions): a top-row button named Search that opens the palette (`TopRowButton` says the rest: size, Tab stop, chord in its tip, the focus it takes).
 * The palette gives the focus back to the element that had it when it opened, so the button must have taken it.
 */
export function Search() {
  const { store, opening } = usePalette();
  return (
    <TopRowButton
      part="search"
      label="Search"
      icon="search"
      command="host.search"
      opens="dialog"
      onPress={() => {
        if (!store.getSnapshot().open) {
          store.open(opening());
        }
      }}
    />
  );
}
