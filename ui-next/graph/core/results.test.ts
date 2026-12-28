import { instantOfWire, readEnvelope, type Cell } from '@omniviewdev/runtime/api';
import { describe, expect, it } from 'vitest';
import { RECORDED_AUTHORITY, requestOf, subjectKey } from '../route';
import { CONNECTION, keyOf, PLUGIN, wireEdge, wireMeta, wireNode } from '../testing';
import { sayOf } from './present';
import {
  addressOf,
  cellText,
  isNumeric,
  linkOf,
  placeOf,
  rangeMarkOf,
  rowsOf,
  sortKeyOf,
  tipOf,
  type Reading,
} from './results';

// What the table says of the cells of an answer: each cell in plain text, the sort key of a column, and where a link to a resource of the answer goes.

const NOW = '1795000000000000';
const say = sayOf('utc', 'UTC', NOW);
const read: Reading = { kindName: (type) => (type === 'widgets' ? 'Widget' : type), say };

const WIDGET = wireNode('widgets', 'alpha');
const SPROCKET = wireNode('sprockets', 'beta');
// Resources that only their place tells apart from the first, and ones with a place of several parts and of none.
const WIDGET_SOUTH = wireNode('widgets', 'alpha', 'region=south');
const GAMMA = wireNode('sprockets', 'gamma', 'bay=east+wing&zone=a%26b');
const DELTA = wireNode('widgets', 'delta', '');
const NODES = [WIDGET, SPROCKET, WIDGET_SOUTH, GAMMA, DELTA];
const ACROSS = wireEdge(2, 0, { type: 'uses' });
// The relationships between the two resources, as the host passes them on: each reads from its `source` to its `target` in the sense of its type, whichever of the two holds it. One that has words is in the words of the resource that holds it, which is
// the `target` of one of the inverse sense.
const OWNS = wireEdge(0, 1, { type: 'owns' });
const RUNS = wireEdge(0, 1, { type: 'runs_on', sense: 'inverse' });
const DECLARED = wireEdge(0, 1, { type: 'owns', label: 'owns' });
const DECLARED_BACK = wireEdge(0, 1, { type: 'owns', label: 'owned by', sense: 'inverse' });
const SPACES = wireEdge(1, 0, { type: 'owns', label: '   ', sense: 'inverse' });
const EDGES = [OWNS, RUNS, DECLARED, DECLARED_BACK, SPACES, ACROSS];

/** The cells of one row of an answer over an invented graph. */
function cells(...held: unknown[]): readonly Cell[] {
  const envelope = readEnvelope({
    version: 3,
    columns: held.map((_cell, index) => ({ name: `c${String(index)}`, type: 'any' })),
    rows: [held],
    graph: { nodes: NODES, edges: EDGES },
    meta: wireMeta(),
  });
  return envelope?.rows[0] ?? [];
}

const textOf = (held: unknown): string => {
  const [cell] = cells(held);
  return cell === undefined ? '' : cellText(cell, read);
};

