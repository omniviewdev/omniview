import { describe, expect, it } from 'vitest';
import { addressKeyOf, requestOf } from '../route';
import { instantOfWire, readEnvelope, type Cell } from './envelope';
import { sayOf } from './present';
import { addressOf, cellText, isNumeric, linkOf, placeOf, rangeMarkOf, rowsOf, sortKeyOf, tipOf, type Reading } from './results';

// What the table says of the cells of an answer: each cell in plain text, the sort key of a column, and where a link to a resource of the answer goes.

const NOW = '1795000000000000';
const say = sayOf('utc', 'UTC', NOW);
const read: Reading = { kindName: (type) => (type === 'widgets' ? 'Widget' : type), say };

const ref = (kind: string, name: string, scope = 'region=checkout') => ({ env: 'e1', kind, scope, name });
const WIDGET = { id: 'n0', ref: ref('widgets', 'alpha'), valid_from: '2026-11-17T02:14:00.000000Z', labels: {}, withheld_labels: [], attrs: {} };
const SPROCKET = { id: 'n1', ref: ref('sprockets', 'beta'), valid_from: '2026-11-17T02:14:00.000000Z', labels: {}, withheld_labels: [], attrs: {} };
// Resources that only their place tells apart from the first, and ones with a place of several parts and of none.
const WIDGET_SOUTH = { id: 'n2', ref: ref('widgets', 'alpha', 'region=south'), valid_from: '2026-11-17T02:14:00.000000Z', labels: {}, withheld_labels: [], attrs: {} };
const GAMMA = { id: 'n3', ref: ref('sprockets', 'gamma', 'bay=east+wing&zone=a%26b'), valid_from: '2026-11-17T02:14:00.000000Z', labels: {}, withheld_labels: [], attrs: {} };
const DELTA = { id: 'n4', ref: ref('widgets', 'delta', ''), valid_from: '2026-11-17T02:14:00.000000Z', labels: {}, withheld_labels: [], attrs: {} };
const ACROSS = { src: 'n2', dst: 'n0', src_ref: WIDGET_SOUTH.ref, dst_ref: WIDGET.ref, type: 'uses', label: '', inverse: false };
// The relationships between the two resources, as the host passes them on: stored from the resource that holds one (`src`) to the one it names (`dst`), reading from `src` to `dst` unless `inverse`.
const OWNS = { src: 'n0', dst: 'n1', src_ref: WIDGET.ref, dst_ref: SPROCKET.ref, type: 'owns', label: '', inverse: false };
const RUNS = { src: 'n1', dst: 'n0', src_ref: SPROCKET.ref, dst_ref: WIDGET.ref, type: 'runs_on', label: '', inverse: true };
const DECLARED = { src: 'n0', dst: 'n1', src_ref: WIDGET.ref, dst_ref: SPROCKET.ref, type: 'owns', label: 'owns', inverse: false };
const DECLARED_BACK = { src: 'n1', dst: 'n0', src_ref: SPROCKET.ref, dst_ref: WIDGET.ref, type: 'owns', label: 'owned by', inverse: true };
const SPACES = { src: 'n0', dst: 'n1', src_ref: WIDGET.ref, dst_ref: SPROCKET.ref, type: 'owns', label: '   ', inverse: true };
const META = { as_of: '2026-11-17T03:00:00.000000Z', live: true, complete: true, truncated: [], partial: false, unobserved: [] };

/** The cells of one row of an answer over an invented graph. */
function cells(...held: unknown[]): readonly Cell[] {
  const envelope = readEnvelope({ version: 1, columns: held.map((_cell, index) => ({ name: `c${String(index)}`, type: 'any' })), rows: [held], graph: { nodes: [WIDGET, SPROCKET, WIDGET_SOUTH, GAMMA, DELTA], edges: [OWNS, RUNS, DECLARED, DECLARED_BACK, SPACES, ACROSS] }, meta: META });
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
    expect(textOf({ list: [{ string: 'a' }, { withheld: true }, null] })).toBe('[a, Recorded by name only, No value]');
    expect(textOf({ map: { app: { string: 'checkout' }, token: { withheld: true } } })).toBe('{app: checkout, token: Recorded by name only}');
  });

  it('names a resource by its kind, as the page says kinds, its name and its place', () => {
    expect(textOf({ node: 0 })).toBe('Widget alpha (checkout)');
    expect(textOf({ node: 1 })).toBe('sprockets beta (checkout)');
  });

  it('reads a relationship that has no words from the end it reads from to the end it reads to, by the word of its type: the other way round when it was stored in the other sense', () => {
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
  it('is the values of its scope in order of dimension, as the finder says a place, with what a value holds as it is written, and nothing for a scope that has none', () => {
    expect(placeOf('region=checkout')).toBe('checkout');
    expect(placeOf('bay=east+wing&zone=a%26b')).toBe('east wing / a&b');
    expect(placeOf('')).toBe('');
    expect(placeOf('region=&zone=a')).toBe('a');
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
    expect(textOf({ list: [{ node: 0 }, { node: 2 }] })).toBe('[Widget alpha (checkout), Widget alpha (south)]');
  });
});

