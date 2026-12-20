import { describe, expect, it } from 'vitest';
import { parseChord } from '../chords';
import { systemChords, systemConflict } from './systemChords';

describe('the chords the platform keeps', () => {
  it('are in the grammar, and are a Mac\'s alone', () => {
    for (const { chord } of systemChords('mac')) {
      expect(parseChord(chord), chord).toBeDefined();
    }

    expect(systemChords('other')).toEqual([]);
  });

  it('are found by what they press, however they are written', () => {
    expect(systemConflict('Mod+Q', 'mac')).toBe('Quit');
    expect(systemConflict('Meta+Q', 'mac')).toBe('Quit');
    expect(systemConflict('Mod+Alt+H', 'mac')).toBe('Hide other apps');
    expect(systemConflict('Mod+Shift+4', 'mac')).toBe('Screenshot of a selection');
    expect(systemConflict('Mod+Shift+6', 'mac')).toBeUndefined();
    expect(systemConflict('Mod+Q', 'other')).toBeUndefined();
    expect(systemConflict('nonsense', 'mac')).toBeUndefined();
  });
});
