import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { ENVELOPE_VERSION, instantOfWire, readEnvelope } from './statement-envelope';

// The envelope as the hub writes it (version 3: `backend/pkg/graphquery`, `Envelope`, which `ReadEnvelope` reads in Go over the same golden files), read into what a window draws: a fixture of an invented graph (widgets and sprockets), changed one member at a time.

const resource = (type: string, id: string, scope = [{ dimension: 'bay', value: 'east' }]) => ({
  pluginID: 'acme',
  route: { connection: 'c1' },
  reference: { address: { provider: 'acme', authority: 'authority:c1', type, scope, id } },
  addressKey: JSON.stringify([
    'omniview.address.v1',
    'acme',
    'authority:c1',
    type,
    scope.map(({ dimension, value }) => [dimension, value]),
    id,
  ]),
});
const node = (type: string, id: string, over: Record<string, unknown> = {}) => ({
  resource: resource(type, id),
  from: '1794881640000000',
  to: '',
  fromGap: '',
  toGap: '',
  labels: {},
  withheldLabels: [],
  attributes: null,
  unresolved: false,
  ...over,
});
const edge = (over: Record<string, unknown> = {}) => ({
  source: 0,
  target: 1,
  type: 'owns',
  label: '',
  sense: 'forward',
  origin: 'stored',
  from: '1794881700000000',
  to: '',
  fromGap: '',
  toGap: '',
  ...over,
});

const WIDGET = node('widgets', 'alpha', {
  labels: { app: 'checkout' },
  withheldLabels: ['token'],
  attributes: { ready: true },
});
const SPROCKET = node('sprockets', 'beta', { from: '1794881700000000' });
const NAMED_ONLY = node('widgets', 'gamma', { from: '', unresolved: true });
const OWNS = edge();
const USED_BY = edge({
  source: 1,
  target: 0,
  type: 'uses',
  label: 'app=checkout',
  sense: 'inverse',
});
const META = {
  asOf: '1794884400000000',
  live: false,
  complete: true,
  truncated: [],
  cuts: [],
  limitReached: false,
  partial: false,
  unobserved: [],
  unobservedTotal: 0,
  maxRows: 1000,
  boundedInstants: false,
};

const envelope = (over: Record<string, unknown> = {}) => ({
  version: ENVELOPE_VERSION,
  columns: [{ name: 'n', type: 'node' }],
  rows: [[{ node: 0 }]],
  graph: { nodes: [WIDGET, SPROCKET, NAMED_ONLY], edges: [OWNS, USED_BY] },
  meta: META,
  ...over,
});

/** The first cell of the first row of an envelope with one column of `type` and one cell. */
const cellOf = (cell: unknown, type = 'any') =>
  readEnvelope(envelope({ columns: [{ name: 'c', type }], rows: [[cell]] }))?.rows[0]?.[0];

const micros = (millis: number, extra = 0n): string => (BigInt(millis) * 1000n + extra).toString();

describe('the version of the envelope', () => {
  it('is 3', () => {
    expect(ENVELOPE_VERSION).toBe(3);
  });
});