describe('the text of a cell', () => {
  it('is the value for text, a whole number and a number, and true or false for a boolean', () => {
    expect(textOf({ string: 'web-1' })).toBe('web-1');
    expect(textOf({ int: '9007199254740993' })).toBe('9007199254740993');
    expect(textOf({ float: 1.5 })).toBe('1.5');
    expect(textOf({ bool: true })).toBe('true');
    expect(textOf({ bool: false })).toBe('false');
  });

  it('is a time in the zone the person chose', () => {
    expect(textOf({ time: '2026-11-17T02:14:00.000000Z' })).toBe(say.moment('1794881640000000'));
  });

  it('says a label recorded by name only in its own words, as it says a value that is not there and one it cannot show', () => {
    expect(textOf({ withheld: true })).toBe('Recorded by name only');
    expect(textOf(null)).toBe('No value');
    expect(textOf({ interval: 'P1D' })).toBe('A value this version can’t show');
  });

  it('says a list and a map by their members, and a label recorded by name only inside either in its own words', () => {
    expect(textOf({ list: [{ string: 'a' }, { withheld: true }, null] })).toBe(
      '[a, Recorded by name only, No value]',
    );
    expect(textOf({ map: { app: { string: 'checkout' }, token: { withheld: true } } })).toBe(
      '{app: checkout, token: Recorded by name only}',
    );
  });

  it('names a resource by its kind, as the page says kinds, its name and its place', () => {
    expect(textOf({ node: 0 })).toBe('Widget alpha (checkout)');
    expect(textOf({ node: 1 })).toBe('sprockets beta (checkout)');
  });

  it('reads a relationship that has no words from the end it reads from to the end it reads to, by the word of its type, whichever sense it was stored in', () => {
    expect(textOf({ edge: 0 })).toBe('Widget alpha (checkout) owns sprockets beta (checkout)');
    expect(textOf({ edge: 1 })).toBe('Widget alpha (checkout) runs on sprockets beta (checkout)');
  });

  it('reads a relationship that has words in those words, once, from the resource that holds it to the one it names, whether its type reads the same way or the other, and never beside the word of its type', () => {
    expect(textOf({ edge: 2 })).toBe('Widget alpha (checkout) owns sprockets beta (checkout)');
    expect(textOf({ edge: 3 })).toBe('sprockets beta (checkout) owned by Widget alpha (checkout)');
  });

  it('takes words of nothing but spaces for none', () => {
    expect(textOf({ edge: 4 })).toBe('sprockets beta (checkout) owns Widget alpha (checkout)');
  });

  it('names the resources along a path, in the order it goes', () => {
    expect(textOf({ path: { nodes: [1, 0], edges: [0] } })).toBe('beta → alpha');
  });
});

describe('the place of a resource', () => {
  const scopeOf = (key: string) =>
    [...new URLSearchParams(key)].map(([dimension, value]) => ({ dimension, value }));

  it('is the values of its scope in order of dimension, as the finder says a place, with what a value holds as it is written, and nothing for a scope that has none', () => {
    expect(placeOf(scopeOf('region=checkout'))).toBe('checkout');
    expect(placeOf(scopeOf('bay=east+wing&zone=a%26b'))).toBe('east wing / a&b');
    expect(placeOf([])).toBe('');
    expect(placeOf(scopeOf('region=&zone=a'))).toBe('a');
  });

  it('tells two resources of one kind and one name apart, in a cell of its own and in the end of a relationship', () => {
    expect(textOf({ node: 0 })).toBe('Widget alpha (checkout)');
    expect(textOf({ node: 2 })).toBe('Widget alpha (south)');
    expect(textOf({ edge: 5 })).toBe('Widget alpha (south) uses Widget alpha (checkout)');
  });

  it('is all of the parts of a scope in a cell, and none when the resource is in no scope', () => {
    expect(textOf({ node: 3 })).toBe('sprockets gamma (east wing / a&b)');
    expect(textOf({ node: 4 })).toBe('Widget delta');
  });

  it('is said in a list and in a map as it is in a cell of its own', () => {
    expect(textOf({ list: [{ node: 0 }, { node: 2 }] })).toBe(
      '[Widget alpha (checkout), Widget alpha (south)]',
    );
  });
});

describe('the tip of a cell', () => {
  it('names the kind of a resource by the token the history names it by', () => {
    expect(tipOf(cells({ node: 3 })[0] ?? { tag: 'null' })).toBe('Kind: sprockets');
    expect(tipOf(cells({ node: 0 })[0] ?? { tag: 'null' })).toBe('Kind: widgets');
    expect(tipOf(cells({ node: 4 })[0] ?? { tag: 'null' })).toBe('Kind: widgets');
  });

  it('is none for a cell that is not a resource: a relationship says all it holds, and so does every other', () => {
    expect(tipOf(cells({ edge: 3 })[0] ?? { tag: 'null' })).toBeUndefined();
    expect(tipOf(cells({ string: 'x' })[0] ?? { tag: 'null' })).toBeUndefined();
    expect(
      tipOf(cells({ path: { nodes: [1, 0], edges: [0] } })[0] ?? { tag: 'null' }),
    ).toBeUndefined();
  });
});

