import { describe, expect, it } from 'vitest';
import { connectionArea } from '../../../shell/core/tabs';
import { connection, saidOf } from '../home/homeTesting';
import { switcherOf, type SwitcherInput } from './switcher';

const area = (key: string, plugin = 'harbour') => connectionArea(plugin, key);
const cluster = (key: string) => connection('harbour', key, key);
const all = [
  ...['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i'].map(cluster),
  connection('cloud', 'z', 'z'),
];
const said = (over: Partial<SwitcherInput> = {}) =>
  switcherOf({
    home: saidOf(all, {
      folders: [
        {
          key: 'shop',
          name: 'Shop',
          of: ['a', 'b', 'c', 'd', 'e', 'f', 'g'].map((key) => ['harbour', key] as const),
        },
      ],
      recents: [
        ['cloud', 'z'],
        ['harbour', 'b'],
      ],
    }),
    connections: all,
    here: area('a'),
    before: area('c'),
    open: new Set([area('c')]),
    appName: (plugin) => (plugin === 'harbour' ? 'Harbour' : 'Cloud'),
    ...over,
  }).map(({ label, rows }) => [label, rows.map(({ name }) => name).join('')]);

describe('what the switcher offers', () => {
  it('is every connection once, the nearest first', () => {
    expect(said()).toEqual([
      ['This one', 'a'],
      ['Back to', 'c'],
      ['Shop', 'bdefg'],
      ['Recent', 'z'],
      ['More of Harbour', 'hi'],
    ]);
  });

  it('is by app where no connection is on screen and the host has said nothing', () => {
    expect(said({ home: undefined, here: 'home', before: undefined })).toEqual([
      ['Harbour', 'abcdefghi'],
      ['Cloud', 'z'],
    ]);
  });

  it('has nothing to go back to once that connection is gone', () => {
    expect(said({ before: area('gone') }).map(([label]) => label)).not.toContain('Back to');
  });
});
