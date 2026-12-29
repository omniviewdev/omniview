import type { Cancellable } from '@omniviewdev/runtime/api';
import {
  parseAppError,
  type ActionDescriptor,
  type GraphHostV1,
  type ResourceReference,
} from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it, vi } from 'vitest';
import { createActionStore, type ActionStore } from '../actions/store';
import { ANCHOR, pageGraphsOf, type PageGraphSource } from './graphHost';

// `ctx.graph` names no connection of another plugin to anything: the handle refuses it itself, so that neither the authority's answer nor its time says whether the other plugin, connection or kind exists.

const route = { connection: 'north' };
const reference: ResourceReference = {
  address: { provider: 'acme', authority: 'saved', type: 'widgets', scope: [], id: 'w1' },
};
const own = { pluginID: 'acme', route, reference };
const foreign = { ...own, pluginID: 'other' };
const instant = '1';

const CALLS: ReadonlyArray<readonly [string, (graph: GraphHostV1) => Promise<unknown>]> = [
  ['info', async (graph) => graph.info({ pluginID: 'other', route })],
  ['neighbourhood', async (graph) => graph.neighbourhood({ target: foreign })],
  ['linked', async (graph) => graph.linked({ target: foreign } as never)],
  ['history', async (graph) => graph.history({ target: foreign })],
  ['changes', async (graph) => graph.changes({ target: foreign })],
  ['find', async (graph) => graph.find({ target: foreign })],
  ['path from', async (graph) => graph.path({ from: foreign, to: own } as never)],
  ['path to', async (graph) => graph.path({ from: own, to: foreign } as never)],
  ['diff', async (graph) => graph.diff({ target: foreign, from: instant, to: instant })],
  ['explain to', async (graph) => graph.explain({ from: own, to: foreign })],
  ['dependents', async (graph) => graph.dependents({ target: foreign })],
  ['coverage', async (graph) => graph.coverage({ target: foreign })],
  ['catalog', async (graph) => graph.catalog({ target: foreign })],
  ['actionRuns', async (graph) => graph.actionRuns({ target: foreign })],
];

describe('a page’s graph handle and another plugin', () => {
  it.each(CALLS)('refuses %s with the host’s words and asks nothing', async (_name, call) => {
    const resolve = vi.fn<PageGraphSource['authority']['resolve']>();
    const asked = vi.fn<() => Cancellable<never>>();
    const reads = new Proxy({} as PageGraphSource['reads'], { get: () => asked });
    const graph = pageGraphsOf({ reads, authority: { resolve } }, () => ({ ok: true }))('acme');

    const refusal = await call(graph).then(
      () => undefined,
      (error: unknown) => error,
    );

    expect(parseAppError(refusal)).toMatchObject({
      code: 'INVALID_REQUEST',
      detail: 'A page reads only the connections of its own plugin.',
    });
    expect(resolve).not.toHaveBeenCalled();
    expect(asked).not.toHaveBeenCalled();
  });
});

describe('a page’s graph handle and a request that only says a plugin’s name', () => {
  it('asks what names no target or connection of another plugin, whatever its values are called', async () => {
    const answer = Object.assign(Promise.resolve(undefined), { cancel: () => undefined });
    const asked = vi.fn<() => Cancellable<undefined>>().mockReturnValue(answer);
    const reads = new Proxy({} as PageGraphSource['reads'], { get: () => asked });
    const graph = pageGraphsOf(
      { reads, authority: { resolve: vi.fn<PageGraphSource['authority']['resolve']>() } },
      () => ({ ok: true }),
    )('acme');

    await graph.find({
      target: { pluginID: 'acme', route },
      type: 'widgets',
      labels: { pluginID: 'external-dns' },
    });

    expect(asked).toHaveBeenCalledOnce();
  });

  it('refuses another plugin’s connection among those a feed names', async () => {
    const asked = vi.fn<() => Cancellable<never>>();
    const reads = new Proxy({} as PageGraphSource['reads'], { get: () => asked });
    const graph = pageGraphsOf(
      { reads, authority: { resolve: vi.fn<PageGraphSource['authority']['resolve']>() } },
      () => ({ ok: true }),
    )('acme');

    const refusal = await graph
      .changes({ target: own, connections: [{ pluginID: 'other', connection: 'north' }] } as never)
      .then(
        () => undefined,
        (error: unknown) => error,
      );

    expect(parseAppError(refusal)).toMatchObject({ code: 'INVALID_REQUEST' });
    expect(asked).not.toHaveBeenCalled();
  });
});

