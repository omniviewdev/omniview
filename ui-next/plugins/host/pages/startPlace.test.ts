import { describe, expect, it } from 'vitest';
import type { Description, TabRoute } from '../../../shell/core/tabs';
import { areaByRoute } from '../../../shell/core/tabs/area';
import { boot, stackPage } from '../../../shell/core/tabs/testing';
import { pagesIn, seenIn } from './startPlace';

const contributions = {
  area: areaByRoute,
  describe: (route: TabRoute): Description => {
    const name = route.kind === undefined ? route.params.name : undefined;
    return {
      title: 'Service',
      ...(typeof name === 'string' ? { context: { resource: { kind: 'Service', name } } } : {}),
    };
  },
};
const on = (connection: string, name?: string) =>
  stackPage(name === undefined ? 'services' : 'service', {
    connection,
    ...(name === undefined ? {} : { name }),
  });

describe('the pages of a place', () => {
  it('have the picture that the sidebar draws for their entry: its own visual over its glyph, or the tile of its connection', () => {
    const identity = { visual: 'conn:acme/north', name: 'north' };
    const pages = pagesIn([
      {
        id: 'group',
        label: 'Group',
        icon: 'folder',
        children: [
          { id: 'things', label: 'Things', icon: 'box', visual: 'type:acme/thing' },
          { id: 'plain', label: 'Plain', icon: 'server' },
        ],
      },
      { id: 'north', label: 'north', icon: 'server', identity },
    ]);
    expect(pages.map(({ id, subject }) => [id, subject])).toEqual([
      ['things', { visual: 'type:acme/thing', fallback: 'box' }],
      ['plain', { visual: undefined, fallback: 'server' }],
      ['north', { identity }],
    ]);
  });
});

describe('the objects seen lately in a connection', () => {
  it('come from its open and closed tabs, the ones shown last first, each once and ten at most', () => {
    const h = boot({ home: false });
    h.open(on('one', 'a'));
    h.open(on('one'));
    h.open(on('one', 'b'));
    h.open(on('two', 'other'));
    h.store.close(h.open(on('one', 'gone'), { how: 'new' }));
    h.store.activate(h.open(on('one', 'b'), { how: 'new' }));
    const names = () =>
      seenIn(h.state(), contributions, {
        plugin: 'stack',
        contribution: 'services',
        params: { connection: 'one' },
      }).map(({ name }) => name);
    expect(names()).toEqual(['b', 'a', 'gone']);

    for (let i = 0; i < 12; i += 1) {
      h.open(on('one', `n-${String(i)}`));
    }

    expect(names()).toHaveLength(10);
    expect(names()[0]).toBe('n-11');
  });
});
