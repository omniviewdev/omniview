import { describe, expect, it } from 'vitest';
import { conflictsOf, rowId, type CommandRow, type Row } from './keymapModel';

const command = (
  id: string,
  chords: readonly string[],
  customized: boolean,
  contexts: CommandRow['contexts'] = ['global'],
): CommandRow => ({
  kind: 'command',
  id,
  name: id,
  available: true,
  chords,
  contexts,
  source: customized ? 'mine' : 'omniview',
  sourceTitle: 'Omniview',
  customized,
});

describe('conflictsOf', () => {
  it('does not call two shortcuts of the built-in scheme a conflict when it gave them the same key by design', () => {
    expect(
      conflictsOf([command('a', ['Escape'], false), command('b', ['Escape'], false)], 'other'),
    ).toEqual([]);
  });

  it('names the rows that answer one key where the others do, whichever spelling of the modifier they use', () => {
    const rows: readonly Row[] = [
      command('a', ['Mod+J'], true),
      command('b', ['Control+J'], false),
      command('c', ['Mod+K'], true),
    ];
    expect(conflictsOf(rows, 'other')).toEqual([
      { chord: 'Mod+J', rows: ['command:a', 'command:b'] },
    ]);
  });

  it('leaves out rows whose contexts never overlap', () => {
    expect(
      conflictsOf(
        [command('a', ['Mod+J'], true, ['list']), command('b', ['Mod+J'], false, ['detail'])],
        'other',
      ),
    ).toEqual([]);
  });

  it('lists a shortcut of the person on a chord the platform keeps, on that platform only', () => {
    const rows = [command('quit', ['Mod+Q'], true), command('other', ['Mod+J'], true)];
    expect(conflictsOf(rows, 'mac')).toEqual([
      { chord: 'Mod+Q', rows: [rowId(rows[0] as Row)], system: 'Quit' },
    ]);
    expect(conflictsOf(rows, 'other')).toEqual([]);
  });
});
