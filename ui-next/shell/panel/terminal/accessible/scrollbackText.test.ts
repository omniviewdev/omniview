import { describe, expect, it } from 'vitest';
import type { EngineAppearance } from '../engine';
import { createXtermEngine } from '../xtermEngine';
import { scrollbackText } from './scrollbackText';

// The text the accessible scrollback view holds, over the REAL emulator: the rows of the scrollback and of the screen as plain text, a line the emulator wrapped joined back to one logical line, the blank end of every line
// and the blank rows below the last printed line cut. The view's own behaviour (focus, keys, read only) is `useAccessibleView.test.tsx`'s.

const APPEARANCE: EngineAppearance = {
  theme: {
    background: '#000',
    foreground: '#fff',
    cursor: '#fff',
    cursorAccent: '#000',
    selectionBackground: '#222',
    selectionInactiveBackground: '#111',
    palette: Array.from({ length: 16 }, () => '#808080'),
  },
  fontFamily: 'monospace',
  fontSize: 12,
  lineHeight: 1.33,
  cursorStyle: 'block',
};

/** A real emulator `cols` wide and `rows` high with `scrollback` lines of history, and what it printed once it has parsed `text`. */
async function printed(
  text: string,
  size: { readonly cols: number; readonly rows: number; readonly scrollback: number },
) {
  const engine = createXtermEngine({ ...size, appearance: APPEARANCE, screenReaderMode: false });
  await new Promise<void>((done) => {
    engine.write(text, done);
  });
  return engine;
}

describe('scrollbackText', () => {
  it('joins the rows the emulator wrapped into the one logical line they were printed as', async () => {
    const long = 'abcdefghij'.repeat(5);
    const engine = await printed(`${long}\r\nshort\r\n`, { cols: 20, rows: 6, scrollback: 100 });
    // The emulator holds the long line as three rows: the text is the one line, with no break where the wrap was.
    expect(scrollbackText(engine)).toBe(`${long}\nshort`);
    engine.dispose();
  });

  it('cuts the blank end of every line and the blank rows below the last printed line, and keeps a blank line between two printed ones', async () => {
    const engine = await printed('one   \r\n\r\n  two  \r\n', {
      cols: 20,
      rows: 8,
      scrollback: 100,
    });
    expect(scrollbackText(engine)).toBe('one\n\n  two');
    engine.dispose();
  });

  it('holds the scrollback above the screen and the screen below it, in order', async () => {
    const engine = await printed(
      Array.from({ length: 30 }, (_, at) => `line ${String(at + 1)}\r\n`).join(''),
      { cols: 20, rows: 5, scrollback: 100 },
    );
    const lines = scrollbackText(engine).split('\n');
    expect(lines).toHaveLength(30);
    expect(lines[0]).toBe('line 1');
    expect(lines[29]).toBe('line 30');
    engine.dispose();
  });

  it('is empty for a terminal that printed nothing', async () => {
    const engine = await printed('', { cols: 20, rows: 5, scrollback: 100 });
    expect(scrollbackText(engine)).toBe('');
    engine.dispose();
  });
});
