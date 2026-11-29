import type { Platform } from '../../../core/chords';
import { chordText } from '../../../palette/words';

// The words of the accessible scrollback view (#698 item 18), in one place so that the command a description names is the command the palette lists, and the name a screen reader says is the name the tests look for.

/** The palette command that opens the view of the terminal on screen, as the palette lists it and as the terminal's description names it. */
export const ACCESSIBLE_VIEW_COMMAND = 'Terminal: Open Accessible Scrollback';

/** The chord that opens it from inside a terminal (VS Code's accessible buffer chord): `keys.ts` reads the key, this is how it is written. */
export const ACCESSIBLE_VIEW_CHORD = 'Alt+F2';

/** The chord as the platform writes it: for the palette's row and the terminal's description. */
export const accessibleViewChordText = (platform: Platform): string => chordText(ACCESSIBLE_VIEW_CHORD, platform);

/** What a screen reader says for the view's text. */
export const ACCESSIBLE_VIEW_LABEL = 'Terminal scrollback, read only';

/** What the view says of itself, which the text's description carries: that it is a copy, that it cannot be edited, and the key out. */
export const ACCESSIBLE_VIEW_HINT = 'Read only copy of the terminal output as it was when this view opened. Press Escape to return to the terminal.';

/** What the terminal's own description says of the view, after the words about the screen reader mode: the chord and the command that open it. */
export const accessibleViewWords = (platform: Platform): string => `To read the output as text, press ${accessibleViewChordText(platform)} to open the scrollback in a read only view, or run ${ACCESSIBLE_VIEW_COMMAND} from the command palette.`;