describe('the tip of a cell', () => {
  it('says a resource in full: what the cell calls it, the token the history names its kind by, and each dimension of its scope on a line of its own', () => {
    expect(tipOf(cells({ node: 3 })[0] ?? { tag: 'null' }, read)).toBe('sprockets gamma\nKind: sprockets\nBay: east wing\nZone: a&b');
    expect(tipOf(cells({ node: 0 })[0] ?? { tag: 'null' }, read)).toBe('Widget alpha\nKind: widgets\nRegion: checkout');
    expect(tipOf(cells({ node: 4 })[0] ?? { tag: 'null' }, read)).toBe('Widget delta\nKind: widgets');
  });

  it('says each end of a relationship in full, in the order the cell reads them, one block after the other', () => {
    expect(tipOf(cells({ edge: 3 })[0] ?? { tag: 'null' }, read)).toBe('sprockets beta\nKind: sprockets\nRegion: checkout\n\nWidget alpha\nKind: widgets\nRegion: checkout');
    expect(tipOf(cells({ edge: 5 })[0] ?? { tag: 'null' }, read)).toBe('Widget alpha\nKind: widgets\nRegion: south\n\nWidget alpha\nKind: widgets\nRegion: checkout');
  });

  it('is none for a cell that is neither a resource nor a relationship: they say all they hold', () => {
    expect(tipOf(cells({ string: 'x' })[0] ?? { tag: 'null' }, read)).toBeUndefined();
    expect(tipOf(cells({ path: { nodes: [1, 0], edges: [0] } })[0] ?? { tag: 'null' }, read)).toBeUndefined();
  });
});

describe('the sort of a column', () => {
  it('is numeric when it holds numbers and instants and missing values and nothing else, and has a value for each', () => {
    const envelope = readEnvelope({ version: 1, columns: [{ name: 'a', type: 'any' }, { name: 'b', type: 'any' }, { name: 'c', type: 'any' }], rows: [[{ int: 2 }, { int: 2 }, null], [null, { string: 'x' }, null], [{ float: 1.5 }, null, null]], graph: { nodes: [], edges: [] }, meta: META });
    if (envelope === undefined) {
      throw new Error('The envelope is not read.');
    }

    expect([0, 1, 2].map((column) => isNumeric(envelope, column))).toEqual([true, false, false]);
    expect(envelope.rows.map((row) => sortKeyOf(row[0] ?? { tag: 'null' }, true, read))).toEqual([2, undefined, 1.5]);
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
    const envelope = readEnvelope({ version: 1, columns: [{ name: 'a', type: 'string' }], rows: [[{ string: 'x' }], [{ string: 'y' }]], graph: { nodes: [], edges: [] }, meta: META });

    expect(envelope === undefined ? [] : rowsOf(envelope).map((row) => row.key)).toEqual(['0', '1']);
  });
});

describe('the address of a resource of an answer', () => {
  it('names the provider of the kinds, the kind by its token, the name as the id, and no authority: the reads of the page ask the plugin for the current one', () => {
    expect(addressOf({ kind: 'widgets', scope: 'region=checkout', name: 'alpha', recorded: true, bounds: [] }, 'acme')).toEqual({ provider: 'acme', authority: '', type: 'widgets', scope: [{ dimension: 'region', value: 'checkout' }], id: 'alpha' });
  });

  it('reads the scope key as the host writes it: dimensions in order, escaped as in a URL query', () => {
    expect(addressOf({ kind: 'widgets', scope: 'bay=east+wing&zone=a%26b', name: 'alpha', recorded: true, bounds: [] }, 'acme')?.scope).toEqual([{ dimension: 'bay', value: 'east wing' }, { dimension: 'zone', value: 'a&b' }]);
    expect(addressOf({ kind: 'widgets', scope: '', name: 'alpha', recorded: true, bounds: [] }, 'acme')?.scope).toEqual([]);
  });

  it('is none while the provider is not known, so no link is made to a resource the host could not find', () => {
    expect(addressOf({ kind: 'widgets', scope: '', name: 'alpha', recorded: true, bounds: [] }, '')).toBeUndefined();
  });
});

