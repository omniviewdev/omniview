import type { Cancellable } from '@omniviewdev/runtime/api';
import { parseAppError, type GraphHostV1, type ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it, vi } from 'vitest';
import { pageGraphsOf, type PageGraphSource } from './graphHost';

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
    const asked = vi.fn<() => Cancellable<{ readonly matches: readonly [] }>>(() => Object.assign(Promise.resolve({ matches: [] as const }), { cancel: () => undefined }));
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