describe('an instant that the history writes in a cell', () => {
  it('is microseconds since the epoch, with the fraction it has', () => {
    expect(instantOfWire('2026-11-17T02:14:00.000000Z')).toBe(
      micros(Date.UTC(2026, 10, 17, 2, 14, 0)),
    );
    expect(instantOfWire('2026-11-17T02:14:00.123456Z')).toBe(
      micros(Date.UTC(2026, 10, 17, 2, 14, 0), 123456n),
    );
    expect(instantOfWire('2026-11-17T02:14:00Z')).toBe(micros(Date.UTC(2026, 10, 17, 2, 14, 0)));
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
        columns: [
          { name: 'a', type: 'string' },
          { name: 'b', type: 'integer' },
          { name: 'c', type: 'any' },
          { name: 'd', type: 'boolean' },
          { name: 'e', type: 'timestamp' },
          { name: 'f', type: 'json' },
          { name: 'g', type: 'any' },
        ],
        rows: [
          [
            { string: 'web-1' },
            { int: 3 },
            { float: 1.5 },
            { bool: true },
            { time: '2026-11-17T02:14:00.000000Z' },
            { json: { a: [1, 2] } },
            null,
          ],
        ],
      }),
    );

    expect(read?.columns).toEqual([
      { name: 'a', type: 'string' },
      { name: 'b', type: 'integer' },
      { name: 'c', type: 'any' },
      { name: 'd', type: 'boolean' },
      { name: 'e', type: 'timestamp' },
      { name: 'f', type: 'json' },
      { name: 'g', type: 'any' },
    ]);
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
    expect(cellOf({ float: 2 ** 53 })).toEqual({ tag: 'float', text: '9007199254740992' });
    expect(cellOf({ json: { bytes: 2 ** 53 } })).toEqual({
      tag: 'json',
      text: '{"bytes":9007199254740992}',
    });
  });

  it('holds the cell of a label recorded by name only, whether it stands alone or in a list or a map', () => {
    expect(cellOf({ withheld: true }, 'label')).toEqual({ tag: 'withheld' });
    expect(cellOf({ list: [{ string: 'a' }, { withheld: true }] })).toEqual({
      tag: 'list',
      items: [{ tag: 'string', text: 'a' }, { tag: 'withheld' }],
    });
    expect(cellOf({ map: { app: { string: 'checkout' }, token: { withheld: true } } })).toEqual({
      tag: 'map',
      entries: [
        ['app', { tag: 'string', text: 'checkout' }],
        ['token', { tag: 'withheld' }],
      ],
    });
  });

  it('gives the resource of a node cell as the host names it, and says whether the history holds a state of it at the instant', () => {
    const read = cellOf({ node: 0 }, 'node');
    expect(read).toMatchObject({
      tag: 'node',
      node: { resource: WIDGET.resource, from: WIDGET.from, unresolved: false, bounds: [] },
    });
    expect(cellOf({ node: 2 }, 'node')).toMatchObject({
      tag: 'node',
      node: { resource: NAMED_ONLY.resource, unresolved: true, bounds: [] },
    });
  });

  it('resolves paths and rows to the named positions, not the first state of a repeated address', () => {
    const newer = { ...WIDGET, from: '1794881800000000', attributes: { ready: false } };
    const graph = {
      nodes: [{ ...WIDGET, to: newer.from }, SPROCKET, newer],
      edges: [edge({ to: newer.from }), edge({ source: 2, from: newer.from })],
    };
    const read = readEnvelope(
      envelope({
        columns: [
          { name: 'state', type: 'node' },
          { name: 'route', type: 'path' },
        ],
        rows: [
          [{ node: 2 }, { path: { nodes: [1, 2], edges: [1] } }],
          [{ node: 0 }, { path: { nodes: [0, 1], edges: [0] } }],
        ],
        graph,
      }),
    );
    expect(read?.rows).toMatchObject([
      [
        { node: { from: newer.from } },
        {
          nodes: [{ from: SPROCKET.from }, { from: newer.from }],
          edges: [{ source: { from: newer.from } }],
        },
      ],
      [
        { node: { from: WIDGET.from } },
        {
          nodes: [{ from: WIDGET.from }, { from: SPROCKET.from }],
          edges: [{ source: { from: WIDGET.from } }],
        },
      ],
    ]);
    expect(
      readEnvelope(envelope({ graph, rows: [[{ path: { nodes: [0, 1], edges: [1] } }]] })),
    ).toBeUndefined();
  });

  it('keeps the incarnation of the reference of a resource, when the history recorded one', () => {
    const named = {
      ...WIDGET,
      resource: {
        ...WIDGET.resource,
        reference: { ...WIDGET.resource.reference, incarnation: 'uid-1' },
      },
    };

    expect(
      readEnvelope(envelope({ graph: { nodes: [named], edges: [] } }))?.nodes[0]?.resource.reference
        .incarnation,
    ).toBe('uid-1');
    expect(
      readEnvelope(envelope({ graph: { nodes: [WIDGET], edges: [] } }))?.nodes[0]?.resource
        .reference,
    ).not.toHaveProperty('incarnation');
  });

  it('keeps the sense a relationship reads in, its label and the resources at its two ends, from the end it reads from', () => {
    const read = cellOf({ edge: 1 }, 'edge');
    expect(read).toMatchObject({
      tag: 'edge',
      edge: { type: 'uses', label: 'app=checkout', sense: 'inverse', bounds: [] },
    });
    expect(
      read?.tag === 'edge'
        ? [
            read.edge.source.resource.reference.address.id,
            read.edge.target.resource.reference.address.id,
          ]
        : [],
    ).toEqual(['beta', 'alpha']);
    expect(cellOf({ edge: 0 }, 'edge')).toMatchObject({
      edge: { type: 'owns', label: '', sense: 'forward' },
    });
  });

  it('leaves out what joined the ends of a relationship that keys made, which a statement does not ask for and no window draws', () => {
    const via = { kind: 'ip', value: '10.0.0.1', rule: 'same-address', strength: 'strong' };
    const read = readEnvelope(
      envelope({
        columns: [{ name: 'r', type: 'edge' }],
        rows: [[{ edge: 0 }]],
        graph: { nodes: [WIDGET, SPROCKET], edges: [edge({ origin: 'keys', via })] },
      }),
    );

    expect(read?.edges[0]).toMatchObject({ type: 'owns', sense: 'forward' });
    expect(read?.edges[0]).not.toHaveProperty('via');
  });

  it('names the resources along a path and the exact relationships it crosses, even against their sense', () => {
    const read = cellOf({ path: { nodes: [0, 1], edges: [1] } }, 'path');

    expect(read).toMatchObject({
      tag: 'path',
      hops: 1,
      edges: [{ type: 'uses', sense: 'inverse' }],
    });
    expect(
      read?.tag === 'path' ? read.nodes.map((one) => one.resource.reference.address.id) : [],
    ).toEqual(['alpha', 'beta']);
    expect(cellOf({ path: { nodes: [1, 0, 1], edges: [0, 1] } }, 'path')).toMatchObject({
      tag: 'path',
      hops: 2,
    });
  });

  it('says a cell of a tag this version does not know is one it does not know, and keeps the rest of the answer', () => {
    const read = readEnvelope(
      envelope({
        columns: [
          { name: 'a', type: 'any' },
          { name: 'b', type: 'any' },
        ],
        rows: [[{ interval: 'P1D' }, { string: 'x' }]],
      }),
    );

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
    expect(
      readEnvelope(envelope({ columns: [{ name: 'c', type: 'any' }], rows: [[cell]] })),
    ).toBeUndefined();
  });

  it.each([
    ['not an object', 'no'],
    ['without a graph', { version: 3, columns: [], rows: [], meta: META }],
    ['with columns that are not a list', envelope({ columns: 'n' })],
    ['with a column that has no type', envelope({ columns: [{ name: 'n' }] })],
    [
      'with a row of another width than the columns',
      envelope({ rows: [[{ node: 0 }, { node: 1 }]] }),
    ],
    [
      'with a graph whose node has no resource',
      envelope({ graph: { nodes: [{ ...WIDGET, resource: undefined }], edges: [] } }),
    ],
    [
      'with a node whose resource has no address',
      envelope({
        graph: {
          nodes: [{ ...WIDGET, resource: { ...WIDGET.resource, reference: {} } }],
          edges: [],
        },
      }),
    ],
    [
      'with a node whose instant is not the hub’s',
      envelope({
        graph: { nodes: [{ ...WIDGET, from: '2026-11-17T02:14:00.000000Z' }], edges: [] },
      }),
    ],
    [
      'with an edge to a node the graph does not have',
      envelope({ graph: { nodes: [WIDGET], edges: [edge({ target: 4 })] } }),
    ],
    [
      'with an edge that has no type',
      envelope({ graph: { nodes: [WIDGET, SPROCKET], edges: [edge({ type: '' })] } }),
    ],
    [
      'with an edge of no sense',
      envelope({ graph: { nodes: [WIDGET, SPROCKET], edges: [edge({ sense: 'sideways' })] } }),
    ],
    ['without a meta', envelope({ meta: undefined })],
    ['with a meta that has no instant', envelope({ meta: { ...META, asOf: undefined } })],
  ])('is unreadable when it is %s', (_say, held) => {
    expect(readEnvelope(held)).toBeUndefined();
  });

  it('is read with no rows: a statement that matches nothing is an answer, and the columns are still said', () => {
    expect(readEnvelope(envelope({ rows: [] }))).toMatchObject({
      columns: [{ name: 'n', type: 'node' }],
      rows: [],
    });
  });

  it('ignores a member it does not know, as a reader of the envelope does', () => {
    const read = readEnvelope(
      envelope({
        extra: 1,
        columns: [{ name: 'n', type: 'node', width: 3 }],
        meta: { ...META, invented: true },
      }),
    );

    expect(read?.columns).toEqual([{ name: 'n', type: 'node' }]);
    expect(read?.meta.complete).toBe(true);
  });
});

