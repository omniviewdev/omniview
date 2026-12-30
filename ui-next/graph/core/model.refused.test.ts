import { describe, expect, it } from 'vitest';
import {
  address,
  catalogOf,
  changePage,
  changes,
  coverageResult,
  drawn,
  edge,
  info,
  keyOf,
  match,
  matches,
  neighbourhood,
  node,
  nodeChange,
  opened,
  PLUGIN,
  recording,
  refuse,
  settle,
  version,
  versions,
  world,
  type World,
} from '../testing';

// What the page does with a read that the host refused or that failed: it asks again for the next signal the host raises, and does not draw as a failure a refusal that only says the host has the history closed for now. The host here answers when the test says; its
// signal and the clock are the test's.

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = address('widgets', 'w1', CHECKOUT);
const S1 = { kind: 'node', id: keyOf(address('sprockets', 's1')) } as const;
const READ = neighbourhood(
  [
    node('widgets', 'w1', 0, 'live', CHECKOUT),
    node('sprockets', 's1', 1),
    node('sprockets', 's2', 1, 'removed'),
  ],
  [edge(0, 1), edge(0, 2)],
);
/** What the host's signal names when it is about the connection the page shows, and ten minutes in milliseconds. */
const TEN_MINUTES = 10 * 60 * 1000;

const BOOM = new Error('boom');
const NOT_FOUND = {
  type: 'omniview:resource/not-found',
  title: 'Not found',
  status: 404,
  detail: 'No history is recorded for this connection.',
};
const UNAVAILABLE = {
  type: 'omniview:connection/failed',
  title: 'Unavailable',
  status: 503,
  detail: 'The history of this kind is not being read just now.',
};
const RESET = {
  type: 'omniview:resource/reset-required',
  title: 'Reset required',
  status: 409,
  detail: 'The connection changed.',
};
const FORBIDDEN = {
  type: 'omniview:resource/forbidden',
  title: 'Forbidden',
  status: 403,
  detail: 'The host refuses it.',
};

const HISTORY = { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), view: 'history' };
const QUERY = { plugin: PLUGIN, connection: 'north', view: 'query' };

/** The host says the history changed (what is drawn is read again), or what it records of the connection changed (the access is asked again). */
const tells = (
  made: World,
  flags: { readonly data?: boolean; readonly recording?: boolean } = { data: true },
): void => {
  made.signal(flags);
};

/** What a host that is listing a kind says of the connection: the kind of the resource the page shows is starting. */
const listing = () =>
  info({
    recording: recording({
      environment: true,
      types: [
        { type: 'widgets', state: 'starting', partial: false },
        { type: 'sprockets', state: 'recording', partial: false },
      ],
    }),
  });

/** What the host says once every kind records. */
const everything = () =>
  info({
    recording: recording({
      environment: true,
      types: [
        { type: 'widgets', state: 'recording', partial: false },
        { type: 'sprockets', state: 'recording', partial: false },
      ],
    }),
  });

/** A change of the connection that moves the graph that shows now: the host reads for its binding and finds another answer, which is what a signal is to the parts beside it. */
const moves = async (
  made: World,
  next = neighbourhood(
    [
      node('widgets', 'w1', 0, 'live', CHECKOUT),
      node('sprockets', 's1', 1),
      node('sprockets', 's9', 1),
    ],
    [edge(0, 1), edge(0, 2)],
  ),
): Promise<void> => {
  if (made.model.getSnapshot().graph.kind !== 'ready') {
    made.host.calls.neighbourhood.at(-1)?.resolve(READ);
    await settle();
  }

  tells(made);
  made.host.calls.neighbourhood.at(-1)?.resolve(next);
  await settle();
};

/** A graph of a time in the past, which the page reads itself. */
const PAST = {
  plugin: PLUGIN,
  connection: 'north',
  resource: keyOf(CENTRE),
  at: '1699990000000000',
};

/** The host says a person chose to clear the history, which it does not read while it deletes it. */
const clearing = (cleared = '1772366400000000') =>
  info({ recording: recording({ environment: false, clearing: true, cleared }) });

