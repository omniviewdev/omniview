// The selection of a paged picker is a value: rules (what a search says), rows named one by one, and rows left out. The picker edits a draft of it, and reads a row's tick
// from it with no help from the catalog, so the rules are read here with the matcher the catalog's own search uses (LOGS-MS 3.3).
import { describe, expect, it } from 'vitest';
import * as part from './index';
import type { PagedPickerRow, PagedPickerSelection } from './types';
import {
  NO_SELECTION,
  selectionMatchesRow,
  matchesRule,
  ruleOfQuery,
  sameSelection,
  selectAllMatching,
  selectRows,
  setChecked,
} from './selection';

const row = (
  id: string,
  values: Record<string, string> = {},
  over: Partial<PagedPickerRow> = {},
): PagedPickerRow => ({ id, label: `${id} label`, values, ...over });

const WEB = row('web-1', { group: 'web', zone: 'north' }, { default: true });
const WEB_2 = row('web-2', { group: 'web', zone: 'south' }, { default: true });
const DB = row('db-1', { group: 'data', zone: 'north' }, { default: false });
const BARE = row('bare-1');

const with_ = (over: Partial<PagedPickerSelection>): PagedPickerSelection => ({
  ...NO_SELECTION,
  ...over,
});

describe('matchesRule', () => {
  it('matches every row for a rule that says nothing', () => {
    expect([WEB, DB, BARE].map((entry) => matchesRule({}, entry))).toEqual([true, true, true]);
  });

  it('reads the text as a case-insensitive substring of the label, the id and the values, and of nothing else', () => {
    expect(matchesRule({ text: 'WEB' }, WEB)).toBe(true);
    expect(matchesRule({ text: 'label' }, DB)).toBe(true);
    expect(matchesRule({ text: 'north' }, DB)).toBe(true);
    expect(matchesRule({ text: 'south' }, DB)).toBe(false);
    // The keys of the values are not text of the row: only what they hold is.
    expect(matchesRule({ text: 'zone' }, DB)).toBe(false);
  });

  it('is OR inside one filter and AND across filters, and a row without the key fails a positive filter and passes a negated one', () => {
    const north = { key: 'zone', values: ['north'] };
    const web = { key: 'group', values: ['web', 'edge'] };
    expect(matchesRule({ where: [web] }, WEB)).toBe(true);
    expect(matchesRule({ where: [web] }, DB)).toBe(false);
    expect(matchesRule({ where: [web, north] }, WEB)).toBe(true);
    expect(matchesRule({ where: [web, north] }, WEB_2)).toBe(false);
    expect(matchesRule({ where: [web] }, BARE)).toBe(false);
    expect(matchesRule({ where: [{ ...web, not: true }] }, BARE)).toBe(true);
    expect(matchesRule({ where: [{ ...web, not: true }] }, WEB)).toBe(false);
    expect(matchesRule({ where: [{ ...web, not: true }] }, DB)).toBe(true);
  });

  it('keeps a rule for the default set to the rows that say they are in it, and combines it with the other parts', () => {
    expect(matchesRule({ defaultsOnly: true }, WEB)).toBe(true);
    expect(matchesRule({ defaultsOnly: true }, DB)).toBe(false);
    expect(matchesRule({ defaultsOnly: true }, BARE)).toBe(false);
    expect(matchesRule({ defaultsOnly: true, text: 'web-2' }, WEB)).toBe(false);
    expect(matchesRule({ defaultsOnly: true, text: 'web-2' }, WEB_2)).toBe(true);
  });
});