describe('the meta', () => {
  const metaOf = (over: Record<string, unknown>) =>
    readEnvelope(envelope({ meta: { ...META, ...over } }))?.meta;

  it('says which instant the answer is as of and whether that is the time of the statement', () => {
    expect(metaOf({})).toMatchObject({ asOf: META.asOf, live: false });
    expect(metaOf({ live: true })).toMatchObject({ live: true });
    expect(metaOf({ asOf: '' })).toMatchObject({ asOf: '' });
  });

  it('says it is complete only when nothing says it is not: whatever it says of itself, a cut, a partial answer or a population that was not observed is not complete', () => {
    expect(metaOf({})?.complete).toBe(true);
    expect(metaOf({ complete: false })?.complete).toBe(false);
    expect(metaOf({ truncated: ['rows'] })?.complete).toBe(false);
    expect(metaOf({ cuts: [{ op: 'a', causes: ['rows'], effect: 'incomplete' }] })?.complete).toBe(
      false,
    );
    expect(metaOf({ cuts: [{ op: 'a', causes: [], effect: 'bound' }] })?.complete).toBe(false);
    expect(metaOf({ unobservedTotal: 1 })?.complete).toBe(false);
    expect(metaOf({ limitReached: true })?.complete).toBe(true);
    expect(metaOf({ partial: true })?.complete).toBe(false);
    expect(
      metaOf({
        unobserved: [{ connection: 'c1', type: 'widgets', scope: 'bay=east' }],
        unobservedTotal: 1,
      })?.complete,
    ).toBe(false);
  });

  it('names the bounds that cut the answer, the populations that were not observed and how many there were in all', () => {
    expect(
      metaOf({
        truncated: ['rows', 'scan'],
        limitReached: true,
        partial: true,
        unobserved: [{ connection: 'c1', type: 'widgets', scope: 'bay=east' }],
        unobservedTotal: 4,
      }),
    ).toMatchObject({
      truncated: ['rows', 'scan'],
      limitReached: true,
      partial: true,
      unobserved: [{ connection: 'c1', type: 'widgets', scope: 'bay=east' }],
      unobservedTotal: 4,
    });
  });

  it('refuses a total that is fewer than the populations it counts', () => {
    expect(
      metaOf({
        unobserved: [{ connection: 'c1', type: 'widgets', scope: '' }],
        unobservedTotal: 0,
      }),
    ).toBeUndefined();
    expect(
      metaOf({ unobserved: [{ connection: 'c1', type: 'widgets', scope: '' }], unobservedTotal: 1 })
        ?.unobservedTotal,
    ).toBe(1);
  });

  it('says the bound on the rows that the history applied', () => {
    expect(metaOf({})?.maxRows).toBe(1000);
    expect(metaOf({ maxRows: 0 })?.maxRows).toBeUndefined();
  });
});

