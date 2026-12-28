import { describe, expect, it } from 'vitest';
import { catalogOf, recording } from '../testing';
import type { Carrier } from './carriers';
import type { Join } from './joins';
import {
  joinsOfKind,
  labelKeysOf,
  MORE_KINDS,
  MOST_LABEL_KEYS,
  NO_SCHEMA,
  ringLabelsOf,
  RINGS_MOST,
  schemaOf,
  schemaStatusOf,
  SCHEMA_NODES,
  type SchemaInput,
  type SchemaMap,
} from './schema';

// The first open as data: the map of the kinds of a connection and the card of a kind. The kinds and the joins are invented (widgets, sprockets, gadgets, doodads).

const NAMES: Readonly<Record<string, string>> = {
  widgets: 'Widget',
  sprockets: 'Sprocket',
  gadgets: 'Gadget',
};

/** A row of the answer that says how the kinds are joined: stored from the kind that holds the relationship unless it says otherwise (`null`: in no sense that is known), and all there are unless it says otherwise. */
const row = (
  type: string,
  from: string,
  to: string,
  count: number,
  inverse: boolean | null = false,
  exact = true,
): Join => ({ type, from, to, inverse: inverse ?? undefined, count, exact });

const OWNS = row('owns', 'widgets', 'sprockets', 9);
const RUNS = row('runs_on', 'sprockets', 'gadgets', 2);
const USES = row('uses', 'sprockets', 'doodads', 1, null);

const mapOf = (over: Partial<SchemaInput> = {}): SchemaMap =>
  schemaOf({
    catalog: catalogOf(),
    joins: [],
    sensesCut: false,
    recording: undefined,
    kindName: (token) => NAMES[token] ?? token,
    provider: 'acme',
    ...over,
  });

/** The id of the line a pair of kinds is drawn as, in a sense. */
const lineOf = (join: Join, sense: 'forward' | 'inverse' | 'unknown'): string =>
  JSON.stringify([join.type, join.from, join.to, sense]);