/* oxlint-disable typescript/promise-function-async -- a stand-in for a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away */
describe('a page’s graph handle and the handle of a row', () => {
  const answered = <Answer>(answer: Answer) =>
    Object.assign(Promise.resolve(answer), { cancel: () => undefined });

  it('reads the resource that the host says the handle names, wherever a target is taken', async () => {
    const open = vi.fn<PageGraphSource['reads']['open']>(() => answered(own));
    const neighbourhood = vi.fn<PageGraphSource['reads']['neighbourhood']>(() =>
      answered({} as never),
    );
    const path = vi.fn<PageGraphSource['reads']['path']>(() => answered({} as never));
    const resolve = vi.fn<PageGraphSource['authority']['resolve']>(() =>
      answered({ target: { provider: 'acme', authority: 'saved' } }),
    );
    const reads = { open, neighbourhood, path } as unknown as PageGraphSource['reads'];
    const graph = pageGraphsOf({ reads, authority: { resolve } }, () => ({ ok: true }))('acme');

    await graph.neighbourhood({ target: { handle: 'h1' } });
    await graph.path({ from: { handle: 'h1' }, to: own, direction: 'down' });

    expect(open.mock.calls).toEqual([
      ['acme', 'h1'],
      ['acme', 'h1'],
    ]);
    expect(neighbourhood.mock.calls[0]).toMatchObject(['acme', { target: own }]);
    expect(path.mock.calls[0]).toEqual(['acme', { from: own, to: own, direction: 'down' }]);
  });

  it('reads nothing of a row of another plugin’s type, which its handle opens for the person alone', async () => {
    const neighbourhood = vi.fn<PageGraphSource['reads']['neighbourhood']>();
    const history = vi.fn<PageGraphSource['reads']['history']>();
    const resolve = vi.fn<PageGraphSource['authority']['resolve']>();
    const reads = {
      open: () => answered(foreign),
      neighbourhood,
      history,
    } as unknown as PageGraphSource['reads'];
    const graph = pageGraphsOf({ reads, authority: { resolve } }, () => ({ ok: true }))('acme');

    for (const read of [
      graph.neighbourhood({ target: { handle: 'h1' } }),
      graph.history({ target: { handle: 'h1' } }),
    ]) {
      expect(
        parseAppError(
          await read.then(
            () => undefined,
            (error: unknown) => error,
          ),
        ),
      ).toMatchObject({ code: 'INVALID_REQUEST' });
    }

    expect(resolve).not.toHaveBeenCalled();
    expect(neighbourhood).not.toHaveBeenCalled();
    expect(history).not.toHaveBeenCalled();
  });

  it('asks nothing more of a handle that does not open', async () => {
    const refused = Object.assign(Promise.reject(new Error('refused')), {
      cancel: () => undefined,
    });
    refused.catch(() => undefined);
    const neighbourhood = vi.fn<PageGraphSource['reads']['neighbourhood']>();
    const reads = { open: () => refused, neighbourhood } as unknown as PageGraphSource['reads'];
    const graph = pageGraphsOf(
      { reads, authority: { resolve: vi.fn<PageGraphSource['authority']['resolve']>() } },
      () => ({ ok: true }),
    )('acme');

    await expect(graph.neighbourhood({ target: { handle: 'h1' } })).rejects.toThrow('refused');
    expect(neighbourhood).not.toHaveBeenCalled();
  });
});

// A find and a coverage name a connection and no resource, so a handle, which names a resource, is no target of theirs.
export const takesNoHandle = (graph: GraphHostV1): void => {
  // @ts-expect-error a find takes no handle
  void graph.find({ target: { handle: 'h1' } });
  // @ts-expect-error a coverage takes no handle
  void graph.coverage({ target: { handle: 'h1' } });
};

