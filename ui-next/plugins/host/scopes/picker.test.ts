import { describe, expect, it, vi } from 'vitest';
import type { ScopeDimensionV1, ScopeSelectionV1 } from '../../contract/v1';
import { ALL_OPTION, NOT_FOUND, pickerOf } from './picker';
import { tiers, zones } from './testing';
import type { ScopeValuesState } from './values';

// The picker of a scope dimension (SC1): its words are the plugin's, its values are the backend's, and a value that is chosen stays chosen whether the backend lists it or not.

const any = (dimension: string): ScopeSelectionV1 => ({ dimension, match: 'any' });
const oneOf = (dimension: string, ...values: string[]): ScopeSelectionV1 => ({ dimension, match: 'oneOf', values });
const ready = (...values: string[]): ScopeValuesState => ({ status: 'ready', values });

const make = (over: { dimension?: ScopeDimensionV1; values?: ScopeValuesState; selection?: ScopeSelectionV1; onChange?: (ids: readonly string[]) => void; onOpen?: () => void } = {}) => {
  const dimension = over.dimension ?? zones;
  return pickerOf({
    dimension,
    values: over.values ?? ready(),
    selection: over.selection ?? any(dimension.dimension),
    onChange: over.onChange ?? (() => undefined),
    onOpen: over.onOpen ?? (() => undefined),
  });
};

describe('the picker of a dimension that takes several values', () => {
  it('says the plugin\'s words: its label, what the empty field says, and what an empty list says', () => {
    const picker = make();

    expect(picker.title).toBe('Zones');
    expect(picker.placeholder).toBe('Search zones');
    expect(picker.empty).toBe('No zones');
    expect(picker.icon).toBe('layers');
    expect(picker.many?.all).toBe('All zones');
  });

  it('lists the values A to Z, as people sort them, with none chosen as every value', () => {
    const picker = make({ values: ready('south', 'Zeta', 'north', 'zone10', 'zone2') });

    expect(picker.options.map((option) => option.label)).toEqual(['north', 'south', 'Zeta', 'zone2', 'zone10']);
    expect(picker.many?.chosen).toEqual([]);
    expect(picker.options.every((option) => option.reason === undefined)).toBe(true);
    expect(picker.note).toBeUndefined();
    expect(picker.many?.accept).toBeUndefined();
  });

  it('keeps a chosen value that the list no longer holds, chosen, with the reason', () => {
    const picker = make({ values: ready('north', 'south'), selection: oneOf('zone', 'gone', 'north') });

    expect(picker.many?.chosen).toEqual(['gone', 'north']);
    expect(picker.options.map((option) => [option.id, option.reason])).toEqual([
      ['gone', NOT_FOUND],
      ['north', undefined],
      ['south', undefined],
    ]);
  });

  it('offers a value that appeared in the list, and no longer says a value is missing once it is back', () => {
    const before = make({ values: ready('north'), selection: oneOf('zone', 'south') });
    const after = make({ values: ready('north', 'south'), selection: oneOf('zone', 'south') });

    expect(before.options.find((option) => option.id === 'south')?.reason).toBe(NOT_FOUND);
    expect(after.options.map((option) => option.id)).toEqual(['north', 'south']);
    expect(after.options.find((option) => option.id === 'south')?.reason).toBeUndefined();
  });

  it('keeps a chosen value in its place among the others, and draws it with no reason, while the list is not ready', () => {
    for (const status of ['idle', 'loading'] as const) {
      const picker = make({ values: { status, values: [] }, selection: oneOf('zone', 'north') });

      expect(picker.options.map((option) => [option.id, option.reason])).toEqual([['north', undefined]]);
      expect(picker.note).toBeUndefined();
    }
  });

  it('draws a chosen value with no reason while the list that is kept is read again', () => {
    const picker = make({ values: { status: 'loading', values: ['north'] }, selection: oneOf('zone', 'gone') });

    expect(picker.options.map((option) => [option.id, option.reason])).toEqual([['gone', undefined], ['north', undefined]]);
  });

  it('says a chosen value is chosen and a value that is only listed is not, in either list state, and a missing one is neither', () => {
    const settled = make({ values: ready('north', 'south'), selection: oneOf('zone', 'gone', 'north') });
    const unsettled = make({ values: { status: 'loading', values: ['north', 'south'] }, selection: oneOf('zone', 'gone', 'north') });
    const word = (picker: ReturnType<typeof make>, id: string) => picker.options.find((option) => option.id === id)?.state;

    expect(word(settled, 'north')).toEqual(word(unsettled, 'north'));
    expect(word(settled, 'north')).toEqual(word(unsettled, 'gone'));
    expect(word(settled, 'north')).not.toEqual(word(settled, 'south'));
    expect(word(settled, 'gone')).not.toEqual(word(settled, 'north'));
    expect(word(settled, 'gone')).not.toEqual(word(settled, 'south'));
  });

  it('says it in the picker of a dimension that takes one as well', () => {
    const picker = make({ dimension: tiers, values: ready('gold', 'silver'), selection: oneOf('tier', 'gold') });
    const word = (id: string) => picker.options.find((option) => option.id === id)?.state;

    expect(word('gold')).not.toEqual(word('silver'));
    expect(word('silver')).toEqual(word(ALL_OPTION));
  });

  describe('when the list could not be read', () => {
    it.each([
      ['RESOURCE_LIMIT', 'The list is too long to show. Type a name to choose it.'],
      ['UNSUPPORTED', 'The list is not offered here. Type a name to choose it.'],
      ['FORBIDDEN', 'You do not have access to the list. Type a name to choose it.'],
      ['UNAUTHORIZED', 'You do not have access to the list. Type a name to choose it.'],
      [undefined, 'The list could not be read. Type a name to choose it.'],
      ['SOMETHING_ELSE', 'The list could not be read. Type a name to choose it.'],
    ])('says why, by the code %s, and takes a typed name', (code, note) => {
      const picker = make({ values: { status: 'failed', values: [], code } });

      expect(picker.note).toBe(note);
      expect(picker.many?.accept).toBe(true);
    });

    it('still offers what was listed before, and draws a chosen value that was not in it with no reason', () => {
      const picker = make({ values: { status: 'failed', values: ['north'], code: undefined }, selection: oneOf('zone', 'typed') });

      expect(picker.options.map((option) => [option.id, option.reason])).toEqual([['north', undefined], ['typed', undefined]]);
      expect(picker.many?.accept).toBe(true);
    });
  });
});