describe('selectionMatchesRow', () => {
  it('is a row a rule covers or the selection names, and never a row it leaves out', () => {
    const selection = with_({ rules: [{ text: 'web' }], include: ['db-1'], exclude: ['web-2'] });
    expect(selectionMatchesRow(selection, WEB)).toBe(true);
    expect(selectionMatchesRow(selection, WEB_2)).toBe(false);
    expect(selectionMatchesRow(selection, DB)).toBe(true);
    expect(selectionMatchesRow(selection, BARE)).toBe(false);
    // Leaving a row out wins over naming it.
    expect(selectionMatchesRow(with_({ include: ['db-1'], exclude: ['db-1'] }), DB)).toBe(false);
  });

  it('is nothing for a selection with nothing in it', () => {
    expect(selectionMatchesRow(NO_SELECTION, WEB)).toBe(false);
  });

  it('is what the part exports, so that a caller can answer for a row it holds with the matcher of the picker', () => {
    expect(part.selectionMatchesRow).toBe(selectionMatchesRow);
  });

  it('reads the text of a rule trimmed and case-folded by the language: a server that does neither answers differently for a rule the picker did not write', () => {
    expect(selectionMatchesRow(with_({ rules: [{ text: '  WEB ' }] }), WEB)).toBe(true);
    // JavaScript maps the case of a whole text (the dotted capital I becomes "i" and a combining dot), where the SDK's matcher lowers one character at a time.
    expect(
      selectionMatchesRow(with_({ rules: [{ text: 'İ' }] }), row('x', {}, { label: 'i\u0307' })),
    ).toBe(true);
  });
});

describe('setChecked', () => {
  it('names a row no rule covers, and forgets it when it is left again', () => {
    const named = setChecked(NO_SELECTION, DB, true);
    expect(named).toEqual({ rules: [], include: ['db-1'], exclude: [] });
    expect(setChecked(named, DB, false)).toEqual(NO_SELECTION);
  });

  it('leaves out a row a rule covers, and takes it back by forgetting the exclusion: the rule is what selects it, nothing is named', () => {
    const rules = with_({ rules: [{ text: 'web' }] });
    const left = setChecked(rules, WEB, false);
    expect(left).toEqual({ rules: [{ text: 'web' }], include: [], exclude: ['web-1'] });
    expect(selectionMatchesRow(left, WEB)).toBe(false);
    const back = setChecked(left, WEB, true);
    expect(back).toEqual(rules);
    expect(selectionMatchesRow(back, WEB)).toBe(true);
  });

  it('names a row that is left out and that no rule covers when it is ticked: the exclusion goes and the row is named', () => {
    const selection = with_({ exclude: ['db-1'] });
    expect(setChecked(selection, DB, true)).toEqual({ rules: [], include: ['db-1'], exclude: [] });
  });

  it('keeps the name of a row a rule covers when it is left, and puts the exclusion beside it: the exclusion wins, and ticking the row again takes it out and leaves the name where it was', () => {
    const pinned = with_({ rules: [{ text: 'web' }], include: ['web-1'] });
    expect(setChecked(pinned, WEB, true)).toBe(pinned);
    const left = setChecked(pinned, WEB, false);
    expect(left).toEqual({ rules: [{ text: 'web' }], include: ['web-1'], exclude: ['web-1'] });
    expect(selectionMatchesRow(left, WEB)).toBe(false);
    const back = setChecked(left, WEB, true);
    expect(back).toEqual(pinned);
    expect(sameSelection(back, pinned)).toBe(true);
  });

  it('forgets the name of a row no rule covers when it is left: nothing else says that it was chosen', () => {
    const named = with_({ rules: [{ text: 'web' }], include: ['db-1'] });
    expect(setChecked(named, DB, false)).toEqual({
      rules: [{ text: 'web' }],
      include: [],
      exclude: [],
    });
  });

  it('is the same selection when the row is as asked, and never edits the one it was given', () => {
    const selection = with_({ rules: [{ text: 'web' }], include: ['db-1'] });
    expect(setChecked(selection, WEB, true)).toBe(selection);
    expect(setChecked(selection, BARE, false)).toBe(selection);
    const before = JSON.stringify(selection);
    setChecked(selection, WEB, false);
    setChecked(selection, DB, false);
    expect(JSON.stringify(selection)).toBe(before);
  });
});

describe('ruleOfQuery', () => {
  it('is the trimmed text and the filters of a search, and leaves out what it does not say', () => {
    expect(ruleOfQuery('  web ', [{ key: 'zone', values: ['north'] }])).toEqual({
      text: 'web',
      where: [{ key: 'zone', values: ['north'] }],
    });
    expect(ruleOfQuery('web', [])).toEqual({ text: 'web' });
    expect(ruleOfQuery('   ', [{ key: 'zone', values: ['north'] }])).toEqual({
      where: [{ key: 'zone', values: ['north'] }],
    });
    expect(ruleOfQuery('', [])).toEqual({});
  });
});

