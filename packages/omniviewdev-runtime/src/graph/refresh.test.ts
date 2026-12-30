import { parseInstant } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import type { ReadChanges, ReadEdge, ReadNeighbourhood, ReadNode, ReadVersion } from './read';
import {
  axisChangesOf,
  joinTail,
  joinVersions,
  membersOf,
  sameNeighbourhood,
  settledMillis,
} from './refresh';

// What a read made again does with what a page holds. Instants are the host's: a count of microseconds, as text. The kit's function that reads one is the caller's, as a window and a plugin hand it over.
const KIT = { parseInstant };

const node = (id: string, depth = 0): ReadNode => ({
  resource: {
    pluginID: 'acme',
    route: { connection: 'north' },
    reference: {
      address: { provider: 'acme', authority: 'north', type: 'widgets', scope: [], id },
    },
    addressKey: id,
  },
  depth,
  state: 'live',
  unresolved: false,
});

const STUB: ReadNode = {
  resource: { pluginID: 'other', route: { connection: '' }, addressKey: '' },
  depth: 1,
  state: 'live',
  unresolved: false,
  stub: { plugin: 'other', type: 'gizmos' },
};

const read = (
  nodes: readonly ReadNode[],
  overrides: Partial<ReadNeighbourhood> = {},
): ReadNeighbourhood => ({
  nodes,
  edges: [],
  coverage: { unobserved: [] },
  truncation: { truncated: false, causes: [] },
  settled: '1000',
  ...overrides,
});

const page = (overrides: Partial<ReadChanges> = {}): ReadChanges => ({
  nodes: [],
  edges: [],
  truncation: { causes: [] },
  settled: '500',
  ...overrides,
});

const version = (
  from: string,
  to = '',
  endReason: ReadVersion['endReason'] = to === '' ? '' : 'changed',
): ReadVersion => ({
  from,
  fromGap: '',
  to,
  toGap: '',
  incarnation: '',
  labels: {},
  withheldLabels: [],
  attributes: null,
  endReason,
  sourceRevision: '',
  eventTime: '',
  endEventTime: '',
});

