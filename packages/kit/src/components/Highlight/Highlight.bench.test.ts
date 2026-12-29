import { describe, expect, it } from 'vitest';
import { createMatcher } from './index';

// The settings and keymap search budget (plan, 2.3): about 1,500 commands, at most 4 ms for a keystroke. A keystroke compiles the matcher, tests every row and finds the ranges of every hit.
const WORDS = [
  'open',
  'close',
  'toggle',
  'focus',
  'next',
  'previous',
  'editor',
  'terminal',
  'panel',
  'tab',
  'split',
  'sidebar',
  'search',
  'replace',
  'find',
  'go',
  'to',
  'line',
  'file',
  'symbol',
  'debug',
  'run',
  'step',
  'view',
  'zoom',
];
const rows: string[] = [];
for (let index = 0; rows.length < 1500; index += 1) {
  const a = WORDS[index % WORDS.length] ?? '';
  const b = WORDS[(index * 7 + 3) % WORDS.length] ?? '';
  const c = WORDS[(index * 13 + 5) % WORDS.length] ?? '';
  rows.push(`${a} ${b} ${c} ${index}`);
}

const keystroke = (query: string, mode: Parameters<typeof createMatcher>[1]) => {
  const made = createMatcher(query, mode);
  if ('error' in made) {
    throw new Error(made.error);
  }

  let hits = 0;
  for (const row of rows) {
    if (made.test(row)) {
      hits += made.ranges(row).length;
    }
  }

  return hits;
};

const median = (values: number[]) =>
  [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)] ?? 0;

describe('the matcher over 1,500 rows', () => {
  for (const [name, mode] of [
    ['plain', {}],
    ['match case', { caseSensitive: true }],
    ['whole words', { wholeWord: true }],
    ['regular expression', { regex: true, wholeWord: true }],
  ] as const) {
    it(`takes at most 4 ms per keystroke (${name}), median of the keystrokes of a typed query`, () => {
      const typed = 'editor sp';
      for (let warm = 0; warm < 20; warm += 1) {
        keystroke(typed, mode);
      }

      const times: number[] = [];
      for (let round = 0; round < 15; round += 1) {
        for (let length = 1; length <= typed.length; length += 1) {
          const start = performance.now();
          keystroke(typed.slice(0, length), mode);
          times.push(performance.now() - start);
        }
      }

      expect(median(times)).toBeLessThanOrEqual(4);
    });
  }
});