describe('the times of a resource and of a relationship that are only bounds', () => {
  const GAP = '1794881580000000';
  const marked = (over: Record<string, unknown>) => ({ ...WIDGET, ...over });
  const nodeCell = (held: Record<string, unknown>) =>
    readEnvelope(envelope({ graph: { nodes: [held], edges: [] } }))?.rows[0]?.[0];
  const edgeCell = (held: Record<string, unknown>) =>
    readEnvelope(
      envelope({
        columns: [{ name: 'r', type: 'edge' }],
        rows: [[{ edge: 0 }]],
        graph: { nodes: [WIDGET, SPROCKET], edges: [held] },
      }),
    )?.rows[0]?.[0];

  it('are none for a state that was seen as it happened', () => {
    expect(nodeCell(WIDGET)).toMatchObject({ node: { bounds: [] } });
    expect(nodeCell(marked({ to: '1794882000000000' }))).toMatchObject({ node: { bounds: [] } });
  });

  it('say the beginning of a resource is some time after the start of a gap and no later than the instant it was noticed', () => {
    expect(nodeCell(marked({ fromGap: GAP }))).toMatchObject({
      node: { bounds: [{ end: 'began', after: GAP, by: WIDGET.from }] },
    });
  });

  it('say the end of a state as they say its beginning, and both when both are bounds', () => {
    expect(
      nodeCell(marked({ fromGap: GAP, to: '1794882400000000', toGap: '1794882000000000' })),
    ).toMatchObject({
      node: {
        bounds: [
          { end: 'began', after: GAP, by: WIDGET.from },
          { end: 'ended', after: '1794882000000000', by: '1794882400000000' },
        ],
      },
    });
  });

  it('are said of a relationship as of a resource', () => {
    expect(edgeCell(edge({ fromGap: GAP }))).toMatchObject({
      edge: { bounds: [{ end: 'began', after: GAP, by: OWNS.from }] },
    });
    expect(edgeCell(OWNS)).toMatchObject({ edge: { bounds: [] } });
  });

  it.each([
    ['a gap for a time that is not given', { from: '', fromGap: GAP }],
    ['a gap that is not an instant', { fromGap: 'before' }],
    ['a gap that is a number', { fromGap: 7 }],
    ['a gap that starts after the time it qualifies', { fromGap: '1794889999000000' }],
    ['a gap for an end that is not given', { toGap: GAP }],
  ])(
    'make the answer unreadable with %s: a mark that cannot be read is never taken for no mark',
    (_say, over) => {
      expect(
        readEnvelope(envelope({ graph: { nodes: [{ ...WIDGET, ...over }], edges: [] } })),
      ).toBeUndefined();
      expect(
        readEnvelope(
          envelope({ graph: { nodes: [WIDGET, SPROCKET], edges: [{ ...OWNS, ...over }] } }),
        ),
      ).toBeUndefined();
    },
  );

  it('count the rows that hold a resource or a relationship with one, in a cell, a list, a map or a path, and each row once', () => {
    const read = readEnvelope(
      envelope({
        columns: [
          { name: 'a', type: 'any' },
          { name: 'b', type: 'any' },
        ],
        rows: [
          [{ node: 0 }, { node: 0 }],
          [{ node: 1 }, { string: 'x' }],
          [{ list: [{ node: 1 }, { node: 0 }] }, null],
          [{ map: { r: { edge: 0 } } }, null],
          [{ path: { nodes: [1, 0], edges: [0] } }, null],
          [{ int: 3 }, { time: '2026-11-17T02:14:00.000000Z' }],
        ],
        graph: { nodes: [marked({ fromGap: GAP }), SPROCKET], edges: [edge({ fromGap: GAP })] },
      }),
    );

    expect(read?.boundedRows).toBe(4);
  });

  it('marks a path whose relationship, but neither end, began after an observation gap', () => {
    const read = readEnvelope(
      envelope({
        columns: [{ name: 'p', type: 'path' }],
        rows: [[{ path: { nodes: [0, 1], edges: [0] } }]],
        graph: { nodes: [WIDGET, SPROCKET], edges: [edge({ fromGap: GAP })] },
      }),
    );

    expect(read?.boundedRows).toBe(1);
  });

  it('are none in an answer whose graph holds none, and are said as a whole by the meta when a cell that is a bare instant holds one', () => {
    expect(readEnvelope(envelope())?.boundedRows).toBe(0);
    expect(
      readEnvelope(envelope({ meta: { ...META, boundedInstants: true } }))?.meta.boundedInstants,
    ).toBe(true);
    expect(readEnvelope(envelope())?.meta.boundedInstants).toBe(false);
  });
});