describe('the sort of a column', () => {
  it('is numeric when it holds numbers and instants and missing values and nothing else, and has a value for each', () => {
    const envelope = readEnvelope({
      version: 3,
      columns: [
        { name: 'a', type: 'any' },
        { name: 'b', type: 'any' },
        { name: 'c', type: 'any' },
      ],
      rows: [
        [{ int: 2 }, { int: 2 }, null],
        [null, { string: 'x' }, null],
        [{ float: 1.5 }, null, null],
      ],
      graph: { nodes: [], edges: [] },
      meta: wireMeta(),
    });
    if (envelope === undefined) {
      throw new Error('The envelope is not read.');
    }

    expect([0, 1, 2].map((column) => isNumeric(envelope, column))).toEqual([true, false, false]);
    expect(envelope.rows.map((row) => sortKeyOf(row[0] ?? { tag: 'null' }, true, read))).toEqual([
      2,
      undefined,
      1.5,
    ]);
  });

  it('is the text of the cell for a column that is not numeric, and none for a cell with no value or one recorded by name only: those are last either way', () => {
    const [name, none, withheld] = cells({ string: 'web' }, null, { withheld: true });

    expect(sortKeyOf(name ?? { tag: 'null' }, false, read)).toBe('web');
    expect(sortKeyOf(none ?? { tag: 'null' }, false, read)).toBeUndefined();
    expect(sortKeyOf(withheld ?? { tag: 'null' }, false, read)).toBeUndefined();
  });

  it('numbers an instant by its microseconds', () => {
    const [time] = cells({ time: '2026-11-17T02:14:00.000000Z' });

    expect(sortKeyOf(time ?? { tag: 'null' }, true, read)).toBe(1794881640000000);
  });
});

describe('the rows of an answer', () => {
  it('are keyed by their place, which is what a row is in a table of an answer that is not edited', () => {
    const envelope = readEnvelope({
      version: 3,
      columns: [{ name: 'a', type: 'string' }],
      rows: [[{ string: 'x' }], [{ string: 'y' }]],
      graph: { nodes: [], edges: [] },
      meta: wireMeta(),
    });

    expect(envelope === undefined ? [] : rowsOf(envelope).map((row) => row.key)).toEqual([
      '0',
      '1',
    ]);
  });
});

describe('the address of a resource of an answer', () => {
  it('is the address the host names the resource by: the provider, the kind by its token, the scope and the name as the id', () => {
    const node = readEnvelope({
      version: 3,
      columns: [],
      rows: [],
      graph: { nodes: [WIDGET], edges: [] },
      meta: wireMeta(),
    })?.nodes[0];

    expect(node === undefined ? undefined : addressOf(node)).toMatchObject({
      provider: PLUGIN,
      type: 'widgets',
      scope: [{ dimension: 'region', value: 'checkout' }],
      id: 'alpha',
    });
  });
});

