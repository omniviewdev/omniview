import { describe, expect, it, vi } from 'vitest';
import { LIVE_STATE } from '../../testing/graphDouble';
import { ownState } from '../../../packages/omniviewdev-runtime/src/viewdata/state';
import { paramsOf } from '../route';
import {
  address,
  changePage,
  changes,
  keyOf,
  match,
  matches,
  neighbourhood,
  node,
  edge,
  edgeChange,
  nodeChange,
  opened,
  REQUEST,
  settle,
  version,
  versions,
  type World,
} from '../testing';
import { PENDING_DELAY_MS } from '@omniviewdev/kit';
import { UPDATING_LEAST_MS } from './model';
import { deltaOf } from '../../testing/graphDouble';

// A graph that shows now is the answer of one binding of the host's graph arm: the host reads once for a change and tells only an answer that differs, and the page takes each value as the graph. It reads no changes feed for it and applies nothing.

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const READ = neighbourhood(
  [
    node('widgets', 'w1', 0, 'live', CHECKOUT),
    node('sprockets', 's1', 1),
    node('sprockets', 's2', 1),
  ],
  [edge(0, 1), edge(0, 2)],
);
const BIGGER = neighbourhood(
  [...READ.nodes, node('sprockets', 's3', 1)],
  [...READ.edges, edge(0, 3)],
);
const S1 = keyOf(address('sprockets', 's1'));
const TEN_MINUTES = 10 * 60 * 1000;

/** The reads of the neighbourhood that the page makes itself. */
const direct = (made: World): number =>
  made.host.calls.neighbourhood.length - made.bindings.reads();
/** The feeds of the changes around a resource that the page holds. */
const around = (made: World) =>
  made.bindings.held('changes').filter(({ request }) => 'target' in request);

/** A page that shows now, drawn: the host's read for its binding is answered. */
async function live(
  options: Parameters<typeof opened>[0] = {},
  read = READ,
): Promise<World & { readonly detach: () => void }> {
  const made = await opened(options);
  await settle();
  made.host.calls.neighbourhood.at(-1)?.resolve(read);
  await settle();
  return made;
}

/** A change commits: the host reads for the binding and answers `read`. */
async function commit(made: World, read = READ): Promise<void> {
  made.bindings.more(
    deltaOf({
      nodes: [nodeChange('modified', '2000000000', 'sprockets', 's1')],
      edges: [edgeChange('added', '2000000000', ['widgets', 'w1', CHECKOUT], ['sprockets', 's3'])],
    }),
  );
  made.host.calls.neighbourhood.at(-1)?.resolve(read);
  await settle();
}

