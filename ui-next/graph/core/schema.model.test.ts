import { describe, expect, it } from 'vitest';
import { paramsOf } from '../route';
import {
  address,
  answerRows,
  catalogOf,
  CONNECTION,
  joinsAnswer,
  keyOf,
  match,
  matches,
  opened,
  PLUGIN,
  REQUEST,
  settle,
  type World,
} from '../testing';
import { CARRIERS_STATEMENT, JOINS_STATEMENT } from './catalogStatements';
import { FIND_PAGE } from './model';
import { LIST_ROWS } from './statement';
import type { SchemaMap } from './schema';

// The first open in the model: Explore with nothing centred, on a connection that records, now. It reads what the connection records, what the history holds and how the kinds are joined, which way each relationship reads included, in one statement, and reads again
// only when the host says the history changed. The host is a fake that answers when the test says; the kinds are invented (widgets, sprockets, gadgets).

const MAP = { plugin: PLUGIN, connection: CONNECTION };
const NAMES = new Map([
  ['widgets', 'Widget'],
  ['sprockets', 'Sprocket'],
]);

/** How the kinds are joined: widgets hold nine relationships to sprockets, stored from the widget, and sprockets two to gadgets, stored from the gadget. */
const ROWS = [
  ['owns', 'widgets', 'sprockets', false, 9],
  ['runs_on', 'sprockets', 'gadgets', true, 2],
] as const;

/** How many calls the page has made to the host's history, by what it read. */
const counts = (made: World): Record<string, number> =>
  Object.fromEntries(Object.entries(made.host.calls).map(([name, list]) => [name, list.length]));

const mapOf = (made: World): SchemaMap => {
  const { view } = made.model.getSnapshot().schema;
  if (view.kind !== 'ready') {
    throw new Error('the map is not ready');
  }

  return view.map;
};

/** A page on the first open that has been answered what the connection records, the names of the kinds, what the history holds and how the kinds are joined. */
async function first(
  options: Parameters<typeof opened>[0] = {},
  answer = joinsAnswer(ROWS),
): Promise<World & { readonly detach: () => void }> {
  const made = await opened({ params: MAP, ...options });
  made.kinds.calls[0]?.resolve(NAMES);
  made.host.calls.catalog[0]?.resolve(catalogOf());
  made.host.calls.joins[0]?.resolve(answer);
  await settle();
  return made;
}

describe('what the first open reads', () => {
  it('reads what the connection records, what the history holds and one statement of how the kinds are joined, bounded, and nothing else', async () => {
    const made = await opened({ params: MAP });

    expect(made.model.getSnapshot().schema.shown).toBe(true);
    expect(counts(made)).toEqual({
      info: 1,
      neighbourhood: 0,
      changes: 0,
      coverage: 0,
      history: 0,
      actionRuns: 0,
      find: 0,
      statement: 0,
      joins: 1,
      carriers: 0,
      catalog: 1,
    });
    expect(made.host.calls.joins[0]?.request).toMatchObject({ text: JOINS_STATEMENT });
    expect(made.host.calls.joins[0]?.request.maxRows).toBeGreaterThan(0);
    expect(made.host.calls.joins[0]?.request.maxRows).toBeLessThanOrEqual(LIST_ROWS);
  });

  it('reads no more when the answers are in: the sense of each relationship came with the joins', async () => {
    const made = await first();

    expect(counts(made)).toEqual({
      info: 1,
      neighbourhood: 0,
      changes: 0,
      coverage: 0,
      history: 0,
      actionRuns: 0,
      find: 0,
      statement: 0,
      joins: 1,
      carriers: 0,
      catalog: 1,
    });
  });

  it('is not the first open with a resource centred or a time chosen: none of it is read', async () => {
    for (const params of [paramsOf(REQUEST), { ...MAP, at: '1764931338000000' }]) {
      const made = await opened({ params });

      expect(made.model.getSnapshot().schema.shown).toBe(false);
      expect(made.host.calls.catalog).toHaveLength(0);
      expect(made.host.calls.joins).toHaveLength(0);
    }
  });

  it('draws each line in the sense the answer says, and with no head a pair whose rows do not say, as at least so many when the count of a row is not exact', async () => {
    const made = await first(
      {},
      joinsAnswer([...ROWS, ['uses', 'widgets', 'gadgets', null, 1, false]]),
    );
    const [owns, runs, uses] = mapOf(made).edges;

    expect([owns?.from, owns?.to, owns?.directed]).toEqual(['widgets', 'sprockets', undefined]);
    // Stored from the kind that holds the relationship, which is the one it is on the other end of: it is drawn from the kind it names.
    expect([runs?.from, runs?.to, runs?.directed]).toEqual(['gadgets', 'sprockets', undefined]);
    expect([uses?.from, uses?.to, uses?.directed, uses?.label]).toEqual([
      'widgets',
      'gadgets',
      false,
      'uses 1+',
    ]);
  });

  it('says that the history stopped looking before it knew the sense of some of them with the mark of what was partly observed, and reads no more for it', async () => {
    const made = await first(
      {},
      joinsAnswer([['owns', 'widgets', 'sprockets', null, 9, false]], {
        meta: { truncated: ['scan'] },
      }),
    );

    expect(mapOf(made).sensesCut).toBe(true);
    expect(mapOf(made).partial).toBe(false);
    expect(mapOf(made).edges[0]?.directed).toBe(false);
    expect(counts(made).joins).toBe(1);
  });
});

