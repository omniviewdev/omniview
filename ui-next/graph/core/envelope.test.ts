import { instantOf } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import { instantOfWire, readEnvelope } from './envelope';

// The envelope as the seam describes it ("What a statement answers"), read into what the page draws: a fixture of an invented graph (widgets and sprockets), changed one member at a time.

const ref = (kind: string, name: string, scope = 'bay=east') => ({ connection: 'e1', kind, scope, name });
const WIDGET = { id: 'n0', ref: ref('widgets', 'alpha'), valid_from: '2026-11-17T02:14:00.000000Z', labels: { app: 'checkout' }, withheld_labels: ['token'], attrs: {} };
const SPROCKET = { id: 'n1', ref: ref('sprockets', 'beta'), valid_from: '2026-11-17T02:15:00.000000Z', labels: {}, withheld_labels: [], attrs: {} };
const NAMED_ONLY = { id: 'n2', ref: ref('widgets', 'gamma'), labels: {}, withheld_labels: [], attrs: {} };
const OWNS = { src: 'n0', dst: 'n1', src_ref: WIDGET.ref, dst_ref: SPROCKET.ref, type: 'owns', label: '', inverse: false, valid_from: '2026-11-17T02:15:00.000000Z' };
const USED_BY = { src: 'n1', dst: 'n0', src_ref: SPROCKET.ref, dst_ref: WIDGET.ref, type: 'uses', label: 'app=checkout', inverse: true, valid_from: '2026-11-17T02:15:00.000000Z' };
const META = { as_of: '2026-11-17T03:00:00.000000Z', live: false, complete: true, truncated: [], cuts: [], limit_reached: false, partial: false, unobserved: [], unobserved_total: 0, budgets: { max_rows: 1000 }, notices: [] };

const envelope = (over: Record<string, unknown> = {}) => ({
  version: 2,
  columns: [{ name: 'n', type: 'node' }],
  rows: [[{ node: 0 }]],
  graph: { nodes: [WIDGET, SPROCKET, NAMED_ONLY], edges: [OWNS, USED_BY] },
  meta: META,
  ...over,
});

/** The first cell of the first row of an envelope with one column of `type` and one cell. */
const cellOf = (cell: unknown, type = 'any') => readEnvelope(envelope({ columns: [{ name: 'c', type }], rows: [[cell]] }))?.rows[0]?.[0];

describe('an instant of the wire', () => {
  it('is microseconds since the epoch, with the fraction it has', () => {
    expect(instantOfWire('2026-11-17T02:14:00.000000Z')).toBe(instantOf(BigInt(Date.UTC(2026, 10, 17, 2, 14, 0)) * 1000n));
    expect(instantOfWire('2026-11-17T02:14:00.123456Z')).toBe(instantOf(BigInt(Date.UTC(2026, 10, 17, 2, 14, 0)) * 1000n + 123456n));
    expect(instantOfWire('2026-11-17T02:14:00Z')).toBe(instantOf(BigInt(Date.UTC(2026, 10, 17, 2, 14, 0)) * 1000n));
  });

  it('is nothing for text that is not one', () => {
    expect(instantOfWire('yesterday')).toBeUndefined();
    expect(instantOfWire('2026-11-17 02:14:00')).toBeUndefined();
    expect(instantOfWire('2026-13-45T99:99:99Z')).toBeUndefined();
  });
});