describe('a graph that shows now is the host\u2019s own answer', () => {
  it('binds the neighbourhood, and reads it itself not once and no changes around it', async () => {
    const made = await live();

    expect(made.bindings.held('neighbourhood')).toHaveLength(1);
    expect(around(made)).toEqual([]);
    expect(direct(made)).toBe(0);
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);
  });

  it('makes no update and no read of its own for ten commits that do not change the answer', async () => {
    const made = await live();
    const scene = made.model.getSnapshot().scene;
    const changes = made.host.calls.changes.length;
    const reads = made.bindings.reads();
    const updated = vi.fn();
    const stop = made.model.subscribe(updated);

    for (let turn = 0; turn < 10; turn += 1) {
      made.host.calls.changes.length = changes;
      await commit(made);
    }

    stop();
    expect(made.bindings.reads() - reads, 'one host read for each').toBe(10);
    expect(direct(made)).toBe(0);
    expect(made.model.getSnapshot().scene).toBe(scene);
    expect(updated).not.toHaveBeenCalled();
  });

  it('replaces the graph for a commit that changes it, with one host read, and keeps the selection and every survivor', async () => {
    const made = await live();
    made.model.select({ kind: 'node', id: S1 });
    const before = made.model.getSnapshot().scene?.nodes.map(({ id }) => id) ?? [];
    const reads = made.bindings.reads();

    await commit(made, BIGGER);

    expect(made.bindings.reads() - reads).toBe(1);
    expect(direct(made)).toBe(0);
    expect(
      made.model
        .getSnapshot()
        .scene?.nodes.map(({ id }) => id)
        .slice(0, before.length),
    ).toEqual(before);
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(4);
    expect(made.model.getSnapshot().selection).toEqual({ kind: 'node', id: S1 });
  });

  it('asks for every link when the person chose all, and takes what a reset reads', async () => {
    const made = await live();
    made.model.setLinks('all');
    await settle();
    made.host.calls.neighbourhood.at(-1)?.resolve(READ);
    await settle();
    expect(made.bindings.held('neighbourhood')[0]?.request).toMatchObject({ links: 'all' });

    made.bindings.reset();
    made.host.calls.neighbourhood.at(-1)?.resolve(BIGGER);
    await settle();

    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(4);
    expect(direct(made)).toBe(0);
  });

  it('draws nothing of a graph the host withholds, and draws it again when a change finds it readable', async () => {
    const made = await live();

    made.bindings.status(
      'neighbourhood',
      ownState('denied', LIVE_STATE, {
        code: 'FORBIDDEN',
        class: 'denied',
        message: 'Access to this data was refused.',
      }),
    );
    await settle();

    expect(made.model.getSnapshot().graph).toMatchObject({
      kind: 'failed',
      problem: { kind: 'forbidden' },
    });
    expect(made.model.getSnapshot().scene).toBeUndefined();
    const reads = made.bindings.reads();

    made.bindings.unsay('neighbourhood');
    made.bindings.more(
      deltaOf({ nodes: [nodeChange('modified', '3000000000', 'sprockets', 's1')] }),
    );
    await settle();
    expect(made.bindings.reads(), 'the view is opened again').toBeGreaterThan(reads);
    made.host.calls.neighbourhood.at(-1)?.resolve(READ);
    await settle();

    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);
    expect(direct(made)).toBe(0);
  });

  it('draws what a read of a far connection now says: a resource that is withheld is gone from the page', async () => {
    const made = await live();

    await commit(
      made,
      neighbourhood(
        READ.nodes.filter((_, at) => at !== 1),
        [edge(0, 1)],
      ),
    );

    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(2);
    await commit(made, READ);
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);
  });

  it('draws all of an answer of 250 resources, and says a smaller one that the host cut', async () => {
    const many = (count: number, cut: ReadonlyArray<'nodes'> = []) =>
      neighbourhood(
        [
          node('widgets', 'w1', 0, 'live', CHECKOUT),
          ...Array.from({ length: count - 1 }, (_, at) => node('sprockets', `s${String(at)}`, 1)),
        ],
        Array.from({ length: count - 1 }, (_, at) => edge(0, at + 1)),
        {},
        cut,
      );
    const made = await live({}, many(250));
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(250);

    await commit(made, many(125, ['nodes']));

    expect(made.model.getSnapshot().graph).toMatchObject({
      kind: 'ready',
      data: { read: { truncation: { truncated: true, causes: ['nodes'] } } },
    });
  });

  it('reads nothing as time passes', async () => {
    const made = await live();
    const reads = made.host.calls.neighbourhood.length;

    made.advance(TEN_MINUTES);
    await settle();

    expect(made.host.calls.neighbourhood).toHaveLength(reads);
    expect(made.timers.pending()).toBe(0);
  });

  it('reads the axis again for an answer that changed, and not for a commit that left it as it was', async () => {
    const made = await live();
    made.host.calls.changes.at(-1)?.resolve(changes([]));
    await settle();
    const reads = made.host.calls.changes.length;

    await commit(made);
    expect(made.host.calls.changes).toHaveLength(reads);

    await commit(made, BIGGER);
    expect(made.host.calls.changes.length).toBeGreaterThan(reads);
  });
});

