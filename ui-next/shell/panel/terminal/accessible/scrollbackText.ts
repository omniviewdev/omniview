import type { Engine } from '../engine';

/**
 * The text of everything the emulator holds, the scrollback and the screen, for the accessible view (#698 item 18): one line for each LOGICAL line (the rows the emulator wrapped are joined, `Engine.lines`), the blank end of
 * every line cut, and the blank rows below the last printed line cut, so that the cursor of the view, which stands at the end of the text, is on the last printed line and not at the foot of an empty screen. It is one read
 * of the buffer and one string, whatever the buffer holds.
 */
export function scrollbackText(engine: Pick<Engine, 'lines'>): string {
  return engine.lines(0, Number.MAX_SAFE_INTEGER).trimEnd();
}