describe('a link to a resource of an answer', () => {
  const alpha = { kind: 'widgets', scope: 'region=checkout', name: 'alpha', recorded: true, bounds: [] };
  const context = { plugin: 'acme', connection: 'north', provider: 'acme', asOf: undefined };

  it('opens the Explore view of the Graph page on the resource, for the connection, now for an answer that was read now', () => {
    const target = linkOf(alpha, context);

    expect(target?.page).toBe('graph');
    const { request, ignored } = requestOf(target?.params ?? {});
    expect(ignored).toEqual([]);
    expect(request).toMatchObject({ plugin: 'acme', connection: 'north', at: undefined, view: 'explore', compare: undefined });
    expect(request.resource === undefined ? '' : addressKeyOf(request.resource)).toBe(addressKeyOf({ provider: 'acme', authority: '', type: 'widgets', scope: [{ dimension: 'region', value: 'checkout' }], id: 'alpha' }));
  });

  it('opens at the instant an answer is as of when it was read as of one', () => {
    expect(requestOf(linkOf(alpha, { ...context, asOf: '1794881640000000' })?.params ?? {}).request.at).toBe('1794881640000000');
  });

  it('is none without a provider', () => {
    expect(linkOf(alpha, { ...context, provider: '' })).toBeUndefined();
  });
});

describe('the mark of a cell whose time is only a bound', () => {
  const GAP = '2026-11-17T02:00:00.000000Z';
  const marked = { ...WIDGET, valid_from_gap: GAP };
  const owned = { ...OWNS, valid_from: '2026-11-17T02:15:00.000000Z', valid_from_gap: GAP, valid_to: '2026-11-17T02:40:00.000000Z', valid_to_gap: '2026-11-17T02:30:00.000000Z' };
  const row = (...held: unknown[]): readonly Cell[] =>
    readEnvelope({ version: 1, columns: held.map((_cell, index) => ({ name: `c${String(index)}`, type: 'any' })), rows: [held], graph: { nodes: [marked, SPROCKET], edges: [owned, RUNS] }, meta: META })?.rows[0] ?? [];
  const markOf = (held: unknown) => {
    const [cell] = row(held);
    return cell === undefined ? undefined : rangeMarkOf(cell, read);
  };

  it('is a tilde named for the range the resource began in, with the reason as its tip', () => {
    expect(markOf({ node: 0 })).toEqual({ range: true, label: `Began between ${say.moment(instantOfWire(GAP) ?? '')} and ${say.moment(instantOfWire('2026-11-17T02:14:00.000000Z') ?? '')}`, detail: 'Found after a gap in what was observed, so the time is not known more closely.' });
  });

  it('says both ends of a relationship that began and ended after a gap, in the order they happen', () => {
    expect(markOf({ edge: 0 })?.label).toBe(
      `Began between ${say.moment(instantOfWire(GAP) ?? '')} and ${say.moment(instantOfWire('2026-11-17T02:15:00.000000Z') ?? '')}. Ended between ${say.moment(instantOfWire('2026-11-17T02:30:00.000000Z') ?? '')} and ${say.moment(instantOfWire('2026-11-17T02:40:00.000000Z') ?? '')}`,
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
    expect(markOf({ list: [{ node: 0 }, { node: 1 }, { edge: 0 }] })).toMatchObject({ range: true, count: 2, label: 'Times are ranges' });
    expect(markOf({ map: { a: { node: 0 }, b: { string: 'x' } } })).toMatchObject({ count: 1 });
    expect(markOf({ path: { nodes: [1, 0], edges: [0] } })).toMatchObject({ count: 1 });
    expect(markOf({ list: [{ node: 1 }, { edge: 1 }] })).toBeUndefined();
  });
});