describe('the envelope', () => {
  it('is read into its columns and rows, each cell as the type its tag says', () => {
    const read = readEnvelope(
      envelope({
        columns: [{ name: 'a', type: 'string' }, { name: 'b', type: 'integer' }, { name: 'c', type: 'any' }, { name: 'd', type: 'boolean' }, { name: 'e', type: 'timestamp' }, { name: 'f', type: 'json' }, { name: 'g', type: 'any' }],
        rows: [[{ string: 'web-1' }, { int: 3 }, { float: 1.5 }, { bool: true }, { time: '2026-11-17T02:14:00.000000Z' }, { json: { a: [1, 2] } }, null]],
      }),
    );

    expect(read?.columns).toEqual([{ name: 'a', type: 'string' }, { name: 'b', type: 'integer' }, { name: 'c', type: 'any' }, { name: 'd', type: 'boolean' }, { name: 'e', type: 'timestamp' }, { name: 'f', type: 'json' }, { name: 'g', type: 'any' }]);
    expect(read?.rows).toEqual([
      [
        { tag: 'string', text: 'web-1' },
        { tag: 'int', text: '3' },
        { tag: 'float', text: '1.5' },
        { tag: 'bool', value: true },
        { tag: 'time', instant: instantOfWire('2026-11-17T02:14:00.000000Z') },
        { tag: 'json', text: '{"a":[1,2]}' },
        { tag: 'null' },
      ],
    ]);
  });

  it('keeps a whole number above 2^53-1 as the decimal text it came as', () => {
    expect(cellOf({ int: '9007199254740993' })).toEqual({ tag: 'int', text: '9007199254740993' });
    expect(cellOf({ int: -7 })).toEqual({ tag: 'int', text: '-7' });
  });

  it('holds the cell of a label recorded by name only, whether it stands alone or in a list or a map', () => {
    expect(cellOf({ withheld: true }, 'label')).toEqual({ tag: 'withheld' });
    expect(cellOf({ list: [{ string: 'a' }, { withheld: true }] })).toEqual({ tag: 'list', items: [{ tag: 'string', text: 'a' }, { tag: 'withheld' }] });
    expect(cellOf({ map: { app: { string: 'checkout' }, token: { withheld: true } } })).toEqual({ tag: 'map', entries: [['app', { tag: 'string', text: 'checkout' }], ['token', { tag: 'withheld' }]] });
  });

  it('names the resource of a node cell, and says whether the history holds a state of it at the instant', () => {
    expect(cellOf({ node: 0 }, 'node')).toEqual({ tag: 'node', node: { kind: 'widgets', scope: 'bay=east', name: 'alpha', recorded: true, bounds: [] } });
    expect(cellOf({ node: 2 }, 'node')).toEqual({ tag: 'node', node: { kind: 'widgets', scope: 'bay=east', name: 'gamma', recorded: false, bounds: [] } });
  });

  it('keeps the sense a relationship was stored in, with its label and the resources at its two ends', () => {
    expect(cellOf({ edge: 1 }, 'edge')).toEqual({
      tag: 'edge',
      edge: { type: 'uses', label: 'app=checkout', inverse: true, from: { kind: 'sprockets', scope: 'bay=east', name: 'beta' }, to: { kind: 'widgets', scope: 'bay=east', name: 'alpha' }, bounds: [] },
    });
    expect(cellOf({ edge: 0 }, 'edge')).toMatchObject({ edge: { type: 'owns', label: '', inverse: false } });
  });

  it('names the resources along a path, and how many relationships it crosses', () => {
    expect(cellOf({ path: { nodes: [0, 1], edges: [0] } }, 'path')).toEqual({
      tag: 'path',
      nodes: [{ kind: 'widgets', scope: 'bay=east', name: 'alpha', recorded: true, bounds: [] }, { kind: 'sprockets', scope: 'bay=east', name: 'beta', recorded: true, bounds: [] }],
      hops: 1,
    });
  });

  it('says a cell of a tag this version does not know is one it does not know, and keeps the rest of the answer', () => {
    const read = readEnvelope(envelope({ columns: [{ name: 'a', type: 'any' }, { name: 'b', type: 'any' }], rows: [[{ interval: 'P1D' }, { string: 'x' }]] }));

    expect(read?.rows[0]).toEqual([{ tag: 'unknown' }, { tag: 'string', text: 'x' }]);
  });

  it.each([
    ['a cell with two members', { string: 'a', int: 1 }],
    ['a cell that is not null or an object', 'a'],
    ['a string that is not text', { string: 1 }],
    ['an int that is not whole', { int: 1.5 }],
    ['an int that is text of something else', { int: 'many' }],
    ['a time that is not an instant', { time: 'tomorrow' }],
    ['withheld that is not true', { withheld: false }],
    ['a node at a place the graph does not have', { node: 9 }],
    ['an edge at a place the graph does not have', { edge: 9 }],
    ['a path with a node the graph does not have', { path: { nodes: [0, 9], edges: [0] } }],
    ['a list with a cell that cannot be read', { list: [{ node: 9 }] }],
  ])('is unreadable with %s', (_say, cell) => {
    expect(readEnvelope(envelope({ columns: [{ name: 'c', type: 'any' }], rows: [[cell]] }))).toBeUndefined();
  });

  it.each([
    ['not an object', 'no'],
    ['without a graph', { version: 2, columns: [], rows: [], meta: META }],
    ['with columns that are not a list', envelope({ columns: 'n' })],
    ['with a column that has no type', envelope({ columns: [{ name: 'n' }] })],
    ['with a row of another width than the columns', envelope({ rows: [[{ node: 0 }, { node: 1 }]] })],
    ['with a graph whose node has no ref', envelope({ graph: { nodes: [{ id: 'n0' }], edges: [] } })],
    ['with an edge that has no end', envelope({ graph: { nodes: [WIDGET], edges: [{ type: 'owns', label: '', inverse: false }] } })],
    ['without a meta', envelope({ meta: undefined })],
  ])('is unreadable when it is %s', (_say, held) => {
    expect(readEnvelope(held)).toBeUndefined();
  });

  it('is read with no rows: a statement that matches nothing is an answer, and the columns are still said', () => {
    expect(readEnvelope(envelope({ rows: [] }))).toMatchObject({ columns: [{ name: 'n', type: 'node' }], rows: [] });
  });

  it('ignores a member it does not know, as the seam says a reader does', () => {
    const read = readEnvelope(envelope({ extra: 1, columns: [{ name: 'n', type: 'node', width: 3 }], meta: { ...META, invented: true } }));

    expect(read?.columns).toEqual([{ name: 'n', type: 'node' }]);
    expect(read?.meta.complete).toBe(true);
  });
});

