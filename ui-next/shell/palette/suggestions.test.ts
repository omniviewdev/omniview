import { expect, it, vi } from 'vitest';
import * as glyphs from '../core/keymap/glyphs';
import { commands, makePalette } from '../core/palette/testing';
import type { Candidate } from '../core/palette/types';
import { trailingOf } from './Row';

vi.mock('../core/keymap/glyphs', async (importOriginal) => {
  const actual = await importOriginal<typeof glyphs>();
  return { ...actual, chordGlyphs: vi.fn(actual.chordGlyphs) };
});

// The work a suggested chord costs is counted, not timed: a keystroke formats no chord at all, and the rows that are drawn format one each. Ten thousand
// candidates carry a thousand suggestions, and the formatter runs for the suggestions of the rows on the screen alone.
it('formats a suggested chord for the rows it draws and never for every candidate', () => {
  const offered = commands(10_000).map((candidate, index): Candidate => (index % 10 === 0 ? { ...candidate, suggestion: { chord: 'Mod+Alt+R', accept: { id: 'host.action.accept' } } } : candidate));
  expect(offered.filter((candidate) => candidate.suggestion !== undefined)).toHaveLength(1_000);
  const { palette } = makePalette();
  palette.registerProvider({ id: 'host:commands', plugin: 'host', section: 'commands', match: () => offered });
  palette.open();
  vi.mocked(glyphs.chordGlyphs).mockClear();

  for (const query of ['o', 'op', 'ope', 'open', 'open t']) {
    palette.setQuery(query);
  }

  expect(glyphs.chordGlyphs).not.toHaveBeenCalled();
  const { rows } = palette.getSnapshot();
  const suggested = rows.filter((row) => row.suggestion !== undefined);
  expect(suggested.length).toBeGreaterThan(0);
  for (const row of rows) {
    trailingOf(row, 'mac');
  }

  expect(glyphs.chordGlyphs).toHaveBeenCalledTimes(suggested.length);
  expect(suggested.length).toBeLessThan(1_000);
});