describe('the map of the kinds', () => {
  it('draws a node for each kind of the catalog, named by its plugin and counted, and a line for each way two kinds are joined, worded with its count', () => {
    const map = mapOf({ joins: [OWNS] });

    expect(map.nodes.map(({ id, label }) => [id, label])).toEqual([
      ['widgets', 'Widget'],
      ['sprockets', 'Sprocket'],
    ]);
    expect(map.nodes[0]?.sublabel).toContain('12');
    expect(map.nodes[1]?.sublabel).toContain('3');
    expect(map.edges).toHaveLength(1);
    expect(map.edges[0]).toMatchObject({
      id: lineOf(OWNS, 'forward'),
      from: 'widgets',
      to: 'sprockets',
      state: 'present',
    });
    expect(map.edges[0]?.label).toContain('9');
    expect(map.edges[0]?.directed).toBeUndefined();
    expect(map.totals).toEqual({ kinds: 2, resources: 15, relationships: 11, types: 2 });
  });

  it('reads each line in the sense of its rows: from the kind that holds the relationship, from the kind it names, and with no head when no row of the pair says', () => {
    const map = mapOf({ joins: [row('owns', 'widgets', 'sprockets', 9, true), RUNS, USES] });
    const [owns, runs, uses] = map.edges;

    expect([owns?.from, owns?.to, owns?.directed]).toEqual(['sprockets', 'widgets', undefined]);
    expect([runs?.from, runs?.to, runs?.directed]).toEqual(['sprockets', 'gadgets', undefined]);
    expect(uses?.directed).toBe(false);
  });

  it('counts the rows of a pair together, as at least so many when the count of any is not exact, and counts those of no known sense with a line of a known one', () => {
    const map = mapOf({
      joins: [
        row('owns', 'widgets', 'sprockets', 5),
        row('owns', 'widgets', 'sprockets', 3, null, false),
      ],
    });

    expect(map.edges).toHaveLength(1);
    expect(map.edges[0]).toMatchObject({ from: 'widgets', to: 'sprockets', label: 'owns 8+' });
    expect(map.edges[0]?.directed).toBeUndefined();
    expect(map.joins[0]).toMatchObject({ count: 8, atLeast: true, sense: 'forward' });
    expect(mapOf({ joins: [row('owns', 'widgets', 'sprockets', 5)] }).edges[0]?.label).toBe(
      'owns 5',
    );
  });

  it('draws a line each way when the relationships of a pair were stored in both senses, and a pair that no row says the sense of as one line with no head', () => {
    const both = mapOf({
      joins: [
        row('owns', 'widgets', 'sprockets', 4),
        row('owns', 'widgets', 'sprockets', 2, true),
        row('owns', 'widgets', 'sprockets', 1, null),
      ],
    });
    expect(both.edges.map((entry) => [entry.from, entry.to, entry.label])).toEqual([
      ['widgets', 'sprockets', 'owns 5'],
      ['sprockets', 'widgets', 'owns 2'],
    ]);

    const none = mapOf({
      joins: [
        row('owns', 'widgets', 'sprockets', 4, null),
        row('owns', 'widgets', 'sprockets', 2, null),
      ],
    });
    expect(none.edges.map((entry) => [entry.from, entry.to, entry.directed])).toEqual([
      ['widgets', 'sprockets', false],
    ]);
  });

  it('says that the history stopped looking before it knew the sense of some of them with the mark of what was partly observed, and says no count is low for it', () => {
    const cut = mapOf({ joins: [OWNS], sensesCut: true });
    const marks = (map: SchemaMap) =>
      schemaStatusOf({
        ...NO_SCHEMA,
        shown: true,
        joins: 'ready',
        view: { kind: 'ready', map, stale: undefined },
      }).flatMap((item) => ('badge' in item ? [item.badge.label] : []));

    expect(cut.sensesCut).toBe(true);
    expect(cut.partial).toBe(false);
    expect(marks(cut)).toEqual(['Partly observed']);
    expect(marks(mapOf({ joins: [OWNS] }))).toEqual([]);
    expect(
      marks(
        mapOf({ catalog: catalogOf({ coverage: { ...catalogOf().coverage, partial: true } }) }),
      ),
    ).toEqual(['Partly observed']);
  });

  it('puts the most joined kind at the centre, each kind on the ring of how many joins away it is, and the kinds joined to none on the outer ring', () => {
    const types = ['widgets', 'sprockets', 'gadgets', 'doodads'].map((name) => ({
      name,
      count: 1,
    }));
    const map = mapOf({ catalog: catalogOf({ types }), joins: [OWNS, RUNS] });

    expect(map.centreId).toBe('sprockets');
    expect(Object.fromEntries(map.nodes.map((entry) => [entry.id, entry.step]))).toEqual({
      sprockets: 0,
      widgets: 1,
      gadgets: 1,
      doodads: 2,
    });
    expect([map.steps, map.outer]).toEqual([2, 2]);
  });

  it('puts the kinds farther than the last ring of joined kinds on it, and says so in the word of that ring', () => {
    const chain = [
      ['a', 'b'],
      ['b', 'c'],
      ['c', 'd'],
      ['d', 'e'],
    ].map(([from = '', to = '']) => row('owns', from, to, 1));
    const types = ['a', 'b', 'c', 'd', 'e'].map((name) => ({ name, count: 1 }));
    const map = mapOf({ catalog: catalogOf({ types }), joins: chain });
    const steps = Object.fromEntries(map.nodes.map((entry) => [entry.id, entry.step]));

    expect(Math.max(...Object.values(steps))).toBe(RINGS_MOST);
    expect(steps[map.centreId]).toBe(0);
    expect(map.further).toBe(true);
    expect(ringLabelsOf(map)).toEqual({ [RINGS_MOST]: '2+ steps' });
    // Nothing is farther, so the ring is the one the kit words.
    expect(mapOf({ joins: [OWNS] }).further).toBe(false);
    expect(ringLabelsOf(mapOf({ joins: [OWNS] }))).toBeUndefined();
  });

  it('dims a kind that holds nothing, marks a kind that is starting as unavailable, and a kind that a relationship only names as not recorded', () => {
    const map = mapOf({
      catalog: catalogOf({ types: [{ name: 'widgets', count: 0 }] }),
      recording: recording({
        types: [
          { type: 'widgets', state: 'recording', partial: false },
          { type: 'gadgets', state: 'starting', partial: false },
        ],
      }),
      joins: [row('owns', 'widgets', 'doodads', 1)],
    });
    const byId = new Map(map.nodes.map((entry) => [entry.id, entry]));

    expect(byId.get('widgets')).toMatchObject({ dimmed: true, state: 'present' });
    expect(byId.get('gadgets')).toMatchObject({
      dimmed: false,
      state: 'unavailable',
      sublabel: undefined,
    });
    expect(byId.get('doodads')).toMatchObject({ state: 'unknown', sublabel: undefined });
  });

  it('lists a kind joined to itself, and draws no line for it: the kind carries a pill with how many relationships there are, however they were stored', () => {
    const self = row('owns', 'widgets', 'widgets', 4);
    const map = mapOf({
      joins: [
        self,
        row('owns', 'widgets', 'widgets', 2, true),
        row('uses', 'widgets', 'widgets', 3),
        OWNS,
      ],
    });
    const byId = new Map(map.nodes.map((entry) => [entry.id, entry]));

    expect(map.joins.map((join) => join.id)).toContain(lineOf(self, 'forward'));
    expect(map.joins.filter((join) => join.from === join.to && join.type === 'owns')).toHaveLength(
      1,
    );
    expect(map.edges.map((entry) => entry.id)).toEqual([lineOf(OWNS, 'forward')]);
    expect(byId.get('widgets')?.hiddenConnections).toBe(9);
    expect(byId.get('sprockets')?.hiddenConnections).toBeUndefined();
  });

  it('holds the most kinds that a map can draw, and one node stands for the rest', () => {
    const types = Array.from({ length: SCHEMA_NODES + 5 }, (_, at) => ({
      name: `kind${at}`,
      count: at,
    }));
    const map = mapOf({ catalog: catalogOf({ types }) });

    expect(map.nodes).toHaveLength(SCHEMA_NODES);
    expect(map.nodes.at(-1)).toMatchObject({ id: MORE_KINDS, state: 'group' });
    expect(map.left).toBe(6);
    expect(map.kinds).toHaveLength(SCHEMA_NODES + 5);
  });
});