describe('the meta', () => {
  const metaOf = (over: Record<string, unknown>) => readEnvelope(envelope({ meta: { ...META, ...over } }))?.meta;

  it('says which instant the answer is as of and whether that is the time of the statement', () => {
    expect(metaOf({})).toMatchObject({ asOf: instantOfWire('2026-11-17T03:00:00.000000Z'), live: false });
    expect(metaOf({ live: true })).toMatchObject({ live: true });
    expect(metaOf({ as_of: undefined })).toMatchObject({ asOf: '' });
  });

  it('says it is complete only when nothing says it is not: whatever it says of itself, a cut, a partial answer or a population that was not observed is not complete', () => {
    expect(metaOf({})?.complete).toBe(true);
    expect(metaOf({ complete: false })?.complete).toBe(false);
    expect(metaOf({ truncated: ['rows'] })?.complete).toBe(false);
    expect(metaOf({ partial: true })?.complete).toBe(false);
    expect(metaOf({ unobserved: [{ connection: 'e1', kind: 'widgets', scope: 'bay=east' }], unobserved_total: 1 })?.complete).toBe(false);
  });

  it('names the bounds that cut the answer, the populations that were not observed and how many there were in all', () => {
    expect(metaOf({ truncated: ['rows', 'scan'], limit_reached: true, partial: true, unobserved: [{ connection: 'e1', kind: 'widgets', scope: 'bay=east' }], unobserved_total: 4 })).toMatchObject({
      cut: ['rows', 'scan'],
      limitReached: true,
      partial: true,
      unobserved: [{ kind: 'widgets', scope: 'bay=east' }],
      unobservedTotal: 4,
    });
  });

  it('says the bound on the rows that the history applied', () => {
    expect(metaOf({})?.maxRows).toBe(1000);
    expect(metaOf({ budgets: {} })?.maxRows).toBeUndefined();
  });
});