describe('a link to a resource of an answer', () => {
  const nodeOf = (held: unknown) =>
    readEnvelope({
      version: 3,
      columns: [],
      rows: [],
      graph: { nodes: [held], edges: [] },
      meta: wireMeta(),
    })?.nodes[0];
  const alpha = nodeOf(WIDGET);

  it('names the resource for the window to open, for an answer that was read now: the plugin and the connection of the node, and the provider, kind, scope and name, with no authority', () => {
    expect(alpha === undefined ? undefined : linkOf(alpha, { asOf: undefined })).toEqual({
      resource: {
        plugin: PLUGIN,
        connection: CONNECTION,
        reference: {
          address: {
            provider: PLUGIN,
            type: 'widgets',
            scope: [{ dimension: 'region', value: 'checkout' }],
            id: 'alpha',
          },
        },
      },
    });
  });

  it('names the connection that observes the resource, whichever connection the page is about', () => {
    const other = nodeOf({
      ...WIDGET,
      resource: { ...WIDGET.resource, route: { connection: 'south' } },
    });

    expect(other === undefined ? undefined : linkOf(other, { asOf: undefined })).toMatchObject({
      resource: { connection: 'south' },
    });
  });

  it('opens the Explore view of the Graph page on the resource at the instant an answer is as of, when it was read as of one', () => {
    const target = alpha === undefined ? undefined : linkOf(alpha, { asOf: '1794881640000000' });
    const params = target !== undefined && 'page' in target ? target.params : undefined;

    expect(target).toMatchObject({ page: 'graph' });
    const { request, ignored } = requestOf(params ?? {});
    expect(ignored).toEqual([]);
    expect(request).toMatchObject({
      plugin: PLUGIN,
      connection: CONNECTION,
      at: '1794881640000000',
      view: 'explore',
      compare: undefined,
    });
    expect(subjectKey(request)).toBe(
      keyOf({
        provider: PLUGIN,
        authority: RECORDED_AUTHORITY,
        type: 'widgets',
        scope: [{ dimension: 'region', value: 'checkout' }],
        id: 'alpha',
      }),
    );
  });
});

describe('the mark of a cell whose time is only a bound', () => {
  const GAP = '1794880800000000';
  const marked = { ...WIDGET, fromGap: GAP };
  const owned = {
    ...OWNS,
    from: '1794881700000000',
    fromGap: GAP,
    to: '1794883200000000',
    toGap: '1794882600000000',
  };
  const row = (...held: unknown[]): readonly Cell[] =>
    readEnvelope({
      version: 3,
      columns: held.map((_cell, index) => ({ name: `c${String(index)}`, type: 'any' })),
      rows: [held],
      graph: { nodes: [marked, SPROCKET], edges: [owned, RUNS] },
      meta: wireMeta(),
    })?.rows[0] ?? [];
  const markOf = (held: unknown) => {
    const [cell] = row(held);
    return cell === undefined ? undefined : rangeMarkOf(cell, read);
  };

  it('is a tilde named for the range the resource began in, with the reason as its tip', () => {
    expect(markOf({ node: 0 })).toEqual({
      range: true,
      label: `Began ~ ${say.moment(GAP)} – ${say.moment('1794881640000000')}`,
      description: 'Found after a gap in what was observed, so the time is not known more closely.',
    });
  });

  it('says both ends of a relationship that began and ended after a gap, in the order they happen', () => {
    expect(markOf({ edge: 0 })?.label).toBe(
      `Began ~ ${say.moment(GAP)} – ${say.moment('1794881700000000')}, Ended ~ ${say.moment('1794882600000000')} – ${say.moment('1794883200000000')}`,
    );
  });

  it('is none for a resource or a relationship that was seen as it happened, and for a value that is not one', () => {
    expect(markOf({ node: 1 })).toBeUndefined();
    expect(markOf({ edge: 1 })).toBeUndefined();
    expect(markOf({ string: 'a' })).toBeUndefined();
    expect(markOf({ time: '2026-11-17T02:14:00.000000Z' })).toBeUndefined();
    expect(markOf(null)).toBeUndefined();
  });

  it('counts the members of a list, a map or a path that have one, and is none when none has', () => {
    expect(markOf({ list: [{ node: 0 }, { node: 1 }, { edge: 0 }] })).toMatchObject({
      range: true,
      count: 2,
      label: 'Times are ranges',
    });
    expect(markOf({ map: { a: { node: 0 }, b: { string: 'x' } } })).toMatchObject({ count: 1 });
    expect(markOf({ path: { nodes: [1, 0], edges: [0] } })).toMatchObject({ count: 2 });
    expect(markOf({ list: [{ node: 1 }, { edge: 1 }] })).toBeUndefined();
  });

  it('reads the instants of the answer as the hub writes them: the same moments as the cells of a time', () => {
    expect(instantOfWire('2026-11-17T02:14:00.000000Z')).toBe('1794881640000000');
  });
});
