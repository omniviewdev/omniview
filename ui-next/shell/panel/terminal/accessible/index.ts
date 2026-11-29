// The Terminal tool's accessible scrollback view (#698 item 18): a read only text of the buffer, opened by Alt F2 and by the palette's command.
export { createReaderSession } from './readerSession';
export type { ReaderSession } from './readerSession';
export { useAccessibleView } from './useAccessibleView';
export type { AccessibleView, UseAccessibleViewOptions } from './useAccessibleView';
export { ACCESSIBLE_VIEW_CHORD, ACCESSIBLE_VIEW_COMMAND, accessibleViewChordText, accessibleViewWords } from './words';
