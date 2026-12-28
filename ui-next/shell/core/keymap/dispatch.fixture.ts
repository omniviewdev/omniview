import type { DefaultRow } from './keymap';

// A thousand distinct chords, the most that is in the budget, for the dispatch count test and the by-hand microbenchmark (`dispatch.bench.ts`).

const KEYS = [
  ...'ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789'.split(''),
  ...Array.from({ length: 24 }, (_, index) => `F${String(index + 1)}`),
  'ArrowLeft',
  'ArrowRight',
  'ArrowUp',
  'ArrowDown',
  'Home',
  'End',
  'PageUp',
  'PageDown',
  'Insert',
  'Delete',
  'Backspace',
  'Enter',
];
const MODIFIERS = ['Control', 'Alt', 'Shift', 'Meta'] as const;

export function thousandRows(): DefaultRow[] {
  const rows: DefaultRow[] = [];
  for (let bits = 1; bits < 16 && rows.length < 1_000; bits += 1) {
    const names = MODIFIERS.filter((_, index) => (bits & (1 << index)) !== 0);
    for (const key of KEYS) {
      if (rows.length < 1_000) {
        rows.push({
          command: `host.test.${String(rows.length)}`,
          context: 'global',
          chord: [...names, key].join('+'),
        });
      }
    }
  }

  return rows;
}

/** The key event of a chord written with the physical modifiers. */
export function eventOf(chord: string): {
  code: string;
  key: string;
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
  metaKey: boolean;
} {
  const key = chord.split('+').at(-1) ?? '';
  const code = /^[A-Z]$/.test(key) ? `Key${key}` : /^[0-9]$/.test(key) ? `Digit${key}` : key;
  return {
    code,
    key: key.length === 1 ? key.toLowerCase() : key,
    ctrlKey: chord.includes('Control+'),
    altKey: chord.includes('Alt+'),
    shiftKey: chord.includes('Shift+'),
    metaKey: chord.includes('Meta+'),
  };
}