describe('the picker of a dimension that takes one value', () => {
  it('offers every value first, then each value, and is on every value when none is chosen', () => {
    const picker = make({ dimension: tiers, values: ready('silver', 'gold') });

    expect(picker.many).toBeUndefined();
    expect(picker.options.map((option) => [option.id, option.label])).toEqual([
      [ALL_OPTION, 'All tiers'],
      ['gold', 'gold'],
      ['silver', 'silver'],
    ]);
    expect(picker.current).toBe(ALL_OPTION);
  });

  it('is on the value that is chosen, and says so for a value the list no longer holds', () => {
    const picker = make({ dimension: tiers, values: ready('gold'), selection: oneOf('tier', 'bronze') });

    expect(picker.current).toBe('bronze');
    expect(picker.options.map((option) => [option.id, option.reason])).toEqual([[ALL_OPTION, undefined], ['bronze', NOT_FOUND], ['gold', undefined]]);
  });

  it('tells the host the value that was chosen, and an empty choice for every value', () => {
    const onChange = vi.fn();
    const picker = make({ dimension: tiers, values: ready('gold'), onChange });

    picker.onChoose('gold');
    picker.onChoose(ALL_OPTION);

    expect(onChange.mock.calls).toEqual([[['gold']], [[]]]);
  });

  it('says that the list could not be read, with no word about typing, which this picker does not take', () => {
    const picker = make({ dimension: tiers, values: { status: 'failed', values: [], code: 'RESOURCE_LIMIT' } });

    expect(picker.note).toBe('The list is too long to show.');
    expect(picker.many).toBeUndefined();
  });
});