describe('whether an answer says anything the last one did not', () => {
  it('says two answers that differ only in the instant they are complete up to say the same', () => {
    const held = read([node('a'), node('b', 1)]);

    expect(sameNeighbourhood(held, { ...held, settled: '2000' })).toBe(true);
    expect(
      sameNeighbourhood(held, {
        nodes: held.nodes,
        edges: held.edges,
        coverage: held.coverage,
        truncation: held.truncation,
      }),
    ).toBe(true);
    expect(sameNeighbourhood(held, held)).toBe(true);
  });

  it('ignores object field order, including nested facts, but not a changed status, group or list order', () => {
    const withFacts = (attributes: ReadNode['attributes']): ReadNeighbourhood =>
      read([attributes === undefined ? node('a') : { ...node('a'), attributes }]);
    const facts = { status: 'Ready', zone: 'north', details: { active: true, steps: [1, 2] } };
    const held = withFacts(facts);

    expect(
      sameNeighbourhood(
        held,
        withFacts({ details: { steps: [1, 2], active: true }, zone: 'north', status: 'Ready' }),
      ),
    ).toBe(true);
    expect(sameNeighbourhood(held, withFacts({ ...facts, status: 'Stopped' }))).toBe(false);
    expect(sameNeighbourhood(held, withFacts({ ...facts, zone: 'south' }))).toBe(false);
    expect(
      sameNeighbourhood(held, withFacts({ ...facts, details: { active: true, steps: [2, 1] } })),
    ).toBe(false);
    expect(sameNeighbourhood(held, withFacts(undefined))).toBe(false);
    expect(sameNeighbourhood(withFacts({}), withFacts({ zone: 'north' }))).toBe(false);
    expect(membersOf(held)).toBe(membersOf(withFacts(undefined)));
  });

  it('notices a change to an edge fact or its provenance even when both ends and the interval stay the same', () => {
    const via = {
      kind: 'account',
      value: '',
      rule: 'shared',
      strength: 'weak',
      with: { kind: 'region', value: 'north' },
    };
    const edge: ReadEdge = {
      source: 0,
      target: 1,
      type: 'uses',
      from: '1',
      to: '',
      sense: 'forward',
      origin: 'stored',
      attributes: { path: '/data', mode: 'read' },
    };
    const withEdge = (value: ReadEdge): ReadNeighbourhood =>
      read([node('a'), node('b', 1)], { edges: [value] });
    const held = withEdge(edge);

    expect(
      sameNeighbourhood(held, withEdge({ ...edge, attributes: { mode: 'read', path: '/data' } })),
    ).toBe(true);
    expect(
      sameNeighbourhood(held, withEdge({ ...edge, attributes: { mode: 'write', path: '/data' } })),
    ).toBe(false);
    expect(sameNeighbourhood(held, withEdge({ ...edge, sense: 'inverse' }))).toBe(false);
    expect(sameNeighbourhood(held, withEdge({ ...edge, origin: 'live' }))).toBe(false);

    const linked: ReadEdge = {
      source: 0,
      target: 1,
      type: 'same_resource',
      from: '1',
      to: '',
      sense: 'symmetric',
      origin: 'keys',
      via,
    };
    expect(
      sameNeighbourhood(
        withEdge(linked),
        withEdge({ ...linked, via: { ...via, with: { value: 'north', kind: 'region' } } }),
      ),
    ).toBe(true);
    expect(
      sameNeighbourhood(
        withEdge(linked),
        withEdge({ ...linked, via: { ...via, strength: 'strong' } }),
      ),
    ).toBe(false);
    expect(
      sameNeighbourhood(
        withEdge(linked),
        withEdge({ ...linked, via: { ...via, with: { kind: 'region', value: 'south' } } }),
      ),
    ).toBe(false);
    expect(sameNeighbourhood(withEdge(linked), withEdge({ ...linked, conflict: true }))).toBe(
      false,
    );
  });

  it('says an answer with another resource, relationship, coverage or truncation says something else', () => {
    const held = read([node('a'), node('b', 1)], {
      edges: [{ source: 0, target: 1, type: 'owns', from: '1', to: '' }],
    });

    expect(sameNeighbourhood(held, { ...held, nodes: [node('a'), node('c', 1)] })).toBe(false);
    expect(
      sameNeighbourhood(held, {
        ...held,
        edges: [{ source: 0, target: 1, type: 'owns', from: '1', to: '2' }],
      }),
    ).toBe(false);
    expect(
      sameNeighbourhood(held, {
        ...held,
        coverage: { unobserved: [{ type: 'widgets', scope: '' }] },
      }),
    ).toBe(false);
    expect(
      sameNeighbourhood(held, { ...held, truncation: { truncated: true, causes: ['nodes'] } }),
    ).toBe(false);
  });
});

describe('which resources an answer holds', () => {
  it('names them whatever order they are listed in, and names another set differently', () => {
    expect(membersOf(read([node('b'), node('a', 1)]))).toBe(
      membersOf(read([node('a'), node('b', 1)])),
    );
    expect(membersOf(read([node('a'), node('b', 1)]))).not.toBe(
      membersOf(read([node('a'), node('c', 1)])),
    );
  });

  it('is never empty, so that no answer yet can be told from an answer of nothing', () => {
    expect(membersOf(read([]))).not.toBe('');
  });

  it('leaves out a stub, which stands for no resource', () => {
    expect(membersOf(read([node('a'), STUB]))).toBe(membersOf(read([node('a')])));
  });
});

