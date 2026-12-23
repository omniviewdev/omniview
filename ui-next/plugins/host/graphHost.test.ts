import type { Cancellable } from '@omniviewdev/runtime/api';
import { parseAppError, type GraphHostV1, type ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it, vi } from 'vitest';
import { ANCHOR, pageGraphsOf, type PageGraphSource } from './graphHost';

// `ctx.graph` names no connection of another plugin to anything: the handle refuses it itself, so that neither the authority's answer nor its time says whether the other plugin, connection or kind exists.

const route = { connection: 'north' };
const reference: ResourceReference = { address: { provider: 'acme', authority: 'saved', type: 'widgets', scope: [], id: 'w1' } };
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

    const refusal = await call(graph).then(() => undefined, (error: unknown) => error);

    expect(parseAppError(refusal)).toMatchObject({ code: 'INVALID_REQUEST', detail: 'A page reads only the connections of its own plugin.' });
    expect(resolve).not.toHaveBeenCalled();
    expect(asked).not.toHaveBeenCalled();
  });
});

describe('a page’s graph handle and a request that only says a plugin’s name', () => {
  it('asks what names no target or connection of another plugin, whatever its values are called', async () => {
    const answer = Object.assign(Promise.resolve(undefined), { cancel: () => undefined });
    const asked = vi.fn<() => Cancellable<undefined>>().mockReturnValue(answer);
    const reads = new Proxy({} as PageGraphSource['reads'], { get: () => asked });
    const graph = pageGraphsOf({ reads, authority: { resolve: vi.fn<PageGraphSource['authority']['resolve']>() } }, () => ({ ok: true }))('acme');

    await graph.find({ target: { pluginID: 'acme', route }, type: 'widgets', labels: { pluginID: 'external-dns' } });

    expect(asked).toHaveBeenCalledOnce();
  });

  it('refuses another plugin’s connection among those a feed names', async () => {
    const asked = vi.fn<() => Cancellable<never>>();
    const reads = new Proxy({} as PageGraphSource['reads'], { get: () => asked });
    const graph = pageGraphsOf({ reads, authority: { resolve: vi.fn<PageGraphSource['authority']['resolve']>() } }, () => ({ ok: true }))('acme');

    const refusal = await graph.changes({ target: own, connections: [{ pluginID: 'other', connection: 'north' }] } as never).then(() => undefined, (error: unknown) => error);

    expect(parseAppError(refusal)).toMatchObject({ code: 'INVALID_REQUEST' });
    expect(asked).not.toHaveBeenCalled();
  });
});

