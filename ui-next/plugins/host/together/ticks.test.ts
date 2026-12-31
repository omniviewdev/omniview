import { describe, expect, it } from 'vitest';
import { connection, saidOf } from '../home/homeTesting';
import { tickButton, tickRows } from './ticks';

const reaches = { one: 'cluster', other: 'clusters' };
const row = (name: string, down = false) => ({ name, down });

describe('the button of the ticks', () => {
  it('says what its press does, and what it connects by it', () => {
    const say = (...rows: ReadonlyArray<ReturnType<typeof row>>) => tickButton(rows, reaches);
    expect(say(row('eu'))).toEqual({ label: 'Show clusters', off: 'Tick 2 or more' });
    expect(say(row('eu'), row('us'))).toEqual({ label: 'Show 2 clusters', off: undefined });
    expect(say(row('eu'), row('prod-us', true)).label).toBe('Connect prod-us and show 2 clusters');
    expect(say(row('a'), row('b'), row('c', true), row('d', true), row('e', true)).label).toBe(
      'Connect 3 and show 5 clusters',
    );
  });
});

describe('the rows that can be ticked', () => {
  const eu = connection('cloud', 'eu', 'eu');
  const us = connection('cloud', 'us', 'us', 'unauthorized');
  const lab = connection('cloud', 'lab', 'lab', 'disconnected');
  const other = connection('elsewhere', 'x', 'x');
  const all = [eu, us, lab, other];
  const home = saidOf(all, {
    folders: [
      {
        key: 'store',
        name: 'Store',
        of: [
          ['cloud', 'eu'],
          ['cloud', 'us'],
          ['elsewhere', 'x'],
        ],
      },
    ],
  });

  it('are those of the same app, the ticked ones first and each once', () => {
    const sections = tickRows({ plugin: 'cloud', home, connections: all, ticked: ['eu'] });
    expect(sections.map(({ label, rows }) => [label, ...rows.map(({ name }) => name)])).toEqual([
      ['In this list', 'eu'],
      ['Store', 'us'],
      ['In no folder', 'lab'],
    ]);
  });

  it('say an environment with the doubt that there is of it', () => {
    const doubted = {
      ...home,
      rows: home.rows.map((one) =>
        one.key === 'us'
          ? { ...one, word: 'staging', production: false, doubt: 'replaced' as const }
          : one,
      ),
    };
    const rows = tickRows({ plugin: 'cloud', home: doubted, connections: all, ticked: [] });
    const us = rows.flatMap((section) => section.rows).find(({ name }) => name === 'us');
    expect(us?.environment).toEqual({ word: 'staging', production: false, doubt: 'replaced' });
  });

  it('say which of them the button would connect', () => {
    const [{ rows }] = tickRows({ plugin: 'cloud', home: undefined, connections: all, ticked: [] });
    expect(rows.map(({ name, down }) => [name, down])).toEqual([
      ['eu', false],
      ['us', true],
      ['lab', true],
    ]);
  });
});