describe('the instant an answer is complete up to', () => {
  it('is in milliseconds since 1970', () => {
    expect(settledMillis({ settled: '1700000000123456' }, KIT)).toBe(1_700_000_000_123);
  });

  it('is nothing when the host names none, or names something that is no instant', () => {
    expect(settledMillis({}, KIT)).toBeUndefined();
    expect(settledMillis({ settled: '' }, KIT)).toBeUndefined();
    expect(settledMillis({ settled: 'soon' }, KIT)).toBeUndefined();
  });
});

describe('the changes of a read, as the axis keeps them', () => {
  it('are the things and the links of every page, each with when it happened and where its gap starts', () => {
    const pages = [
      page({ nodes: [{ at: '100', atGap: '' }], edges: [{ at: '200', atGap: '150' }] }),
      page({ nodes: [{ at: '300', atGap: '' }] }),
    ];

    expect(axisChangesOf(pages)).toEqual([
      { at: '100', atGap: '' },
      { at: '200', atGap: '150' },
      { at: '300', atGap: '' },
    ]);
  });
});

describe('the changes held, with the ones that came after them', () => {
  const held = [
    { at: '100', atGap: '' },
    { at: '200', atGap: '' },
    { at: '300', atGap: '' },
  ];

  it('keeps what happened up to the instant the held changes were complete to, and says again what came after it, so that no change is held twice', () => {
    const joined = joinTail(
      held,
      '250',
      [
        page({
          nodes: [
            { at: '300', atGap: '' },
            { at: '400', atGap: '' },
          ],
          settled: '500',
        }),
      ],
      false,
      KIT,
    );

    expect(joined).toEqual({
      entries: [
        { at: '100', atGap: '' },
        { at: '200', atGap: '' },
        { at: '300', atGap: '' },
        { at: '400', atGap: '' },
      ],
      settled: '500',
      scanCut: false,
    });
  });

  it('says the bound on the work of a read when a page names it, since a time may then be when a change was found', () => {
    expect(
      joinTail(held, '250', [page({ truncation: { causes: ['scan'] } })], false, KIT)?.scanCut,
    ).toBe(true);
  });

  it('is nothing for a tail that cannot be joined: the host cut it, dated the held changes or the tail no instant, began again, or found a change after a gap', () => {
    expect(joinTail(held, '250', [page()], true, KIT)).toBeUndefined();
    expect(joinTail(held, '', [page()], false, KIT)).toBeUndefined();
    expect(joinTail(held, '250', [], false, KIT)).toBeUndefined();
    expect(joinTail(held, '250', [page({ settled: undefined })], false, KIT)).toBeUndefined();
    expect(joinTail(held, '250', [page({ settled: '200' })], false, KIT)).toBeUndefined();
    expect(
      joinTail(held, '250', [page({ nodes: [{ at: '400', atGap: '260' }] })], false, KIT),
    ).toBeUndefined();
  });
});

describe('the versions of a list, with the first page of it read again', () => {
  const held = [version('300'), version('200', '300'), version('100', '200')];

  it('replaces the versions the page reaches and keeps the older ones a person read further to', () => {
    const joined = joinVersions(
      held,
      [version('400'), version('300', '400', 'changed'), version('250', '300')],
      false,
      KIT,
    );

    expect(joined.map((each) => each.from)).toEqual(['400', '300', '250', '200', '100']);
  });

  it('is the page and no more when the list is that page', () => {
    expect(joinVersions(held, [version('400')], true, KIT).map((each) => each.from)).toEqual([
      '400',
    ]);
  });

  it('is the list held, itself, when the page says nothing new of it, so that what is drawn of it is not made again', () => {
    expect(joinVersions(held, [version('300'), version('200', '300')], false, KIT)).toBe(held);
  });

  it('is a list of its own when a version of it has ended since, or ended another way', () => {
    expect(joinVersions(held, [version('300', '350'), version('200', '300')], false, KIT)).not.toBe(
      held,
    );
    expect(
      joinVersions(held, [version('300'), version('200', '300', 'removed')], false, KIT),
    ).not.toBe(held);
  });
});