describe('what the page shows beside a graph that shows now', () => {
  it('follows the history of the resource the inspector is on, and reads its versions when that changes and not otherwise', async () => {
    const made = await live();
    made.model.select({ kind: 'node', id: S1 });
    await settle();
    made.host.calls.history.at(-1)?.resolve(versions([version('1000000000')]));
    await settle();
    expect(made.bindings.held('history')).toMatchObject([
      { request: { target: { reference: { address: { id: 's1' } } }, limit: 1 } },
    ]);
    made.bindings.say('history', { first: versions([version('1000000000')]), deltas: [] });
    await settle();
    const reads = made.host.calls.history.length;

    await commit(made);
    expect(made.host.calls.history).toHaveLength(reads);

    made.bindings.say('history', {
      first: versions([version('1000000000')]),
      deltas: [deltaOf({ nodes: [nodeChange('modified', '2000000000', 'sprockets', 's1')] })],
    });
    await settle();
    expect(made.host.calls.history).toHaveLength(reads + 1);

    made.model.select(undefined);
    await settle();
    expect(made.bindings.held('history').map(({ request }) => request)).not.toContainEqual(
      expect.objectContaining({
        target: expect.objectContaining({
          reference: expect.objectContaining({ address: expect.objectContaining({ id: 's1' }) }),
        }),
      }),
    );
  });

  it('asks the finder\u2019s search again when the finder is opened', async () => {
    const made = await live();
    made.model.setFinderType('widgets');
    made.host.calls.find[0]?.resolve(matches([match('widgets', 'w-1', CHECKOUT)]));
    await settle();
    await commit(made);
    expect(made.host.calls.find).toHaveLength(1);

    made.model.openFinder();
    await settle();

    expect(made.host.calls.find).toHaveLength(2);
  });
});

describe('a graph the host denies', () => {
  const DENIED = ownState('denied', LIVE_STATE);

  it.each([
    [
      'for the next change',
      (made: World) => {
        made.bindings.more(
          deltaOf({ nodes: [nodeChange('modified', '2000000000', 'sprockets', 's1')] }),
        );
      },
    ],
    [
      'when the host records something else',
      (made: World) => {
        made.signal({ recording: true });
      },
    ],
  ])('is bound again, which the denied binding is not, %s', async (_, happens) => {
    const made = await live();
    made.bindings.status('neighbourhood', DENIED);
    await settle();
    expect(made.model.getSnapshot().scene, 'nothing is drawn of what was denied').toBeUndefined();
    const reads = made.bindings.reads();

    happens(made);
    await settle();
    expect(made.bindings.reads(), 'the host reads for a new binding').toBeGreaterThan(reads);
    made.host.calls.neighbourhood.at(-1)?.resolve(READ);
    await settle();

    expect(made.model.getSnapshot().graph.kind).toBe('ready');
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);
  });
});

/** The authority lookups of a plugin, one after another: each answers a new authority, fails, or answers for another plugin. */
function lookups(...answers: ReadonlyArray<'fails' | 'other'>) {
  let issued = 0;
  // oxlint-disable-next-line typescript/promise-function-async -- the runtime's call answers a promise with a `cancel` of its own, which an async function would wrap away
  return vi.fn(() => {
    const answer = answers[issued];
    issued += 1;
    const call =
      answer === 'fails'
        ? Promise.reject(new Error('The plugin did not answer.'))
        : Promise.resolve({
            target: {
              authority: `now-${String(issued)}`,
              ...(answer === 'other' ? { provider: 'another' } : {}),
            },
          });
    return Object.assign(call, { cancel: () => undefined });
  });
}

const boundWith = (authority: string) => ({ target: { reference: { address: { authority } } } });
const PASSED = ownState('failed', LIVE_STATE, {
  code: 'RESET_REQUIRED',
  class: 'retrying',
  message: 'The connection changed.',
});