describe('the times of a resource and of a relationship that are only bounds', () => {
  const GAP = '2026-11-17T02:00:00.000000Z';
  const marked = (over: Record<string, unknown>) => ({ ...WIDGET, ...over });
  const nodeCell = (node: Record<string, unknown>) => readEnvelope(envelope({ graph: { nodes: [node], edges: [] } }))?.rows[0]?.[0];
  const edgeCell = (edge: Record<string, unknown>) => readEnvelope(envelope({ columns: [{ name: 'r', type: 'edge' }], rows: [[{ edge: 0 }]], graph: { nodes: [WIDGET, SPROCKET], edges: [edge] } }))?.rows[0]?.[0];

  it('are none for a state that was seen as it happened', () => {
    expect(nodeCell(WIDGET)).toMatchObject({ node: { bounds: [] } });
    expect(nodeCell(marked({ valid_to: '2026-11-17T02:30:00.000000Z' }))).toMatchObject({ node: { bounds: [] } });
    expect(nodeCell(marked({ valid_from_gap: null }))).toMatchObject({ node: { bounds: [] } });
  });

  it('say the beginning of a resource is some time after the start of a gap and no later than the instant it was noticed', () => {
    expect(nodeCell(marked({ valid_from_gap: GAP }))).toMatchObject({ node: { bounds: [{ end: 'began', after: instantOfWire(GAP), by: instantOfWire('2026-11-17T02:14:00.000000Z') }] } });
  });

  it('say the end of a state as they say its beginning, and both when both are bounds', () => {
    const both = nodeCell(marked({ valid_from_gap: GAP, valid_to: '2026-11-17T02:40:00.000000Z', valid_to_gap: '2026-11-17T02:20:00.000000Z' }));

    expect(both).toMatchObject({
      node: {
        bounds: [
          { end: 'began', after: instantOfWire(GAP), by: instantOfWire('2026-11-17T02:14:00.000000Z') },
          { end: 'ended', after: instantOfWire('2026-11-17T02:20:00.000000Z'), by: instantOfWire('2026-11-17T02:40:00.000000Z') },
        ],
      },
    });
  });

  it('are said of a relationship as of a resource', () => {
    expect(edgeCell({ ...OWNS, valid_from_gap: GAP })).toMatchObject({ edge: { bounds: [{ end: 'began', after: instantOfWire(GAP), by: instantOfWire('2026-11-17T02:15:00.000000Z') }] } });
    expect(edgeCell(OWNS)).toMatchObject({ edge: { bounds: [] } });
  });

  it.each([
    ['a gap for a time that is not given', { valid_from: undefined, valid_from_gap: GAP }],
    ['a gap that is not an instant', { valid_from_gap: 'before' }],
    ['a gap that is a number', { valid_from_gap: 7 }],
    ['a gap that is empty', { valid_from_gap: '' }],
    ['a gap that starts after the time it qualifies', { valid_from_gap: '2026-11-17T02:30:00.000000Z' }],
    ['a gap for an end that is not given', { valid_to_gap: GAP }],
  ])('make the answer unreadable with %s: a mark that cannot be read is never taken for no mark', (_say, over) => {
    expect(readEnvelope(envelope({ graph: { nodes: [{ ...WIDGET, ...over }], edges: [] } }))).toBeUndefined();
    expect(readEnvelope(envelope({ graph: { nodes: [WIDGET, SPROCKET], edges: [{ ...OWNS, ...over }] } }))).toBeUndefined();
  });

  it('count the rows that hold a resource or a relationship with one, in a cell, a list, a map or a path, and each row once', () => {
    const read = readEnvelope(
      envelope({
        columns: [{ name: 'a', type: 'any' }, { name: 'b', type: 'any' }],
        rows: [
          [{ node: 0 }, { node: 0 }],
          [{ node: 1 }, { string: 'x' }],
          [{ list: [{ node: 1 }, { node: 0 }] }, null],
          [{ map: { r: { edge: 0 } } }, null],
          [{ path: { nodes: [1, 0], edges: [0] } }, null],
          [{ int: 3 }, { time: '2026-11-17T02:14:00.000000Z' }],
        ],
        graph: { nodes: [marked({ valid_from_gap: GAP }), SPROCKET], edges: [{ ...OWNS, valid_from_gap: GAP }] },
      }),
    );

    expect(read?.boundedRows).toBe(4);
  });

  it('are none in an answer whose graph holds none', () => {
    expect(readEnvelope(envelope())?.boundedRows).toBe(0);
  });

  it('are said as a whole by the meta when a cell that is a bare instant holds one', () => {
    expect(readEnvelope(envelope({ meta: { ...META, bounded_instants: true } }))?.meta.boundedInstants).toBe(true);
    expect(readEnvelope(envelope())?.meta.boundedInstants).toBe(false);
    expect(readEnvelope(envelope({ meta: { ...META, bounded_instants: 'yes' } }))?.meta.boundedInstants).toBe(false);
  });
});