describe('a read that failed', () => {
  it('is asked again for the next signal the host raises, for each part of the page, and not before, and never by the clock', async () => {
    // The graph.
    const graph = await opened();
    graph.host.calls.neighbourhood[0]?.reject(BOOM);
    await settle();
    expect(graph.model.getSnapshot().graph.kind).toBe('failed');
    graph.advance(TEN_MINUTES);
    expect(graph.host.calls.neighbourhood, 'nothing asks by the clock').toHaveLength(1);
    tells(graph);
    expect(graph.host.calls.neighbourhood, 'the host reads again for its binding').toHaveLength(2);
    graph.host.calls.neighbourhood[1]?.resolve(READ);
    await settle();
    expect(graph.model.getSnapshot().graph.kind).toBe('ready');

    // The bands of the axis, and its changes.
    const axis = await opened();
    axis.host.calls.neighbourhood[0]?.resolve(READ);
    await settle();
    axis.host.calls.coverage.at(-1)?.reject(BOOM);
    axis.host.calls.changes[0]?.reject(BOOM);
    await settle();
    expect(axis.model.getSnapshot().axis).toMatchObject({ coverage: 'failed', changes: 'failed' });
    const [coverages, changed] = [axis.host.calls.coverage.length, axis.host.calls.changes.length];
    await moves(axis);
    expect(axis.host.calls.coverage).toHaveLength(coverages + 1);
    expect(axis.host.calls.changes).toHaveLength(changed + 1);
    axis.host.calls.coverage.at(-1)?.resolve(coverageResult([]));
    axis.host.calls.changes.at(-1)?.resolve(changes(['1000']));
    await settle();
    expect(axis.model.getSnapshot().axis).toMatchObject({ coverage: 'ready', changes: 'ready' });
  });

  it('is asked again for what is said of a resource that is selected, and of when the centre was removed', async () => {
    const selected = await drawn(READ);
    selected.model.select(S1);
    selected.host.calls.history[0]?.reject(BOOM);
    await settle();
    expect(selected.model.getSnapshot().details).toEqual({ kind: 'failed' });
    await moves(selected);
    expect(selected.host.calls.history).toHaveLength(2);
    selected.host.calls.history[1]?.resolve(versions([version('1000')]));
    await settle();
    expect(selected.model.getSnapshot().details).toMatchObject({ kind: 'ready' });

    const gone = await drawn(
      neighbourhood(
        [node('widgets', 'w1', 0, 'removed', CHECKOUT), node('sprockets', 's1', 1)],
        [edge(0, 1)],
      ),
    );
    gone.host.calls.history[0]?.reject(BOOM);
    await settle();
    expect(gone.model.getSnapshot().centreGone).toEqual({ kind: 'failed' });
    await moves(
      gone,
      neighbourhood(
        [node('widgets', 'w1', 0, 'removed', CHECKOUT), node('sprockets', 's9', 1)],
        [edge(0, 1)],
      ),
    );
    expect(gone.host.calls.history).toHaveLength(2);
    expect(gone.model.getSnapshot().centreGone).toEqual({ kind: 'loading' });
  });

  it('is asked again for a comparison, and for the two versions of what changed in it', async () => {
    const A = '1699990000000000';
    const route = {
      plugin: PLUGIN,
      connection: 'north',
      resource: keyOf(CENTRE),
      at: A,
      compare: 'live',
    };
    const made = await opened({ params: route });
    made.host.calls.neighbourhood[0]?.reject(BOOM);
    await settle();
    expect(made.model.getSnapshot().compare.view.kind).toBe('failed');
    tells(made);
    expect(made.host.calls.neighbourhood, 'both graphs are read again').toHaveLength(4);
    const then = neighbourhood(
      [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
      [edge(0, 1)],
    );
    made.host.calls.neighbourhood[2]?.resolve(then);
    made.host.calls.neighbourhood[3]?.resolve(then);
    made.host.calls.changes
      .at(-1)
      ?.resolve(
        changePage([nodeChange('modified', '1699995000000000', 'widgets', 'w1', '', CHECKOUT)]),
      );
    await settle();
    expect(made.model.getSnapshot().compare.view.kind).toBe('ready');

    made.model.select({ kind: 'node', id: keyOf(CENTRE) });
    made.host.calls.history.at(-1)?.reject(BOOM);
    await settle();
    expect(made.model.getSnapshot().compare.detail.kind).toBe('failed');
    const before = made.host.calls.history.length;
    tells(made);
    expect(made.host.calls.history).toHaveLength(before + 2);
    expect(made.model.getSnapshot().compare.detail.kind).toBe('loading');
  });

  it('is asked again for the first page of the finder, and for a next page that failed, which keeps the pages that were read', async () => {
    const first = await opened();
    first.model.setFinderType('widgets');
    first.host.calls.find[0]?.reject(BOOM);
    await settle();
    expect(first.model.getSnapshot().finder.results.kind).toBe('failed');
    await moves(first);
    expect(first.host.calls.find).toHaveLength(2);
    expect(first.host.calls.find[1]?.request.cursor).toBe('');
    first.host.calls.find[1]?.resolve(matches([match('widgets', 'a', CHECKOUT)]));
    await settle();
    expect(first.model.getSnapshot().finder.results.kind).toBe('ready');

    const next = await opened();
    next.model.setFinderType('widgets');
    next.host.calls.find[0]?.resolve(matches([match('widgets', 'a', CHECKOUT)], 'c1'));
    await settle();
    next.model.findMore();
    next.host.calls.find[1]?.reject(BOOM);
    await settle();
    expect(next.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      more: { kind: 'failed' },
    });
    await moves(next);
    expect(next.host.calls.find).toHaveLength(3);
    expect(next.host.calls.find[2]?.request.cursor).toBe('c1');
    expect(next.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      more: { kind: 'reading' },
      found: [{ address: { id: 'a' } }],
    });
  });

  it('is asked again for the versions of the History view and for a next page of them, and for the gaps among them', async () => {
    const list = await opened({ params: HISTORY });
    list.host.calls.history[0]?.reject(BOOM);
    list.host.calls.coverage[0]?.reject(BOOM);
    await settle();
    expect(list.model.getSnapshot().history).toMatchObject({
      versions: { kind: 'failed' },
      gaps: { kind: 'failed' },
    });
    tells(list);
    expect(list.host.calls.history).toHaveLength(2);
    expect(list.host.calls.coverage).toHaveLength(2);

    const pages = await opened({ params: HISTORY });
    pages.host.calls.history[0]?.resolve({ ...versions([version('2000')]), next: 'page-2' });
    await settle();
    pages.model.loadMoreVersions();
    pages.host.calls.history[1]?.reject(BOOM);
    await settle();
    expect(pages.model.getSnapshot().history.versions).toMatchObject({
      kind: 'ready',
      more: { kind: 'failed' },
    });
    tells(pages);
    expect(pages.host.calls.history).toHaveLength(3);
    expect(pages.host.calls.history[2]?.request.cursor, 'the page that failed, not the first').toBe(
      'page-2',
    );
    expect(pages.model.getSnapshot().history.versions).toMatchObject({
      kind: 'ready',
      more: { kind: 'reading' },
      versions: [{ from: '2000' }],
    });
  });

  it('is asked again for what the Query view holds, and for the names of the kinds', async () => {
    const inQuery = await opened({ params: QUERY });
    inQuery.host.calls.catalog[0]?.reject(BOOM);
    await settle();
    expect(inQuery.model.getSnapshot().query.catalog.kind).toBe('failed');
    tells(inQuery);
    expect(inQuery.host.calls.catalog).toHaveLength(2);
    inQuery.host.calls.catalog[1]?.resolve(catalogOf());
    await settle();
    expect(inQuery.model.getSnapshot().query.catalog.kind).toBe('ready');

    const names = await opened();
    names.kinds.calls[0]?.reject(BOOM);
    await settle();
    expect(names.kinds.calls).toHaveLength(1);
    await moves(names);
    expect(names.kinds.calls).toHaveLength(2);
  });

  it('is asked again for what the host records of the connection, for a data signal as for a recording one', async () => {
    const made = world();
    made.attach();
    made.host.calls.info[0]?.reject(BOOM);
    await settle();
    expect(made.model.getSnapshot().access.kind).toBe('failed');
    made.advance(TEN_MINUTES);
    expect(made.host.calls.info, 'nothing asks by the clock').toHaveLength(1);

    tells(made);
    expect(made.host.calls.info).toHaveLength(2);
    made.host.calls.info[1]?.reject(BOOM);
    await settle();
    tells(made, { recording: true });
    expect(made.host.calls.info).toHaveLength(3);
    made.host.calls.info[2]?.resolve(info());
    await settle();
    expect(made.model.getSnapshot().access.kind).toBe('ready');
    expect(made.host.calls.neighbourhood).toHaveLength(1);
  });

  it('is asked again after what the host records is answered, when the signal says that changed too, not with what it said before', async () => {
    const made = await opened({ params: PAST });
    made.host.calls.neighbourhood[0]?.reject(BOOM);
    await settle();

    tells(made, { data: true, recording: true });
    expect(made.host.calls.info).toHaveLength(2);
    expect(
      made.host.calls.neighbourhood,
      'the host is being asked what it records: the read waits for the answer',
    ).toHaveLength(1);
    made.host.calls.info[1]?.resolve(info());
    await settle();
    expect(made.host.calls.neighbourhood).toHaveLength(2);
  });
});