describe('an address whose authority cannot be had', () => {
  const staleOf = (made: World) => {
    const { graph } = made.model.getSnapshot();
    return graph.kind === 'ready' ? graph.stale : undefined;
  };

  async function change(made: World): Promise<void> {
    made.bindings.more(
      deltaOf({ nodes: [nodeChange('modified', '2000000000', 'sprockets', 's1')] }),
    );
    await settle();
    made.host.calls.neighbourhood.at(-1)?.resolve(BIGGER);
    await settle();
  }

  it.each([
    ['could not be looked up', 'fails' as const],
    ['was another plugin\u2019s', 'other' as const],
  ])(
    'follows the connection when the first %s, and asks again for its next change',
    async (_, answer) => {
      const authority = lookups(answer);
      const made = await opened({ authority, params: paramsOf(REQUEST) });
      await settle();
      expect(made.model.getSnapshot().graph.kind).toBe('failed');
      expect(made.bindings.held('neighbourhood')).toEqual([]);
      expect(made.bindings.held('changes')).toHaveLength(1);
      expect(authority).toHaveBeenCalledTimes(1);

      await change(made);

      expect(authority).toHaveBeenCalledTimes(2);
      expect(made.bindings.held('neighbourhood')[0]?.request).toMatchObject(boundWith('now-2'));
      expect(made.model.getSnapshot().graph.kind).toBe('ready');
      expect(made.bindings.held('changes'), 'the graph is followed by its own binding').toEqual([]);
    },
  );

  it('marks the drawn graph out of date when the lookup after a reset fails, and recovers at the next change', async () => {
    const authority = lookups();
    const made = await live({ authority, params: paramsOf(REQUEST) });
    authority.mockImplementationOnce(lookups('fails'));

    made.bindings.status('neighbourhood', PASSED);
    await settle();
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);
    expect(staleOf(made)).toBeDefined();
    expect(made.bindings.held('changes')).toHaveLength(1);

    await change(made);

    expect(made.bindings.held('neighbourhood')).toHaveLength(1);
    expect(staleOf(made)).toBeUndefined();
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(4);
  });

  it('does not ask on and on when the new authority is refused too: it waits for the next change', async () => {
    const authority = lookups();
    const made = await live({ authority, params: paramsOf(REQUEST) });
    made.bindings.status('neighbourhood', PASSED);
    await settle();
    made.bindings.status('neighbourhood', PASSED);
    await settle();
    expect(authority).toHaveBeenCalledTimes(2);
    expect(staleOf(made)).toBeDefined();
    expect(made.bindings.held('neighbourhood')).toEqual([]);

    await change(made);

    expect(authority).toHaveBeenCalledTimes(3);
    expect(made.bindings.held('neighbourhood')[0]?.request).toMatchObject(boundWith('now-3'));
    expect(staleOf(made)).toBeUndefined();
  });

  it('asks for the authority anew when the person tries again after two resets', async () => {
    const authority = lookups();
    const made = await live({ authority, params: paramsOf(REQUEST) });
    made.bindings.status('neighbourhood', PASSED);
    await settle();
    made.bindings.status('neighbourhood', PASSED);
    await settle();

    made.model.retry('graph');
    await settle();

    expect(made.bindings.held('neighbourhood')[0]?.request).toMatchObject(boundWith('now-3'));
  });
});