describe('what the first open reads again', () => {
  it('reads nothing while it rests, and the catalog and the joins again when the host says the history changed: the map follows the counts', async () => {
    const made = await first();
    const before = counts(made);

    made.advance(60 * 60_000);
    await settle();
    expect(counts(made)).toEqual(before);

    made.signal({ data: true });
    expect(counts(made)).toEqual({ ...before, catalog: 2, joins: 2 });
    made.host.calls.catalog[1]?.resolve(
      catalogOf({
        types: [
          { name: 'widgets', count: 40 },
          { name: 'sprockets', count: 3 },
        ],
      }),
    );
    made.host.calls.joins[1]?.resolve(
      joinsAnswer([...ROWS, ['uses', 'widgets', 'gadgets', false, 4]]),
    );
    await settle();

    expect(mapOf(made).byToken.get('widgets')?.count).toBe(40);
    expect(mapOf(made).edges).toHaveLength(3);
    expect(counts(made)).toEqual({ ...before, catalog: 2, joins: 2 });
  });

  it('follows the connection it adopts when its route names none, so that the map is read again for a signal as it is when the route names one', async () => {
    const made = await first({ params: {} });

    expect(made.model.getSnapshot().request.connection).toBe(CONNECTION);
    expect(
      made.bindings.held('changes'),
      'the host is told that this window reads the connection',
    ).toHaveLength(1);
    const before = counts(made);

    made.signal({ data: true });

    expect(counts(made)).toEqual({ ...before, catalog: 2, joins: 2 });
  });

  it('reads the catalog, the joins and the list of the kind chosen, once each for a signal, and nothing of a graph: what the card counts follows what the history holds', async () => {
    const made = await first();
    made.model.setFinderType('widgets');
    made.host.calls.find[0]?.resolve(
      matches([
        match('widgets', 'w1', [['region', 'checkout']]),
        match('widgets', 'w2', [['region', 'checkout']]),
      ]),
    );
    await settle();
    const before = counts(made);

    made.signal({ data: true });

    expect(counts(made)).toEqual({
      ...before,
      catalog: before.catalog + 1,
      joins: before.joins + 1,
      carriers: before.carriers + 1,
      find: before.find + 1,
    });
    made.host.calls.catalog[1]?.resolve(
      catalogOf({
        types: [
          { name: 'widgets', count: 11 },
          { name: 'sprockets', count: 3 },
        ],
      }),
    );
    made.host.calls.find[1]?.resolve(
      matches([
        match('widgets', 'w1', [['region', 'checkout']]),
        match('widgets', 'w2', [['region', 'checkout']], 'removed', { at: '1764931338000000' }),
      ]),
    );
    await settle();
    expect(mapOf(made).byToken.get('widgets')?.count).toBe(11);
    const { results } = made.model.getSnapshot().finder;
    expect(
      results.kind === 'ready' ? results.found.map((found) => found.removed !== undefined) : [],
    ).toEqual([false, true]);

    made.advance(5 * 60_000);
    expect(counts(made), 'and nothing, however long it is quiet').toEqual({
      ...before,
      catalog: before.catalog + 1,
      joins: before.joins + 1,
      carriers: before.carriers + 1,
      find: before.find + 1,
    });
    expect(made.timers.pending()).toBe(0);
  });

  it('draws the kinds with no line, and says the joins were not read, when the statement fails', async () => {
    const made = await opened({ params: MAP });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    made.host.calls.joins[0]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().schema.joins).toBe('failed');
    expect(mapOf(made).edges).toEqual([]);
  });

  it('says the joins were not read, and not that there are none, when the answer lacks the columns of the statement', async () => {
    const made = await opened({ params: MAP });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    made.host.calls.joins[0]?.resolve(
      answerRows(
        [
          ['type', 'string'],
          ['src_kind', 'string'],
          ['dst_kind', 'string'],
          ['count', 'integer'],
        ],
        [[{ string: 'owns' }, { string: 'widgets' }, { string: 'sprockets' }, { int: 3 }]],
      ),
    );
    await settle();

    expect(made.model.getSnapshot().schema.joins).toBe('failed');
  });
});

describe('choosing a kind on the map', () => {
  it('reads the label keys of the kinds and lists the resources of the kind 50 to a page only once a kind is chosen, and choosing one of them centres Explore', async () => {
    const made = await first();
    expect(made.host.calls.carriers).toHaveLength(0);
    expect(made.host.calls.find).toHaveLength(0);

    made.model.setFinderType('widgets');
    expect(made.model.getSnapshot().schema.selected).toBe('widgets');
    expect(made.host.calls.carriers).toHaveLength(1);
    expect(made.host.calls.carriers[0]?.request).toMatchObject({ text: CARRIERS_STATEMENT });
    expect(made.host.calls.find).toHaveLength(1);
    expect(made.host.calls.find[0]?.request).toMatchObject({
      type: 'widgets',
      prefix: '',
      limit: FIND_PAGE,
    });

    made.host.calls.find[0]?.resolve(matches([match('widgets', 'w1', [['region', 'checkout']])]));
    await settle();
    const found = address('widgets', 'w1', [['region', 'checkout']]);
    made.model.openFound({
      address: found,
      addressKey: keyOf(found),
      state: 'live',
      removed: undefined,
    });

    expect(made.routes.at(-1)).toMatchObject({ how: 'push', params: { resource: keyOf(found) } });
  });

  it('forgets the kind when the choice is taken back', async () => {
    const made = await first();
    made.model.setFinderType('widgets');
    made.model.setFinderType(undefined);

    expect(made.model.getSnapshot().schema.selected).toBeUndefined();
  });
});
