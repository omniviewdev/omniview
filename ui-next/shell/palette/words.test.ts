import { searchDomId as domId } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import type { Chip } from '../core/palette';
import { inputLabel, noteText } from './words';

// The words and the ids of the palette: what the input is called, what an empty list says. One place, so no component builds its own. A chord is written by the kit's `chordGlyphs` (`packages/kit/src/shared/keys.test.ts`).

describe('what the input is called', () => {
  const chip = (kind: Chip['kind'], label: string): Chip => ({
    kind,
    id: label,
    label,
    plugin: 'acme',
    noun: kind === 'plugin' ? 'plugin' : 'scope',
    icon: '',
  });

  it('says Search, and where it searches when it is narrowed (S69)', () => {
    expect(inputLabel([])).toBe('Search');
    expect(inputLabel([chip('plugin', 'Acme'), chip('scope', 'north')])).toBe(
      'Search in Acme › north',
    );
  });
});

describe('what an empty list says', () => {
  it('quotes the query that matched nothing, as the mock does', () => {
    expect(noteText({ type: 'no-results', query: 'zzz' })).toBe('No results for “zzz”');
    expect(noteText({ type: 'nothing' })).toBe('Nothing to show yet');
    expect(noteText(undefined)).toBe('');
  });
});

describe('the ids of the rows', () => {
  it('makes an id the DOM and aria-activedescendant can hold, and never the same one for two rows', () => {
    const ids = [
      'goto|host:pages|page:acme:items',
      'goto|host:pages|page:acme:items ',
      'a b',
      'a_b',
      'a-b',
      '😀',
      '😁',
    ].map((id) => domId('p', id));
    expect(new Set(ids).size).toBe(ids.length);
    for (const id of ids) {
      expect(id).toMatch(/^[A-Za-z0-9_:-]+$/u);
    }
  });
});