// What the hub answers a window, as the files of the hub's own tests pin it, which `ReadEnvelope` reads in Go. The two readers hold the same documents.
const golden = (name: string): { readonly envelopeVersion: number; readonly envelope: unknown } => {
  const held: unknown = JSON.parse(
    readFileSync(
      resolve(__dirname, '../../../../../backend/pkg/graphquery/testdata', name),
      'utf8',
    ),
  );
  return held as { envelopeVersion: number; envelope: unknown };
};

describe('the golden files of the hub', () => {
  it('rejects the same malformed envelopes as the Go reader', () => {
    const cases = JSON.parse(
      readFileSync(
        resolve(__dirname, '../../../../../backend/pkg/graphquery/testdata/badEnvelopes.json'),
        'utf8',
      ),
    ) as Record<string, Record<string, unknown>>;
    const base = {
      ...(golden('statement.json').envelope as Record<string, unknown>),
      columns: [{ name: 'c', type: 'any' }],
      rows: [[{ path: { nodes: [0, 1], edges: [0] } }]],
    };
    expect(readEnvelope(base)?.rows[0]?.[0]).toMatchObject({ tag: 'path', hops: 1 });
    for (const [name, change] of Object.entries(cases)) {
      const bad =
        typeof change.omit === 'string'
          ? Object.fromEntries(Object.entries(base).filter(([key]) => key !== change.omit))
          : { ...base, ...change };
      expect(readEnvelope(bad), name).toBeUndefined();
    }
  });

  it.each(['statement.json', 'statementNodes.json', 'statementCut.json'])(
    '%s is an envelope of this version that is read',
    (name) => {
      const answer = golden(name);

      expect(answer.envelopeVersion).toBe(ENVELOPE_VERSION);
      const read = readEnvelope(answer.envelope);
      expect(read).toBeDefined();
      expect(read?.rows.length).toBeGreaterThan(0);
      for (const held of read?.nodes ?? []) {
        expect(held.resource.route.connection).toBe('c1');
        expect(held.resource.addressKey).not.toBe('');
      }
    },
  );

  it('names the ends of a relationship in the order it reads', () => {
    const read = readEnvelope(golden('statement.json').envelope);

    expect(
      read?.edges.map((one) => [
        one.sense,
        one.source.resource.reference.address.type,
        one.target.resource.reference.address.type,
      ]),
    ).toContainEqual(['inverse', 'replicasets', 'pods']);
  });

  it('says what a cut answer says of itself: the bounds, and the population it did not read, by its connection', () => {
    const read = readEnvelope(golden('statementCut.json').envelope);

    expect(read?.meta).toMatchObject({
      complete: false,
      truncated: ['fanOut', 'rows'],
      limitReached: true,
      partial: true,
      unobservedTotal: 4,
    });
    expect(read?.meta.unobserved).toEqual([
      { connection: 'c1', type: 'pods', scope: 'namespace=default' },
    ]);
  });
});