/* oxlint-disable typescript/promise-function-async -- a stand-in for a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away */
describe('a page’s graph handle and the handle of a row', () => {
  const answered = <Answer>(answer: Answer) => Object.assign(Promise.resolve(answer), { cancel: () => undefined });

  it('reads the resource that the host says the handle names, wherever a target is taken', async () => {
    const open = vi.fn<PageGraphSource['reads']['open']>(() => answered(own));
    const neighbourhood = vi.fn<PageGraphSource['reads']['neighbourhood']>(() => answered({} as never));
    const path = vi.fn<PageGraphSource['reads']['path']>(() => answered({} as never));
    const resolve = vi.fn<PageGraphSource['authority']['resolve']>(() => answered({ target: { provider: 'acme', authority: 'saved' } }));
    const reads = { open, neighbourhood, path } as unknown as PageGraphSource['reads'];
    const graph = pageGraphsOf({ reads, authority: { resolve } }, () => ({ ok: true }))('acme');

    await graph.neighbourhood({ target: { handle: 'h1' } });
    await graph.path({ from: { handle: 'h1' }, to: own, direction: 'down' });

    expect(open.mock.calls).toEqual([['acme', 'h1'], ['acme', 'h1']]);
    expect(neighbourhood.mock.calls[0]).toMatchObject(['acme', { target: own }]);
    expect(path.mock.calls[0]).toEqual(['acme', { from: own, to: own, direction: 'down' }]);
  });

  it('asks nothing more of a handle that does not open', async () => {
    const refused = Object.assign(Promise.reject(new Error('refused')), { cancel: () => undefined });
    refused.catch(() => undefined);
    const neighbourhood = vi.fn<PageGraphSource['reads']['neighbourhood']>();
    const reads = { open: () => refused, neighbourhood } as unknown as PageGraphSource['reads'];
    const graph = pageGraphsOf({ reads, authority: { resolve: vi.fn<PageGraphSource['authority']['resolve']>() } }, () => ({ ok: true }))('acme');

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
  const answered = <Answer>(answer: Answer) => Object.assign(Promise.resolve(answer), { cancel: () => undefined });
  const subject = { pluginID: 'owner', route, reference: { address: { provider: 'owner', authority: 'saved', type: 'things', scope: [], id: 't1' } } };

  it('reads from the subject of the page, which it names to the host and the view names by no address', async () => {
    const neighbourhood = vi.fn<PageGraphSource['reads']['neighbourhood']>(() => answered({} as never));
    const linked = vi.fn<PageGraphSource['reads']['linked']>(() => answered({} as never));
    const explain = vi.fn<PageGraphSource['reads']['explain']>(() => answered({} as never));
    const resolve = vi.fn<PageGraphSource['authority']['resolve']>(() => answered({ target: { provider: 'owner', authority: 'saved' } }));
    const reads = { neighbourhood, linked, explain } as unknown as PageGraphSource['reads'];
    const graph = pageGraphsOf({ reads, authority: { resolve } }, () => ({ ok: true }))('acme', subject);

    await graph.neighbourhood({ target: { handle: ANCHOR } });
    await graph.linked({ target: { handle: ANCHOR }, types: ['widgets'] });
    await graph.explain({ from: { handle: ANCHOR }, to: own });

    expect(neighbourhood.mock.calls[0]).toEqual(['acme', { target: subject }, subject]);
    expect(linked.mock.calls[0]).toEqual(['acme', { target: subject, types: ['widgets'] }, subject]);
    expect(explain.mock.calls[0]).toEqual(['acme', { from: subject, to: own }, subject]);
    // The subject is another plugin's: the authority is its owner's, and none of the contributor's is asked for it.
    expect(resolve.mock.calls.every(([plugin]) => plugin === 'owner')).toBe(true);
  });

  it('reads from the subject under the authority that is current for its kind, and tells the view nothing of why it cannot', async () => {
    const neighbourhood = vi.fn<PageGraphSource['reads']['neighbourhood']>(() => answered({} as never));
    const resolve = vi.fn<PageGraphSource['authority']['resolve']>(() => answered({ target: { provider: 'owner', authority: 'current' } }));
    const graph = pageGraphsOf({ reads: { neighbourhood } as unknown as PageGraphSource['reads'], authority: { resolve } }, () => ({ ok: true }))('acme', subject);

    await graph.neighbourhood({ target: { handle: ANCHOR } });

    const current = { ...subject, reference: { ...subject.reference, address: { ...subject.reference.address, authority: 'current' } } };
    expect(resolve).toHaveBeenCalledWith('owner', { route, type: 'things' });
    expect(neighbourhood.mock.calls[0]).toEqual(['acme', { target: current }, current]);

    resolve.mockImplementation(() => Object.assign(Promise.reject(new Error('owner: connection north is closed')), { cancel: () => undefined }));
    const refusal = await graph.neighbourhood({ target: { handle: ANCHOR } }).then(() => undefined, (error: unknown) => error);
    expect(parseAppError(refusal)).toMatchObject({ code: 'UNAVAILABLE', detail: 'The resource of this page cannot be read now.' });
    expect(neighbourhood).toHaveBeenCalledOnce();
  });

  it('follows the probable links from the subject only where the person has them on', async () => {
    const neighbourhood = vi.fn<PageGraphSource['reads']['neighbourhood']>(() => answered({} as never));
    const resolve = vi.fn<PageGraphSource['authority']['resolve']>(() => answered({ target: { provider: 'owner', authority: 'saved' } }));
    const source = { reads: { neighbourhood } as unknown as PageGraphSource['reads'], authority: { resolve } };
    let weak = false;
    const graph = pageGraphsOf(source, () => ({ ok: true }), () => weak)('acme', subject);

    await graph.neighbourhood({ target: { handle: ANCHOR }, links: 'all' });
    weak = true;
    await graph.neighbourhood({ target: { handle: ANCHOR }, links: 'all' });

    expect(neighbourhood.mock.calls.map(([, request]) => request.links)).toEqual(['strong', 'all']);
  });

  it('refuses the subject written out, as any other resource of another plugin', async () => {
    const asked = vi.fn<() => Cancellable<never>>();
    const reads = new Proxy({} as PageGraphSource['reads'], { get: () => asked });
    const graph = pageGraphsOf({ reads, authority: { resolve: vi.fn<PageGraphSource['authority']['resolve']>() } }, () => ({ ok: true }))('acme', subject);

    await expect(graph.neighbourhood({ target: subject })).rejects.toThrow('A page reads only the connections of its own plugin.');
    expect(asked).not.toHaveBeenCalled();
  });
});
