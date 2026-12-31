import { describe, expect, it } from 'vitest';
import {
  facetsOf,
  givenName,
  headingOf,
  keptName,
  nameOf,
  shownName,
  titleOf,
} from './detailIdentity';

// The host knows no plugin: the object is invented (a widget in a bay), and so is its kind.
const definition = { kind: 'Widget', identity: { name: 'name', facets: ['bay', 'site'] } } as const;

describe('nameOf', () => {
  it('reads the parameter the definition names, trimmed', () => {
    expect(nameOf(definition, { name: '  lathe-4 ' })).toBe('lathe-4');
  });

  it('is empty when the route lacks it, or holds something that is not text', () => {
    expect(nameOf(definition, {})).toBe('');
    expect(nameOf(definition, { name: 4 })).toBe('');
    expect(nameOf(definition, { name: ['lathe-4'] })).toBe('');
  });
});

describe('titleOf', () => {
  it('is {name} · {Kind}, the name as one word and the kind as the platform spells it (design 16 TI1)', () => {
    expect(titleOf(definition, { name: 'lathe-4', bay: 'north' })).toBe('lathe-4 · Widget');
  });

  it('is the kind alone for a route with no name', () => {
    expect(titleOf(definition, { bay: 'north' })).toBe('Widget');
  });
});

describe('headingOf', () => {
  it("is the object's name, or the kind where the route names none: the page's one heading, and what the host says its menus are about", () => {
    expect(headingOf(definition, { name: ' lathe-4 ', bay: 'north' })).toBe('lathe-4');
    expect(headingOf(definition, { bay: 'north' })).toBe('Widget');
  });
});

describe('facetsOf', () => {
  it("lists the parameters the definition names that the route has, in the definition's order", () => {
    expect(facetsOf(definition, { name: 'lathe-4', site: 'plant-2', bay: 'north' })).toEqual([
      'north',
      'plant-2',
    ]);
  });

  it('leaves out a parameter the route lacks or leaves empty, and says each facet once', () => {
    expect(facetsOf(definition, { name: 'lathe-4', bay: ' ', site: 'plant-2' })).toEqual([
      'plant-2',
    ]);
    expect(
      facetsOf(
        { identity: { name: 'name', facets: ['bay', 'site'] } },
        { bay: 'north', site: 'north' },
      ),
    ).toEqual(['north']);
  });

  it('is empty for a definition with no facets', () => {
    expect(facetsOf({ identity: { name: 'name' } }, { name: 'lathe-4', bay: 'north' })).toEqual([]);
  });
});

describe('the name a page gives its object', () => {
  it('stands for the name of the route in the heading and the title', () => {
    expect(headingOf(definition, { name: 'w-0f1e' }, 'lathe-4')).toBe('lathe-4');
    expect(titleOf(definition, { name: 'w-0f1e' }, 'lathe-4')).toBe('lathe-4 · Widget');
    expect(headingOf(definition, { name: 'w-0f1e' })).toBe('w-0f1e');
  });

  it('is one line of text of at most 256 characters, and else none', () => {
    expect(givenName('  a\n b ')).toBe('a b');
    expect(givenName('x'.repeat(256))).toHaveLength(256);
    expect(givenName('safe\u202Emoc\u0000.live')).toBe('safemoc .live');
    for (const wrong of [undefined, null, 4, {}, '', '  ', '\u200b', 'x'.repeat(257)]) {
      expect(givenName(wrong)).toBeUndefined();
    }
  });

  // What the page draws its heading from (`useKeptObject`), as the states follow each other: `one` where the heading is the given name.
  it.each([
    [['ready'], 'one'],
    [['ready', 'loading'], undefined],
    [['ready', 'loading', 'failed'], 'one'],
    [['ready', 'read', 'failed'], 'one'],
    [['ready', 'failed', 'read'], undefined],
    [['ready', 'failed', 'read', 'failed'], 'one'],
    [['ready', 'failed', 'loading'], 'one'],
    [['ready', 'failed', 'loading', 'failed'], 'one'],
    [['ready', 'denied', 'loading'], undefined],
    [['ready', 'denied', 'failed'], undefined],
    [['ready', 'not-found', 'failed'], undefined],
    [['failed'], undefined],
    [['broken'], 'one'],
  ] as const)('is shown as the page shows its object: %j', (steps, shown) => {
    const answers = {
      ready: { state: { kind: 'ready' }, view: { name: 'one', tabs: {} } },
      broken: { state: { kind: 'failed' }, view: { name: 'one', tabs: {} } },
      read: { state: { kind: 'ready' }, view: undefined },
      loading: { state: { kind: 'loading' }, view: undefined },
      failed: { state: { kind: 'failed' }, view: undefined },
      denied: { state: { kind: 'denied' }, view: undefined },
      'not-found': { state: { kind: 'not-found' }, view: undefined },
    } as const;
    const last = steps.reduce<{ kept?: ReturnType<typeof keptName>; name?: string | undefined }>(
      ({ kept }, step) => {
        const now = keptName(kept, answers[step], 'a');
        return { kept: now, name: shownName(now, answers[step]) };
      },
      {},
    );
    expect(last.name).toBe(shown);
  });

  it('is the same value while nothing changed, and is none in another place', () => {
    const ready = { state: { kind: 'ready' }, view: { name: 'one', tabs: {} } } as const;
    const kept = keptName(undefined, ready, 'a');
    expect(keptName(kept, { ...ready, view: { ...ready.view } }, 'a')).toBe(kept);
    expect(keptName(kept, { state: { kind: 'failed' }, view: undefined }, 'b')).toBeUndefined();
  });
});