describe('a read that the host refuses because it has the history closed', () => {
  it('is not told as a failure until the host is asked what it records of the connection again, for the three classes a closed history answers with, and for no other', async () => {
    for (const refusal of [NOT_FOUND, UNAVAILABLE, RESET]) {
      const made = await opened({ params: PAST });
      made.host.calls.neighbourhood[0]?.reject(refusal);
      await settle();
      expect(made.host.calls.info, String(refusal.type)).toHaveLength(2);
      expect(
        made.model.getSnapshot().graph.kind,
        'nothing is drawn of it while the host is asked',
      ).toBe('loading');

      made.host.calls.info[1]?.resolve(info());
      await settle();
      expect(
        made.model.getSnapshot().graph.kind,
        'the host says what it said: the refusal is the read’s own',
      ).toMatch(/^(failed|absent)$/u);
    }

    for (const failure of [
      BOOM,
      FORBIDDEN,
      {
        type: 'omniview:internal',
        title: 'Timed out',
        status: 504,
        detail: 'The read took longer than 5 s.',
      },
    ]) {
      const made = await opened({ params: PAST });
      made.host.calls.neighbourhood[0]?.reject(failure);
      await settle();
      expect(made.host.calls.info, 'the host is not asked').toHaveLength(1);
      expect(made.model.getSnapshot().graph.kind).toBe('failed');
    }
  });

  it('is not told at all when the host says it is clearing the history: nothing is read and nothing fails', async () => {
    const made = await opened({ params: PAST });
    made.host.calls.neighbourhood[0]?.reject(NOT_FOUND);
    await settle();
    made.host.calls.info[1]?.resolve(clearing());
    await settle();

    expect(made.model.getSnapshot().access.kind).toBe('clearing');
    expect(made.model.getSnapshot().graph).toEqual({ kind: 'idle' });
    expect(made.host.calls.neighbourhood).toHaveLength(1);
  });

  it('is not told while the host is asked what it records, and the page is let go of the wait when that cannot be read', async () => {
    const made = await opened({ params: PAST });
    made.host.calls.neighbourhood[0]?.reject(NOT_FOUND);
    await settle();
    made.host.calls.info[1]?.reject(BOOM);
    await settle();

    expect(made.model.getSnapshot().access.kind).toBe('failed');
    expect(made.model.getSnapshot().graph).toEqual({ kind: 'idle' });
  });

  it('is asked once more, and not told, when the host says the kind records now, for a part of the page that was waiting on the kind', async () => {
    const made = await opened({}, listing());
    expect(made.host.calls.changes).toHaveLength(1);
    await refuse(made.host, made.host.calls.changes[0], NOT_FOUND, everything());
    expect(made.host.calls.changes, 'asked once more').toHaveLength(2);
    expect(made.model.getSnapshot().axis.changes).toBe('loading');

    made.host.calls.changes[1]?.resolve(changes(['1000']));
    await settle();
    expect(made.model.getSnapshot().axis.changes).toBe('ready');
  });

  it('waits for a kind the host is listing or trying again, and asks again for the next signal while it is, and when it records', async () => {
    const made = await opened({}, listing());
    await refuse(made.host, made.host.calls.neighbourhood[0], UNAVAILABLE);
    expect(
      made.model.getSnapshot().graph.kind,
      'a refusal for a kind that is being listed is not a failure',
    ).toBe('loading');
    await refuse(made.host, made.host.calls.changes[0], UNAVAILABLE);
    expect(made.model.getSnapshot().axis.changes).toBe('loading');

    tells(made);
    expect(made.host.calls.neighbourhood).toHaveLength(2);
    await refuse(made.host, made.host.calls.neighbourhood[1], UNAVAILABLE);
    expect(made.model.getSnapshot().graph.kind).toBe('loading');

    tells(made, { recording: true });
    made.host.calls.info.at(-1)?.resolve(everything());
    await settle();
    expect(made.host.calls.neighbourhood).toHaveLength(3);
    made.host.calls.neighbourhood[2]?.resolve(READ);
    await settle();
    expect(made.model.getSnapshot().graph.kind).toBe('ready');
  });
});