describe('selectAllMatching', () => {
  it('appends the rule of the search once, and the same search again adds nothing', () => {
    const once = selectAllMatching(NO_SELECTION, 'web', [{ key: 'zone', values: ['north'] }]);
    expect(once.rules).toEqual([{ text: 'web', where: [{ key: 'zone', values: ['north'] }] }]);
    const twice = selectAllMatching(once, 'web', [{ key: 'zone', values: ['north'] }]);
    expect(twice).toBe(once);
    expect(twice.rules).toHaveLength(1);
  });

  it('takes two searches that differ only in the order of their filters and the spaces round the text for one', () => {
    const group = { key: 'group', values: ['web'] };
    const once = selectAllMatching(NO_SELECTION, 'web', [
      { key: 'zone', values: ['north', 'south'] },
      group,
    ]);
    const again = selectAllMatching(once, ' web  ', [
      group,
      { key: 'zone', values: ['south', 'north'] },
    ]);
    expect(again).toBe(once);
  });

  it('adds the rule to the others and keeps the rows named and left out: the rule does not replace what the user did', () => {
    const before = with_({
      rules: [{ defaultsOnly: true }],
      include: ['db-1'],
      exclude: ['web-2'],
    });
    const after = selectAllMatching(before, 'api', []);
    expect(after).toEqual({
      rules: [{ defaultsOnly: true }, { text: 'api' }],
      include: ['db-1'],
      exclude: ['web-2'],
    });
  });

  it('ticks the rows it covers, with no catalog to ask', () => {
    const after = selectAllMatching(NO_SELECTION, 'web', []);
    expect([WEB, WEB_2, DB].map((entry) => selectionMatchesRow(after, entry))).toEqual([
      true,
      true,
      false,
    ]);
  });

  it('selects every row for a search that says nothing', () => {
    const after = selectAllMatching(NO_SELECTION, '', []);
    expect(after.rules).toEqual([{}]);
    expect(selectionMatchesRow(after, BARE)).toBe(true);
  });
});

describe('selectRows', () => {
  it('names the rows that are not ticked, in the order they were given, and leaves the ticked ones alone', () => {
    const selection = with_({ rules: [{ text: 'web' }], include: ['db-1'], exclude: ['web-2'] });
    const after = selectRows(selection, [WEB, WEB_2, DB, BARE]);
    // web-2 was left out and a rule covers it: the exclusion goes. bare-1 is covered by nothing: it is named.
    expect(after).toEqual({ rules: [{ text: 'web' }], include: ['db-1', 'bare-1'], exclude: [] });
    expect([WEB, WEB_2, DB, BARE].every((entry) => selectionMatchesRow(after, entry))).toBe(true);
  });

  it('is the same selection when every row is ticked already', () => {
    const selection = with_({ include: ['web-1', 'db-1'] });
    expect(selectRows(selection, [WEB, DB])).toBe(selection);
  });
});

describe('sameSelection', () => {
  it('compares rules, names and exclusions as sets: the order they were made in is no difference', () => {
    const a = with_({
      rules: [{ text: 'a' }, { text: 'b', where: [{ key: 'k', values: ['x', 'y'] }] }],
      include: ['1', '2'],
      exclude: ['3'],
    });
    const b = with_({
      rules: [{ text: 'b', where: [{ key: 'k', values: ['y', 'x'] }] }, { text: 'a' }],
      include: ['2', '1'],
      exclude: ['3'],
    });
    expect(sameSelection(a, b)).toBe(true);
    expect(sameSelection(a, with_({ ...b, exclude: [] }))).toBe(false);
    expect(sameSelection(a, with_({ ...b, rules: [{ text: 'a' }] }))).toBe(false);
  });

  it('reads an absent flag as the false one', () => {
    expect(sameSelection(with_({ rules: [{ defaultsOnly: false }] }), with_({ rules: [{}] }))).toBe(
      true,
    );
    expect(sameSelection(with_({ rules: [{ defaultsOnly: true }] }), with_({ rules: [{}] }))).toBe(
      false,
    );
  });
});
