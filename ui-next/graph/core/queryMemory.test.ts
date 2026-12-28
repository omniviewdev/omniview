import { describe, expect, it } from 'vitest';
import type { PageMemory } from '../../page';
import { fitsUtf8 } from '../../shell/core/tabs/json';
import { LIMITS } from '../../shell/core/tabs/types';
import { fakeMemory } from '../testing';
import { MOST_TABS, readQuery, STATEMENT_BYTES, writeQuery, type Draft } from './queryMemory';

const tab = (id: string, statement: string, params: Record<string, string> = {}): Draft => ({
  id,
  statement,
  params,
});

/** The memory as the shell makes it: what is written is read back as a new object, and one that was copied does not carry the lineage of the one it came from. */
const kept = (memory: PageMemory): Readonly<Record<string, unknown>> => {
  const held = memory.read();
  return typeof held === 'object' && held !== null ? (held as Record<string, unknown>) : {};
};

describe('the statement tabs in the memory of a Graph tab', () => {
  it('read back as written: the texts, the parameters, the order and the tab that was open', () => {
    const memory = fakeMemory();
    const tabs = [tab('1', 'RETURN 1'), tab('4', 'RETURN $a', { a: '7' }), tab('9', '')];
    writeQuery(memory, {}, tabs, '4');

    expect(readQuery(kept(memory))).toEqual({ tabs, active: '4' });
  });

  it('open one empty tab when the memory holds none, and the first when the one that was open is not there', () => {
    expect(readQuery({})).toEqual({ tabs: [tab('1', '')], active: '1' });
    expect(readQuery({ statementTabs: [], statementTab: '1' })).toEqual({
      tabs: [tab('1', '')],
      active: '1',
    });
    expect(
      readQuery({
        statementTabs: [
          { id: 'a', statement: 'RETURN 1', params: [] },
          { id: 'b', statement: 'RETURN 2', params: [] },
        ],
        statementTab: 'z',
      }),
    ).toMatchObject({ active: 'a' });
  });

  it('drop what is not a tab, a tab whose id was seen, and every tab past the twelfth', () => {
    const many = Array.from({ length: MOST_TABS + 3 }, (_, index) => ({
      id: String(index),
      statement: `RETURN ${index}`,
      params: [],
    }));
    const read = readQuery({
      statementTabs: [
        7,
        null,
        { id: 'a', statement: 3, params: [] },
        { id: 'x', statement: 'RETURN 0', params: [['x']] },
        { id: 'b', statement: 'RETURN 1', params: [] },
        { id: 'b', statement: 'RETURN 2', params: [] },
        ...many,
      ],
      statementTab: 'b',
    });

    expect(read.tabs.map(({ id }) => id)).toEqual(
      ['b', ...many.map(({ id }) => id)]
        .slice(0, MOST_TABS)
        .filter((id, index, ids) => ids.indexOf(id) === index),
    );
    expect(read.tabs).toHaveLength(MOST_TABS);
    expect(read.tabs[0]).toEqual(tab('b', 'RETURN 1'));
  });

  it('keep a name that the tab reserves as a parameter, never as a member of the object', () => {
    const memory = fakeMemory();
    writeQuery(memory, {}, [tab('1', 'RETURN $constructor', { constructor: '1' })], '1');
    const read = readQuery(kept(memory)).tabs[0]?.params;

    expect(Object.hasOwn(read ?? {}, 'constructor')).toBe(true);
    expect(read?.constructor).toBe('1');
  });

  it('keeps no answer: the state holds the tabs’ texts and parameters, and nothing of what ran', () => {
    const memory = fakeMemory();
    writeQuery(memory, { display: 'list' }, [tab('1', 'RETURN 1')], '1');

    expect(Object.keys(kept(memory)).sort()).toEqual(['display', 'statementTab', 'statementTabs']);
  });

  it('keep the tabs that do not fit the state of the tab in its lineage, and the first ones in the state too', () => {
    const memory = fakeMemory();
    const big = (mark: string) => `RETURN '${mark}${'x'.repeat(9 * 1024)}'`;
    const tabs = [tab('1', big('a')), tab('2', big('b')), tab('3', big('c'))];
    writeQuery(memory, {}, tabs, '3');
    const state = kept(memory);

    expect(fitsUtf8(JSON.stringify(state), LIMITS.pageStateBytes)).toBe(true);
    expect(readQuery(state)).toEqual({ tabs, active: '3' });
    // The state without its lineage (a copy of the data) holds what fit, and falls back to the first tab when the open one did not.
    const bare = readQuery(JSON.parse(JSON.stringify(state)) as Record<string, unknown>);
    expect(bare.tabs.map(({ id }) => id)).toEqual(['1']);
    expect(bare.active).toBe('1');
  });

  it('give a new saved view to a change of the overflow alone, so that a view of the history that shares the old one keeps its text', () => {
    const memory = fakeMemory();
    const big = (mark: string) => `RETURN '${mark}${'x'.repeat(9 * 1024)}'`;
    writeQuery(memory, {}, [tab('1', big('a')), tab('2', big('b'))], '1');
    const before = kept(memory);
    writeQuery(memory, before, [tab('1', big('a')), tab('2', big('c'))], '1');
    const after = kept(memory);

    expect(after).not.toBe(before);
    expect(readQuery(before).tabs[1]?.statement).toContain('b');
    expect(readQuery(after).tabs[1]?.statement).toContain('c');
  });

  it('give up the text of a tab over 16 KiB, which no lineage keeps, and keep the others', () => {
    const memory = fakeMemory();
    const tabs = [
      tab('1', `RETURN '${'y'.repeat(STATEMENT_BYTES)}'`),
      tab('2', 'RETURN 2'),
      tab('3', 'RETURN 3', { p: '1' }),
    ];
    writeQuery(memory, {}, tabs, '2');
    const read = readQuery(kept(memory));

    expect(
      read.tabs.map(({ id, statement }) => [id, statement === '' ? '' : statement.slice(0, 8)]),
    ).toEqual([
      ['1', ''],
      ['2', 'RETURN 2'],
      ['3', 'RETURN 3'],
    ]);
    expect(read.active).toBe('2');
  });
});
