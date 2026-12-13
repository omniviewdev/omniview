import { useChordRoute } from '../chords/router';
import { paletteChordOf } from './chords';
import { usePalette } from './context';

/** Command or Control K toggles Search, including from a text field. */
export function usePaletteChords(): void {
  const { store, opening } = usePalette();
  useChordRoute('palette', (event, { platform }) => {
    if (paletteChordOf(event, platform) === undefined) {
      return;
    }

    event.preventDefault();
    event.stopImmediatePropagation();
    if (event.repeat) {
      return;
    }

    if (store.getSnapshot().open) {
      store.close();
    } else {
      store.open(opening());
    }
  }, { open: () => store.getSnapshot().open });
}
