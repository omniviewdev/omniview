import { describe, expect, it, vi } from 'vitest';
import type { ScopeDimensionV1, ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { ALL_OPTION, NOT_FOUND, pickerOf } from './picker';
import { deferred, tiers, zones, type Deferred } from './testing';
import { createScopeValues, type ScopeValuesState } from './values';

// The picker of a scope dimension (SC1): its words are the plugin's, its values are the backend's, and a value that is chosen stays chosen whether the backend lists it or not.

const any = (dimension: string): ScopeSelectionV1 => ({ dimension, match: 'any' });
const oneOf = (dimension: string, ...values: string[]): ScopeSelectionV1 => ({
  dimension,
  match: 'oneOf',
  values,
});
const ready = (...values: string[]): ScopeValuesState => ({ status: 'ready', values });

const make = (
  over: {
    dimension?: ScopeDimensionV1;
    values?: ScopeValuesState;
    selection?: ScopeSelectionV1;
    onChange?: (ids: readonly string[]) => void;
    onOpen?: () => void;
  } = {},
) => {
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
  it("says the plugin's words: its label, what the empty field says, and what an empty list says", () => {
    const picker = make();

    expect(picker.title).toBe('Zones');
    expect(picker.placeholder).toBe('Search zones');
    expect(picker.empty).toBe('No zones');
    expect(picker.icon).toBe('layers');
    expect(picker.many?.all).toBe('All zones');
  });

  it('lists the values A to Z, as people sort them, with none chosen as every value', () => {
    const picker = make({ values: ready('south', 'Zeta', 'north', 'zone10', 'zone2') });

    expect(picker.options.map((option) => option.label)).toEqual([
      'north',
      'south',
      'Zeta',
      'zone2',
      'zone10',
    ]);
    expect(picker.many?.chosen).toEqual([]);
    expect(picker.options.every((option) => option.reason === undefined)).toBe(true);
    expect(picker.note).toBeUndefined();
    expect(picker.many?.accept).toBeUndefined();
  });

  it('keeps a chosen value that the list no longer holds, chosen, with the reason', () => {
    const picker = make({
      values: ready('north', 'south'),
      selection: oneOf('zone', 'gone', 'north'),
    });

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

  // Nothing is known of a value before a list was read: the first open in a window says a chosen value is chosen and no more, and says it is not found only of a list.
  it('keeps a chosen value in its place among the others, and draws it with no reason, while no list was read: nothing is known of it', () => {
    const unread: readonly ScopeValuesState[] = [
      { status: 'idle', values: [] },
      { status: 'loading', values: [], kept: false },
    ];
    for (const values of unread) {
      const picker = make({ values, selection: oneOf('zone', 'north') });

      expect(picker.options.map((option) => [option.id, option.reason])).toEqual([
        ['north', undefined],
      ]);
      expect(picker.note).toBeUndefined();
    }
  });

  // The open of a picker reads the list again, and the host's watch reads it again when it changes: the state is `loading` over the list that was read, which is still the best the window knows. A value that list did not hold said it was not found a moment
  // before and says it again after, so the row is never drawn as chosen for the frames in between.
  it('keeps saying a chosen value is not found while the list that was read is read again', () => {
    const picker = make({
      values: { status: 'loading', values: ['north'], kept: true },
      selection: oneOf('zone', 'gone'),
    });

    expect(picker.options.map((option) => [option.id, option.reason])).toEqual([
      ['gone', NOT_FOUND],
      ['north', undefined],
    ]);
  });

  it('tells a list that was read and is empty from one that was never read: a value is not found in the one, and nothing is known of it in the other', () => {
    const empty = make({
      values: { status: 'loading', values: [], kept: true },
      selection: oneOf('zone', 'gone'),
    });
    const never = make({
      values: { status: 'loading', values: [], kept: false },
      selection: oneOf('zone', 'gone'),
    });
    const done = make({ values: ready(), selection: oneOf('zone', 'gone') });

    expect(empty.options.map((option) => option.reason)).toEqual([NOT_FOUND]);
    expect(done.options.map((option) => option.reason)).toEqual([NOT_FOUND]);
    expect(never.options.map((option) => option.reason)).toEqual([undefined]);
  });

  it('says a chosen value is chosen and a value that is only listed is not, in either list state, and a missing one is neither', () => {
    const settled = make({
      values: ready('north', 'south'),
      selection: oneOf('zone', 'gone', 'north'),
    });
    const unsettled = make({
      values: { status: 'loading', values: ['north', 'south'], kept: true },
      selection: oneOf('zone', 'gone', 'north'),
    });
    const word = (picker: ReturnType<typeof make>, id: string) =>
      picker.options.find((option) => option.id === id)?.state;

    for (const id of ['gone', 'north', 'south']) {
      expect(word(unsettled, id)).toEqual(word(settled, id));
    }

    expect(word(settled, 'north')).not.toEqual(word(settled, 'south'));
    expect(word(settled, 'gone')).not.toEqual(word(settled, 'north'));
    expect(word(settled, 'gone')).not.toEqual(word(settled, 'south'));
  });

  it('says it in the picker of a dimension that takes one as well', () => {
    const picker = make({
      dimension: tiers,
      values: ready('gold', 'silver'),
      selection: oneOf('tier', 'gold'),
    });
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
      const picker = make({ values: { status: 'failed', values: [], code, kept: false } });

      expect(picker.note).toBe(note);
      expect(picker.many?.accept).toBe(true);
    });

    it('still offers what was listed before, and says a chosen value that list did not hold is not found: the list that is kept was read', () => {
      const picker = make({
        values: { status: 'failed', values: ['north'], code: undefined, kept: true },
        selection: oneOf('zone', 'typed'),
      });

      expect(picker.options.map((option) => [option.id, option.reason])).toEqual([
        ['north', undefined],
        ['typed', NOT_FOUND],
      ]);
      expect(picker.many?.accept).toBe(true);
    });

    it('draws a chosen value, typed in, with no reason when no list was ever read', () => {
      const picker = make({
        values: { status: 'failed', values: [], code: undefined, kept: false },
        selection: oneOf('zone', 'typed'),
      });

      expect(picker.options.map((option) => [option.id, option.reason])).toEqual([
        ['typed', undefined],
      ]);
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
    const picker = make({
      dimension: tiers,
      values: ready('gold'),
      selection: oneOf('tier', 'bronze'),
    });

    expect(picker.current).toBe('bronze');
    expect(picker.options.map((option) => [option.id, option.reason])).toEqual([
      [ALL_OPTION, undefined],
      ['bronze', NOT_FOUND],
      ['gold', undefined],
    ]);
  });

  it('tells the host the value that was chosen, and an empty choice for every value', () => {
    const onChange = vi.fn();
    const picker = make({ dimension: tiers, values: ready('gold'), onChange });

    picker.onChoose?.('gold');
    picker.onChoose?.(ALL_OPTION);

    expect(onChange.mock.calls).toEqual([[['gold']], [[]]]);
  });

  it('says that the list could not be read, with no word about typing, which this picker does not take', () => {
    const picker = make({
      dimension: tiers,
      values: { status: 'failed', values: [], code: 'RESOURCE_LIMIT', kept: false },
    });

    expect(picker.note).toBe('The list is too long to show.');
    expect(picker.many).toBeUndefined();
  });
});

// The picker over the store it is made from, the way the window makes it: opening a picker reads the list, and the picker is drawn from the state of that read from the first frame.
describe('the picker while its list is read again', () => {
  it('says a chosen value that the list does not hold is not found in every frame of the open, the read being in flight: the first frame too', async () => {
    const reads: Array<Deferred<readonly string[]>> = [];
    const store = createScopeValues(async () => {
      const answer = deferred<readonly string[]>();
      reads.push(answer);
      return answer.promise;
    });
    const selection = oneOf('zone', 'a', 'x');
    const rows = () =>
      make({ values: store.get('acme', 'k1', 'zone'), selection }).options.map((option) => [
        option.id,
        option.reason,
      ]);
    const settled = [
      ['a', undefined],
      ['b', undefined],
      ['x', NOT_FOUND],
    ];

    const first = store.refresh('acme', 'k1', 'zone');
    expect(rows()).toEqual([
      ['a', undefined],
      ['x', undefined],
    ]);
    reads[0]?.resolve(['a', 'b']);
    await first;
    expect(rows()).toEqual(settled);

    // The picker opens: the read starts, and the state is loading over the list that was read.
    const second = store.refresh('acme', 'k1', 'zone');
    expect(store.get('acme', 'k1', 'zone').status).toBe('loading');
    expect(rows()).toEqual(settled);
    reads[1]?.resolve(['a', 'b']);
    await second;
    expect(rows()).toEqual(settled);

    // The same while a read that fails is the last: the list is the one that was read.
    const third = store.refresh('acme', 'k1', 'zone');
    reads[2]?.reject(new Error('down'));
    await third;
    expect(store.get('acme', 'k1', 'zone').status).toBe('failed');
    expect(rows()).toEqual(settled);
  });
});