describe('the card of a kind', () => {
  it('lists the joins from the kind: those that start at it, those that end at it, and those whose sense is not known, the most numerous first in each', () => {
    const map = mapOf({ joins: [OWNS, RUNS, USES] });

    expect(
      joinsOfKind(map.joins, 'sprockets').map(({ type, direction, other, count }) => [
        type,
        direction,
        other,
        count,
      ]),
    ).toEqual([
      ['runs_on', 'out', 'gadgets', 2],
      ['owns', 'in', 'widgets', 9],
      ['uses', 'none', 'doodads', 1],
    ]);
  });

  it('reads the sense of a row that was stored the other way round as ending at the kind that holds it', () => {
    const map = mapOf({ joins: [row('owns', 'widgets', 'sprockets', 9, true)] });

    expect(
      joinsOfKind(map.joins, 'widgets').map(({ direction, other }) => [direction, other]),
    ).toEqual([['in', 'sprockets']]);
    expect(
      joinsOfKind(map.joins, 'sprockets').map(({ direction, other }) => [direction, other]),
    ).toEqual([['out', 'widgets']]);
  });

  it('lists at most five label keys of the kind, the most carried first', () => {
    const carriers: Carrier[] = ['a', 'b', 'c', 'd', 'e', 'f'].map((key, at) => ({
      kind: 'widgets',
      key,
      count: at + 1,
    }));
    const keys = labelKeysOf([...carriers, { kind: 'sprockets', key: 'z', count: 99 }], 'widgets');

    expect(keys).toHaveLength(MOST_LABEL_KEYS);
    expect(keys.map((entry) => entry.key)).toEqual(['f', 'e', 'd', 'c', 'b']);
  });
});
