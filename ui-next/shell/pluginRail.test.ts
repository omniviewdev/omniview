import { describe, expect, it } from 'vitest';
import type { ContributionV1, RailV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { unloadedFailure, type LoadFailure } from '../plugins/loader/failure';
import type { PluginEntry } from '../plugins/loader/pluginStore';
import {
  categoryGlyphOf,
  compareRail,
  currentRail,
  DEFAULT_RAIL_ICON,
  failedOf,
  fallbackGlyphOf,
  inRailOrder,
  listedOf,
  railOf,
} from './pluginRail';

// The one order of what plugins contribute (R2): the rail's. The rail itself is read through the window (`PluginHost.test.tsx`, "the rail"); what is held here is the list every other kind of
// contribution takes its order from, `inRailOrder`, and that it is a function of what the plugins say and of nothing about how they were listed or when they arrived.

const contribution = (name: string, rail: true | RailV1 | undefined): ContributionV1 => ({
  plugin: { name },
  rail,
  sidebar: { label: name, title: name, nodes: [] },
  pages: {},
  home: 'items',
});

const ready = (id: string, name: string, order: number | undefined): PluginEntry => ({
  id,
  name,
  phase: 'ready',
  contribution: contribution(name, order === undefined ? undefined : { icon: 'layers', order }),
});
const loading = (id: string): PluginEntry => ({ id, name: id, phase: 'loading' });
const failure: LoadFailure = {
  kind: 'missing',
  message: "The plugin's interface could not be read.",
};
const failed = (id: string): PluginEntry => ({ id, name: id, phase: 'failed', failure });

const ids = (entries: readonly PluginEntry[]): string[] => entries.map((entry) => entry.id);

/** Every order `items` can be listed in. */
function permutations<T>(items: readonly T[]): T[][] {
  if (items.length <= 1) {
    return [[...items]];
  }

  return items.flatMap((item, index) =>
    permutations([...items.slice(0, index), ...items.slice(index + 1)]).map((rest) => [
      item,
      ...rest,
    ]),
  );
}

describe('the order of what plugins contribute (R2)', () => {
  const entries = [
    ready('d-none', 'Delta', undefined),
    ready('c-late', 'Charlie', 30),
    ready('a-first', 'Alpha', 10),
    ready('b-second', 'Bravo', 20),
    ready('e-none', 'Echo', undefined),
  ];
  const WANTED = ['a-first', 'b-second', 'c-late', 'd-none', 'e-none'];

  it('lists the plugins that contribute in the order of the rail: the lowest place first, the plugins that declare none after them by name', () => {
    expect(ids(inRailOrder(entries))).toEqual(WANTED);
    expect(ids(inRailOrder(entries))).toEqual(railOf(entries).map((entry) => entry.id));
  });

  it('is the same list in every order the plugins can be listed in: nothing about how they are listed, or which of them loaded first, is in it', () => {
    for (const listed of permutations(entries)) {
      expect(ids(inRailOrder(listed)), ids(listed).join(' ')).toEqual(WANTED);
    }
  });

  it('puts a plugin that arrives later where the rail puts it, and does not move the others among themselves', () => {
    const early = [ready('b-second', 'Bravo', 20), ready('c-late', 'Charlie', 30)];
    expect(ids(inRailOrder(early))).toEqual(['b-second', 'c-late']);
    // The rail's first plugin arrives last, in the middle of the others' declared places, and ahead of every one of them.
    expect(ids(inRailOrder([...early, ready('a-first', 'Alpha', 10)]))).toEqual([
      'a-first',
      'b-second',
      'c-late',
    ]);
    expect(ids(inRailOrder([...early, ready('bb-mid', 'Between', 25)]))).toEqual([
      'b-second',
      'bb-mid',
      'c-late',
    ]);
  });

  it('puts the plugins that do not contribute after the ones that do, as they were listed: a plugin that is loading or did not load has no place in the rail', () => {
    const mixed = [
      loading('z-loading'),
      ready('b-second', 'Bravo', 20),
      failed('y-failed'),
      ready('a-first', 'Alpha', 10),
    ];
    expect(ids(inRailOrder(mixed))).toEqual(['a-first', 'b-second', 'z-loading', 'y-failed']);
  });

  it('moves a plugin from the end to its place when it finishes loading', () => {
    const second = ready('b-second', 'Bravo', 20);
    expect(ids(inRailOrder([loading('a-first'), second]))).toEqual(['b-second', 'a-first']);
    expect(ids(inRailOrder([ready('a-first', 'Alpha', 10), second]))).toEqual([
      'a-first',
      'b-second',
    ]);
  });

  it("settles equal places by the rail's own tie-break: the name, compared as plain text, and then the id", () => {
    const tied = [ready('z-1', 'same', 10), ready('a-2', 'Same', 10), ready('m-3', 'same', 10)];
    const sorted = [...railOf(tied)].sort(compareRail).map((entry) => entry.id);
    for (const listed of permutations(tied)) {
      expect(ids(inRailOrder(listed))).toEqual(sorted);
    }
  });
});

describe("the mark of an entry: the plugin's own icon, and the state as a badge on it", () => {
  const ICON = '/_/plugins/alpha/icon?v=0123';

  it('carries the icon the host serves for a plugin that contributes, and none for one that declares none', () => {
    const [withIcon, without] = railOf([
      { ...ready('alpha', 'Alpha', 1), iconUrl: ICON },
      ready('beta', 'Beta', 2),
    ]);

    expect(withIcon).toMatchObject({ id: 'alpha', icon: 'layers', image: ICON });
    expect(withIcon).not.toHaveProperty('status');
    expect(without).not.toHaveProperty('image');
  });

  it('keeps the icon of a plugin that did not load and puts the fault on it, as a badge, in the place of no glyph of its own', () => {
    const [entry] = failedOf([{ ...failed('alpha'), iconUrl: ICON }]);

    expect(entry).toMatchObject({
      id: 'alpha',
      icon: DEFAULT_RAIL_ICON,
      image: ICON,
      status: 'error',
      problem: failure.message,
    });
  });

  it('puts the loader on the icon of a plugin that is starting again, which is work and no fault, and the error on every other way of being gone', () => {
    const gone = (cause: 'crashed' | 'reloaded' | 'failed' | 'timeout'): PluginEntry => ({
      id: cause,
      name: cause,
      phase: 'failed',
      failure: unloadedFailure(cause),
      iconUrl: ICON,
    });

    expect(failedOf([gone('reloaded')])[0]).toMatchObject({ status: 'progress', image: ICON });
    for (const cause of ['crashed', 'failed', 'timeout'] as const) {
      expect(failedOf([gone(cause)])[0], cause).toMatchObject({ status: 'error', image: ICON });
    }
  });

  it('carries the brand the manifest names, for a plugin that contributes and for one that did not load, and none for one that names none', () => {
    const [postgresql, other] = railOf([
      { ...ready('postgresql', 'PostgreSQL', 1), brand: 'postgresql' },
      ready('beta', 'Beta', 2),
    ]);
    expect(postgresql).toMatchObject({ id: 'postgresql', icon: 'layers', brand: 'postgresql' });
    expect(other).not.toHaveProperty('brand');
    expect(failedOf([{ ...failed('postgresql'), brand: 'postgresql' }])[0]).toMatchObject({
      icon: DEFAULT_RAIL_ICON,
      brand: 'postgresql',
      status: 'error',
    });
    expect(failedOf([failed('beta')])[0]).not.toHaveProperty('brand');
  });

  it('says no image for a plugin that did not load and declares none', () => {
    expect(failedOf([failed('alpha')])[0]).not.toHaveProperty('image');
  });
});

// The order of the rail is the host's: each entry carries the place the host gave it (`PluginEntry.place`), and the places beat what the plugins declare.
describe('the places the host gives the plugins', () => {
  const at = (entry: PluginEntry, place: number | undefined): PluginEntry => ({ ...entry, place });

  it('order the rail whatever the plugins declare: the person arranged it', () => {
    // Declared: a, b, c. Placed: c, a, b.
    const placed = [
      at(ready('a', 'Alpha', 10), 1),
      at(ready('b', 'Bravo', 20), 2),
      at(ready('c', 'Charlie', 30), 0),
    ];
    expect(ids(inRailOrder(placed))).toEqual(['c', 'a', 'b']);
    expect(railOf(placed).map((one) => one.id)).toEqual(['c', 'a', 'b']);
  });

  it('are the same list in every order the plugins can be listed in', () => {
    const placed = [
      at(ready('a', 'Alpha', 10), 1),
      at(ready('b', 'Bravo', undefined), 2),
      at(ready('c', 'Charlie', 30), 0),
      at(ready('d', 'Delta', undefined), 3),
    ];
    for (const listed of permutations(placed)) {
      expect(ids(inRailOrder(listed)), ids(listed).join(' ')).toEqual(['c', 'a', 'b', 'd']);
    }
  });

  it('put the plugins the host has not placed after the ones it has, in the order they declare', () => {
    const mixed = [
      ready('late', 'Late', 5),
      at(ready('b', 'Bravo', 20), 1),
      ready('early', 'Early', 1),
      at(ready('a', 'Alpha', 10), 0),
      ready('none', 'None', undefined),
    ];
    expect(ids(inRailOrder(mixed))).toEqual(['a', 'b', 'early', 'late', 'none']);
  });

  it('have the order the plugins declare as the whole order while the host has placed none', () => {
    const none = [
      ready('d-none', 'Delta', undefined),
      ready('c-late', 'Charlie', 30),
      ready('a-first', 'Alpha', 10),
    ];
    expect(ids(inRailOrder(none))).toEqual(['a-first', 'c-late', 'd-none']);
  });

  it('settle two places that are equal by the tie-break of the declared order, not by chance', () => {
    const a = railOf([at(ready('x', 'Same', 10), 3)])[0];
    const b = railOf([at(ready('y', 'Same', 10), 3)])[0];
    expect(a !== undefined && b !== undefined && compareRail(a, b)).toBe(0);
  });
});

describe('listedOf: every entry of the rail, in the place the host gave it', () => {
  const stopped = (id: string, place: number | undefined): PluginEntry => ({
    id,
    name: id,
    phase: 'failed',
    failure,
    ...(place === undefined ? {} : { place }),
  });

  it('puts a plugin that did not load where the person put it, among the ones that contribute, and not at the end', () => {
    const entries = [
      at2(ready('a', 'Alpha', 10), 0),
      stopped('b', 1),
      at2(ready('c', 'Charlie', 20), 2),
    ];
    expect(listedOf(railOf(entries), failedOf(entries)).map((one) => one.id)).toEqual([
      'a',
      'b',
      'c',
    ]);
  });

  it('puts the plugins the host has not placed after the ones it has: the ones that contribute, then the ones that did not load, as they were listed', () => {
    const entries = [
      stopped('z-failed', undefined),
      ready('m', 'Mid', undefined),
      at2(ready('a', 'Alpha', 10), 3),
      stopped('y-failed', 0),
    ];
    expect(listedOf(railOf(entries), failedOf(entries)).map((one) => one.id)).toEqual([
      'y-failed',
      'a',
      'm',
      'z-failed',
    ]);
  });

  it('is the list as it was given, with the plugins that did not load after the others, while the host has placed none', () => {
    const entries = [
      stopped('a-failed', undefined),
      ready('b', 'Bravo', 20),
      ready('c', 'Charlie', undefined),
    ];
    expect(listedOf(railOf(entries), failedOf(entries)).map((one) => one.id)).toEqual([
      'b',
      'c',
      'a-failed',
    ]);
  });

  const at2 = (entry: PluginEntry, place: number): PluginEntry => ({ ...entry, place });
});

describe('currentRail', () => {
  const stopped = (id: string): PluginEntry => ({
    id,
    name: id,
    phase: 'failed',
    failure: { kind: 'missing', message: 'The interface could not be read.' },
  });
  const listed = listedOf(
    railOf([ready('a', 'Alpha', 10), ready('b', 'Bravo', 20)]),
    failedOf([stopped('c')]),
  );
  const at = (plugin: string) => ({ plugin, contribution: 'widgets', params: {} });

  it('is the plugin of the page on screen, also one whose interface did not load', () => {
    expect(currentRail(listed, at('b'))).toBe('b');
    expect(currentRail(listed, at('c'))).toBe('c');
  });

  it('is none with no tab, on a page of the host and for a plugin that has no entry', () => {
    expect(currentRail(listed, undefined)).toBeUndefined();
    expect(currentRail(listed, at('host'))).toBeUndefined();
    expect(currentRail(listed, at('gone'))).toBeUndefined();
  });
});

describe('the glyph of a plugin that names none', () => {
  it('is the glyph of the category its manifest declares, said in one table, whatever the case and spacing', () => {
    const glyphs = [
      'cloud',
      'Containers',
      'container',
      ' Secrets ',
      'credentials',
      'Database',
      'databases',
      'VCS',
      'Version Control',
      'source_control',
      'Monitoring',
      'observability',
    ].map(categoryGlyphOf);
    expect(glyphs).toEqual([
      'cloud',
      'container',
      'container',
      'key-round',
      'key-round',
      'database',
      'database',
      'git-branch',
      'git-branch',
      'git-branch',
      'activity',
      'activity',
    ]);
  });

  it('is none for a category the table has no word for, for an empty one, and for what is no text: the plugin keeps the generic glyph', () => {
    for (const category of [
      'networking',
      'devops',
      '',
      '  ',
      'toString',
      '__proto__',
      undefined,
      null,
      7,
    ]) {
      expect(categoryGlyphOf(category), String(category)).toBeUndefined();
    }

    expect(fallbackGlyphOf({})).toBe(DEFAULT_RAIL_ICON);
    expect(fallbackGlyphOf({ categoryGlyph: 'database' })).toBe('database');
  });

  it('draws the rail entry of a plugin whose contribution names no glyph by its category, and of one that did not load by it too; a glyph the contribution names wins', () => {
    const bare: PluginEntry = {
      id: 'bare',
      name: 'Bare',
      phase: 'ready',
      contribution: contribution('Bare', true),
      categoryGlyph: 'database',
    };
    const named: PluginEntry = { ...ready('named', 'Named', 1), categoryGlyph: 'database' };
    const [first, second] = railOf([bare, named]);
    expect([first?.id, first?.icon, second?.id, second?.icon]).toEqual([
      'named',
      'layers',
      'bare',
      'database',
    ]);
    expect(failedOf([{ ...failed('gone'), categoryGlyph: 'key-round' }])[0]).toMatchObject({
      icon: 'key-round',
      status: 'error',
    });
    expect(failedOf([failed('plain')])[0]).toMatchObject({ icon: DEFAULT_RAIL_ICON });
    expect(
      railOf([
        { id: 'plain', name: 'Plain', phase: 'ready', contribution: contribution('Plain', true) },
      ])[0]?.icon,
    ).toBe(DEFAULT_RAIL_ICON);
  });
});