describe('the mark that a comparison with now is being read again', () => {
  async function compared(): Promise<World> {
    // An hour before the clock of the tests, in the route's microseconds.
    return opened({ params: { ...paramsOf(REQUEST), at: '1699996400000000', compare: 'live' } });
  }

  /** Answers the reads of both times that are waiting. */
  async function answer(made: World, read = READ): Promise<void> {
    for (const call of made.host.calls.neighbourhood) {
      call.resolve(read);
    }

    await settle();
    for (const call of made.host.calls.changes) {
      call.resolve(changePage());
    }

    await settle();
  }

  async function changed(made: World): Promise<void> {
    made.bindings.more(
      deltaOf({ nodes: [nodeChange('added', '1700000001000000', 'sprockets', 's3')] }),
    );
    await settle();
  }

  it('is not drawn during the first read, however long that lasts', async () => {
    const made = await compared();
    made.advance(TEN_MINUTES);

    expect(made.model.getSnapshot().updating).toBe(false);
  });

  it('is never drawn, and leaves no timer, for a read again that ends before it has lasted long enough', async () => {
    const made = await compared();
    await answer(made);
    const waiting = made.timers.pending();
    const said: boolean[] = [];
    made.model.subscribe(() => said.push(made.model.getSnapshot().updating));

    await changed(made);
    made.advance(PENDING_DELAY_MS - 1);
    await answer(made, BIGGER);

    expect(said).not.toContain(true);
    expect(made.timers.pending()).toBe(waiting);
  });

  it('is drawn once the read has lasted long enough, stays its least time, and goes once', async () => {
    const made = await compared();
    await answer(made);
    await changed(made);
    made.advance(PENDING_DELAY_MS);
    expect(made.model.getSnapshot().updating).toBe(true);
    await answer(made, BIGGER);
    const said: boolean[] = [true];
    made.model.subscribe(() => {
      const { updating } = made.model.getSnapshot();
      if (said.at(-1) !== updating) {
        said.push(updating);
      }
    });

    made.advance(UPDATING_LEAST_MS - 1);
    expect(made.model.getSnapshot().updating).toBe(true);
    made.advance(TEN_MINUTES);

    expect(said).toEqual([true, false]);
  });

  it('stays on through a second read again that starts while it is drawn', async () => {
    const made = await compared();
    await answer(made);
    await changed(made);
    made.advance(PENDING_DELAY_MS);
    await answer(made, BIGGER);

    await changed(made);
    made.advance(UPDATING_LEAST_MS * 2);
    expect(made.model.getSnapshot().updating).toBe(true);
    await answer(made, READ);
    made.advance(UPDATING_LEAST_MS);

    expect(made.model.getSnapshot().updating).toBe(false);
  });
});

describe('what recovers a graph that shows now', () => {
  it('counts a change that the newly bound connection feed already holds when it first answers', async () => {
    const made = await live();
    made.bindings.feed(changePage([nodeChange('modified', '2000000000', 'sprockets', 's1')]), []);
    const reads = made.bindings.reads();

    made.bindings.status('neighbourhood', ownState('denied', LIVE_STATE));
    await settle();

    expect(made.bindings.reads(), 'the graph is bound again').toBeGreaterThan(reads);
  });

  it('asks again for the authority of the inspected resource\u2019s kind when the graph gives a new answer', async () => {
    let issued = 0;
    // oxlint-disable-next-line typescript/promise-function-async -- the runtime's call answers a promise with a `cancel` of its own, which an async function would wrap away
    const authority = vi.fn(() => {
      issued += 1;
      const call =
        issued === 2
          ? Promise.reject(new Error('The plugin did not answer.'))
          : Promise.resolve({ target: { authority: `now-${String(issued)}` } });
      return Object.assign(call, { cancel: () => undefined });
    });
    const made = await live({ authority, params: paramsOf(REQUEST) });
    made.model.select({ kind: 'node', id: S1 });
    await settle();
    expect(made.bindings.held('history')).toEqual([]);

    await commit(made, BIGGER);

    expect(made.bindings.held('history')).toHaveLength(1);
  });
});

describe('an address whose authority has passed', () => {
  it('is bound with the authority that is current, and resolved once more when the host says it passed', async () => {
    let issued = 0;
    // oxlint-disable-next-line typescript/promise-function-async -- the runtime's call answers a promise with a `cancel` of its own, which an async function would wrap away
    const authority = vi.fn(() =>
      Object.assign(Promise.resolve({ target: { authority: `now-${String(++issued)}` } }), {
        cancel: () => undefined,
      }),
    );
    const made = await live({ authority, params: paramsOf(REQUEST) });
    expect(made.bindings.held('neighbourhood')[0]?.request).toMatchObject({
      target: { reference: { address: { authority: 'now-1' } } },
    });

    made.bindings.status(
      'neighbourhood',
      ownState('failed', LIVE_STATE, {
        code: 'RESET_REQUIRED',
        class: 'retrying',
        message: 'The connection changed.',
      }),
    );
    await settle();

    expect(made.bindings.held('neighbourhood')[0]?.request).toMatchObject({
      target: { reference: { address: { authority: 'now-2' } } },
    });
    expect(authority).toHaveBeenCalledTimes(2);
  });
});