/* oxlint-disable typescript/promise-function-async -- a stand-in for a Wails call answers a promise that has a `cancel` of its own */
describe('the graph of a view on the page of a resource', () => {
  const answered = <Answer>(answer: Answer) =>
    Object.assign(Promise.resolve(answer), { cancel: () => undefined });
  const subject = {
    pluginID: 'owner',
    route,
    reference: {
      address: { provider: 'owner', authority: 'saved', type: 'things', scope: [], id: 't1' },
    },
  };
  const current = {
    ...subject,
    reference: {
      ...subject.reference,
      address: { ...subject.reference.address, authority: 'current' },
    },
  };
  const owners = () =>
    vi.fn<PageGraphSource['authority']['resolve']>(() =>
      answered({ target: { provider: 'owner', authority: 'current' } }),
    );
  const linkedReads = () => vi.fn<PageGraphSource['reads']['linked']>(() => answered({} as never));
  const made = (
    linked = linkedReads(),
    resolve = owners(),
    weak?: () => boolean,
    shown?: () => boolean,
  ) =>
    pageGraphsOf(
      { reads: { linked } as unknown as PageGraphSource['reads'], authority: { resolve } },
      () => ({ ok: true }),
      weak,
    )('acme', subject, shown);

  it('reads what is linked to the subject, under the authority its owner gives now, which the view is not told', async () => {
    const linked = linkedReads();
    const resolve = owners();

    await made(linked, resolve).linked({ target: ANCHOR, types: ['widgets'] });

    expect(resolve).toHaveBeenCalledWith('owner', { route, type: 'things' });
    expect(linked.mock.calls[0]).toEqual([
      'acme',
      { target: current, types: ['widgets'] },
      current,
    ]);

    resolve.mockImplementation(() =>
      Object.assign(Promise.reject(new Error('owner: connection north is closed')), {
        cancel: () => undefined,
      }),
    );
    const refusal = await made(linked, resolve)
      .linked({ target: ANCHOR, types: ['widgets'] })
      .then(
        () => undefined,
        (error: unknown) => error,
      );
    expect(parseAppError(refusal)).toMatchObject({
      code: 'UNAVAILABLE',
      detail: 'The resource of this page cannot be read now.',
    });
    expect(linked).toHaveBeenCalledOnce();
  });

  it('offers no walk from the subject, and asks nothing for one', async () => {
    const asked = vi.fn<() => Cancellable<never>>();
    const reads = new Proxy({} as PageGraphSource['reads'], { get: () => asked });
    const graph = pageGraphsOf({ reads, authority: { resolve: owners() } }, () => ({ ok: true }))(
      'acme',
      subject,
    );
    const walks = [
      async () => graph.neighbourhood({ target: ANCHOR } as never),
      async () => graph.explain({ from: ANCHOR, to: own } as never),
      async () => graph.history({ target: ANCHOR } as never),
    ];

    for (const walk of walks) {
      const refusal = await walk().then(
        () => undefined,
        (error: unknown) => error,
      );
      expect(parseAppError(refusal)).toMatchObject({
        code: 'INVALID_REQUEST',
        detail: 'This read is not offered from a page’s subject: read what is linked to it.',
      });
    }

    expect(asked).not.toHaveBeenCalled();
  });

  it('follows the probable links from the subject only where the person has them on', async () => {
    const linked = linkedReads();
    let weak = false;
    const graph = made(linked, owners(), () => weak);

    await graph.linked({ target: ANCHOR, types: ['widgets'], links: 'all' });
    weak = true;
    await graph.linked({ target: ANCHOR, types: ['widgets'], links: 'all' });

    expect(linked.mock.calls.map(([, request]) => request.links)).toEqual(['strong', 'all']);
  });

  it('reads nothing from the subject once the visit of its page has ended, however long the view keeps it', async () => {
    const linked = linkedReads();
    let shown = true;
    const graph = made(linked, owners(), undefined, () => shown);
    await graph.linked({ target: ANCHOR, types: ['widgets'] });
    shown = false;

    const refusal = await graph.linked({ target: ANCHOR, types: ['widgets'] }).then(
      () => undefined,
      (error: unknown) => error,
    );

    expect(parseAppError(refusal)).toMatchObject({ code: 'UNAVAILABLE' });
    expect(linked).toHaveBeenCalledOnce();
  });

  it('asks nothing for a call that was still loading when the visit of its page ended', async () => {
    const linked = linkedReads();
    const resolve = owners();
    let shown = true;
    const call = made(linked, resolve, undefined, () => shown).linked({
      target: ANCHOR,
      types: ['widgets'],
    });
    shown = false;

    const refusal = await call.then(
      () => undefined,
      (error: unknown) => error,
    );

    expect(parseAppError(refusal)).toMatchObject({ code: 'UNAVAILABLE' });
    expect(resolve).not.toHaveBeenCalled();
    expect(linked).not.toHaveBeenCalled();
  });

  it('says one thing of a subject that cannot be read, whatever the read answers, and passes on only a request that is wrong', async () => {
    const answers = (code: string) =>
      vi.fn<PageGraphSource['reads']['linked']>(() =>
        Object.assign(
          Promise.reject(
            Object.assign(new Error(`owner: ${code} things/t1`), { code, title: code }),
          ),
          { cancel: () => undefined },
        ),
      );
    const said = async (code: string) =>
      parseAppError(
        await made(answers(code))
          .linked({ target: ANCHOR, types: ['widgets'] })
          .then(
            () => undefined,
            (error: unknown) => error,
          ),
      );

    for (const code of ['NOT_FOUND', 'RESET_REQUIRED', 'FORBIDDEN', 'INTERNAL']) {
      expect(await said(code)).toMatchObject({
        code: 'UNAVAILABLE',
        detail: 'The resource of this page cannot be read now.',
      });
    }

    expect(await said('INVALID_REQUEST')).toMatchObject({
      code: 'INVALID_REQUEST',
      detail: 'owner: INVALID_REQUEST things/t1',
    });
  });

  it('refuses the subject written out, as any other resource of another plugin', async () => {
    const asked = vi.fn<() => Cancellable<never>>();
    const reads = new Proxy({} as PageGraphSource['reads'], { get: () => asked });
    const graph = pageGraphsOf({ reads, authority: { resolve: owners() } }, () => ({ ok: true }))(
      'acme',
      subject,
    );

    await expect(graph.linked({ target: subject, types: ['widgets'] })).rejects.toThrow(
      'A page reads only the connections of its own plugin.',
    );
    expect(asked).not.toHaveBeenCalled();
  });
});