describe('the finder while the host is not reading the kind', () => {
  it('asks nothing of a kind that is not recording and says what the host does with it, and asks when the kind records, with the name that is typed', async () => {
    for (const state of ['starting', 'interrupted', 'stopped', 'incomplete'] as const) {
      const made = await opened(
        {},
        info({
          recording: recording({
            environment: true,
            types: [
              { type: 'widgets', state, partial: false },
              { type: 'sprockets', state: 'recording', partial: false },
            ],
          }),
        }),
      );
      made.model.setFinderType('widgets');
      made.model.setFinderText('c');
      made.timers.rest();
      expect(made.model.getSnapshot().finder.results, state).toEqual({ kind: 'waiting', state });
      expect(made.host.calls.find, state).toHaveLength(0);
    }

    const made = await opened({}, listing());
    made.model.setFinderType('widgets');
    made.model.setFinderText('c');
    made.timers.rest();
    tells(made, { recording: true });
    made.host.calls.info.at(-1)?.resolve(everything());
    await settle();

    expect(made.host.calls.find.map((call) => call.request.prefix)).toEqual(['c']);
    expect(made.model.getSnapshot().finder.text).toBe('c');
  });
});

describe('a history that is cleared while the page shows it', () => {
  /** A page whose graph is drawn, with a resource selected, a kind chosen in the finder and a name typed: the find for it is in flight. */
  async function finding(): Promise<World> {
    const made = await drawn(READ);
    made.model.select(S1);
    made.model.setFinderType('widgets');
    made.model.setFinderText('c');
    made.timers.rest();
    return made;
  }

  it('draws no failure under the rail, keeps the name that was typed, and lists again by itself once the host says the kind records', async () => {
    const made = await finding();
    expect(made.host.calls.find.map((call) => call.request.prefix)).toEqual(['', 'c']);

    // The host closes the history for the clearing, and the read in flight is refused before the page has asked what the host records.
    tells(made, { recording: true });
    made.host.calls.find[1]?.reject(NOT_FOUND);
    await settle();
    expect(
      made.model.getSnapshot().finder.results.kind,
      'a refusal that can mean a closed history is not drawn',
    ).toBe('loading');

    made.host.calls.info.at(-1)?.resolve(clearing());
    await settle();
    expect(made.model.getSnapshot().access.kind).toBe('clearing');
    expect(made.model.getSnapshot().finder.results.kind).not.toBe('failed');
    expect(made.model.getSnapshot().finder.text, 'what the person typed is theirs').toBe('c');
    expect(made.host.calls.find, 'nothing is asked while the history is cleared').toHaveLength(2);
    expect(
      made.host.calls.info,
      'the answer that says it was cleared is not asked for again at once',
    ).toHaveLength(2);

    // The history is open again and the kind is being listed again: nothing is asked of it, and the rail says what the host says of it.
    tells(made, { recording: true });
    made.host.calls.info.at(-1)?.resolve(
      info({
        recording: recording({
          cleared: '1772366400000000',
          types: [
            { type: 'widgets', state: 'starting', partial: false },
            { type: 'sprockets', state: 'recording', partial: false },
          ],
        }),
      }),
    );
    await settle();
    expect(made.model.getSnapshot().finder.results).toEqual({ kind: 'waiting', state: 'starting' });
    expect(made.host.calls.find).toHaveLength(2);
    expect(made.model.getSnapshot().finder.text).toBe('c');

    // The kind records: the list comes back, for the name that was typed, with no one asking for it.
    tells(made, { recording: true });
    made.host.calls.info
      .at(-1)
      ?.resolve(info({ recording: recording({ cleared: '1772366400000000' }) }));
    await settle();
    expect(made.host.calls.find).toHaveLength(3);
    expect(made.host.calls.find[2]?.request).toMatchObject({ type: 'widgets', prefix: 'c' });
    made.host.calls.find[2]?.resolve(matches([match('widgets', 'checkout-api', CHECKOUT)]));
    await settle();
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [{ address: { id: 'checkout-api' } }],
    });
  });

  /** The history is cleared and opens again; the graph that is read then is `after`. */
  async function reread(after: typeof READ): Promise<World> {
    const made = await drawn(READ);
    made.model.select(S1);
    tells(made, { recording: true });
    made.host.calls.info.at(-1)?.resolve(clearing());
    await settle();
    expect(made.model.getSnapshot().graph, 'nothing of the deleted history is drawn').toEqual({
      kind: 'idle',
    });

    tells(made, { recording: true });
    made.host.calls.info
      .at(-1)
      ?.resolve(info({ recording: recording({ cleared: '1772366400000000' }) }));
    await settle();
    made.host.calls.neighbourhood.at(-1)?.resolve(after);
    await settle();
    return made;
  }

  it('keeps the selection while the graph is read again, and lets it go when the graph that is read has no such resource, as for any graph', async () => {
    const kept = await reread(READ);
    expect(kept.model.getSnapshot().selection).toEqual(S1);
    expect(kept.model.getSnapshot().details, 'what is said of it is read again').toEqual({
      kind: 'loading',
    });

    const dropped = await reread(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]));
    expect(dropped.model.getSnapshot().graph.kind).toBe('ready');
    expect(dropped.model.getSnapshot().selection).toBeUndefined();
  });
});
