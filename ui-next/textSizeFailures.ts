import { createContext } from 'react';

/**
 * How many saves of the text size in a row have failed in this window, from the menu or the keys: 0 once one holds. The window's appearance reader provides it, and
 * whatever draws the window's messages tells the person.
 */
export const TextSizeFailures = createContext(0);

/** What a person is told of such a save. */
export const TEXT_SIZE_UNSAVED = 'Couldn’t save the text size';