describe('the titles of the runs a page reads', () => {
  const answered = <Answer>(answer: Answer) =>
    Object.assign(Promise.resolve(answer), { cancel: () => undefined });
  const ran = (runID: string, actionID: string, role: 'target' | 'affected' = 'target') => ({
    runID,
    actionID,
    role,
    actorKind: 'person' as const,
    sessionLabel: '',
    started: instant,
    finished: instant,
    outcome: 'succeeded' as const,
    disposition: '' as const,
    incomplete: false,
  });
  const declared: ActionDescriptor = {
    id: 'scale',
    label: 'Scale',
    description: '',
    icon: '',
    scope: 'instance',
    streaming: false,
    effect: 'write',
  };
  const runs = [ran('1', 'scale'), ran('2', 'drain'), ran('3', 'scale', 'affected')];

  function handle(plugin: string, actions?: ActionStore) {
    const actionRuns = vi.fn<PageGraphSource['reads']['actionRuns']>(() =>
      answered({ runs, next: 'n', skipped: [] }),
    );
    const resolve = vi.fn<PageGraphSource['authority']['resolve']>(() =>
      answered({ target: { provider: plugin, authority: 'saved' } }),
    );
    const reads = { actionRuns } as unknown as PageGraphSource['reads'];
    const graph = pageGraphsOf(
      { reads, authority: { resolve } },
      () => ({ ok: true }),
      undefined,
      actions,
    )(plugin);
    return { graph, actionRuns };
  }

  /** The store observes a read two turns after it is answered. */
  async function storeHolding(load: () => Promise<readonly ActionDescriptor[]>) {
    const loaded = vi.fn(load);
    const actions = createActionStore(loaded);
    actions.retain(own);
    await Promise.resolve();
    await Promise.resolve();
    return { actions, loaded };
  }

  it('carries the label of a catalog the window holds, and says an action is gone only when that is proven', async () => {
    const { actions, loaded } = await storeHolding(async () => [declared]);
    const { graph, actionRuns } = handle('acme', actions);

    const page = await graph.actionRuns({ target: own });

    expect(page).toEqual({
      runs: [{ ...runs[0], title: 'Scale' }, { ...runs[1], removed: true }, runs[2]],
      next: 'n',
      skipped: [],
    });
    expect(loaded).toHaveBeenCalledOnce();
    expect(actionRuns).toHaveBeenCalledOnce();
  });

  it('carries neither while the catalog is unread, and reads no catalog for it', async () => {
    const loaded = vi.fn(async () => [declared]);
    const { graph } = handle('acme', createActionStore(loaded));

    expect((await graph.actionRuns({ target: own })).runs).toEqual(runs);
    expect(loaded).not.toHaveBeenCalled();
  });

  /** Lets every answer that is already due be delivered. */
  async function delivered(): Promise<void> {
    for (let turn = 0; turn < 20; turn++) {
      await Promise.resolve();
    }
  }

  /** A read of the runs made while the catalog of their type is still being loaded, which the test ends. */
  async function duringALoad(options?: { readonly signal: AbortSignal }) {
    const load = Promise.withResolvers<readonly ActionDescriptor[]>();
    const loaded = vi.fn(async () => load.promise);
    const actions = createActionStore(loaded);
    const release = actions.retain(own);
    const { graph, actionRuns } = handle('acme', actions);
    const outcome: { page?: Awaited<ReturnType<GraphHostV1['actionRuns']>>; error?: unknown } = {};
    const read = graph.actionRuns({ target: own }, options).then(
      (page) => {
        outcome.page = page;
      },
      (error: unknown) => {
        outcome.error = error;
      },
    );
    await vi.dynamicImportSettled();
    await delivered();
    expect(actionRuns).toHaveBeenCalledOnce();
    expect(outcome).toEqual({});
    return { load, loaded, release, read, outcome };
  }

  it('waits for a catalog that is being loaded, and reads none of its own', async () => {
    const { load, loaded, read, outcome } = await duringALoad();

    load.resolve([declared]);
    await read;

    expect(outcome.page?.runs).toEqual([
      { ...runs[0], title: 'Scale' },
      { ...runs[1], removed: true },
      runs[2],
    ]);
    expect(loaded).toHaveBeenCalledOnce();
  });

  it.each([
    [
      'the load fails',
      ({ load }: Awaited<ReturnType<typeof duringALoad>>) => {
        load.reject(new Error('no catalog'));
      },
    ],
    [
      'the window drops the catalog',
      ({ release }: Awaited<ReturnType<typeof duringALoad>>) => {
        release();
      },
    ],
  ])('answers with the ids once %s', async (_name, end) => {
    const waiting = await duringALoad();

    end(waiting);
    await waiting.read;

    expect(waiting.outcome.page?.runs).toEqual(runs);
  });

  it('ends the wait when the page ends the read', async () => {
    const abort = new AbortController();
    const { read, outcome } = await duringALoad({ signal: abort.signal });

    abort.abort();
    await read;

    expect(outcome.error).toMatchObject({ name: 'AbortError' });
  });

  it('titles from the catalogs of the page’s own plugin alone', async () => {
    const { actions } = await storeHolding(async () => [declared]);
    const { graph } = handle('other', actions);

    expect(
      (
        await graph.actionRuns({
          target: {
            pluginID: 'other',
            route,
            reference: { address: { ...reference.address, provider: 'other' } },
          },
        })
      ).runs,
    ).toEqual(runs);
  });
});
