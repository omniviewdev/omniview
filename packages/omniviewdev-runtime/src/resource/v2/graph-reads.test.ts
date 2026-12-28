import { beforeEach, describe, expect, it, vi } from 'vitest';

const transport = vi.hoisted(() => ({ call: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  Events: { On: vi.fn() },
  Create: {
    Any: (value: unknown) => value,
    Nullable: (fn: unknown) => fn,
    Map: (_key: unknown, fn: unknown) => fn,
    Array: (fn: unknown) => fn,
  },
}));
vi.mock(
  '../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper',
  () => ({}),
);
vi.mock('../../eventsReconnect', () => ({ onEventsReconnect: () => () => undefined }));
import { createGraphReads } from './graph-reads';
import type { GraphNeighbourhoodRequest } from './graph-history';

// What is under test is the wiring and nothing the reads do with their answers: each read of the window is the call of the hub that carries its name, a read that names a resource is made with the authority the connection's plugin names, and a read that
// names none is made as it is.

const hub = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphQueryService';
const plugin = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper';

/** The host: it answers every call with the name of the call, and a resolution of the authority with `current`. A call is kept with the arguments it was made with. */
function answering() {
  transport.call.mockImplementation((method: string) => {
    const answer =
      method === `${plugin}.ResolveTarget`
        ? { targetId: 't', target: { authority: 'current', provider: 'acme' } }
        : method;
    return Object.assign(Promise.resolve(answer), { cancel: () => undefined });
  });
  return (): ReadonlyArray<readonly unknown[]> => transport.call.mock.calls;
}

const naming = (authority: string): GraphNeighbourhoodRequest => ({
  target: {
    pluginID: 'acme',
    route: { connection: 'north' },
    reference: { address: { provider: 'acme', authority, type: 'widgets', scope: [], id: 'w1' } },
  },
  at: '',
  up: 1,
  down: 1,
  relationships: [],
  maxNodes: 250,
});

describe("the window's reads of the graph history", () => {
  beforeEach(() => {
    transport.call.mockReset();
  });

  it('are the calls of the hub that carry their names, made with the request they were given', async () => {
    const calls = answering();
    const reads = createGraphReads();
    const request = { pluginID: 'acme', route: { connection: 'north' } };

    await expect(reads.info(request)).resolves.toBe(`${hub}.Info`);
    await expect(reads.coverage({ target: request })).resolves.toBe(`${hub}.Coverage`);
    await expect(reads.find({ target: request, type: 'widgets' })).resolves.toBe(`${hub}.Find`);
    await expect(
      reads.statement({ target: request, text: 'MATCH (n) RETURN n' } as never),
    ).resolves.toBe(`${hub}.Statement`);
    await expect(reads.catalog({ target: request } as never)).resolves.toBe(`${hub}.Catalog`);

    expect(calls().map(([method]) => method)).toEqual([
      `${hub}.Info`,
      `${hub}.Coverage`,
      `${hub}.Find`,
      `${hub}.Statement`,
      `${hub}.Catalog`,
    ]);
    expect(calls()[0]).toEqual([`${hub}.Info`, request]);
    expect(calls()[4]).toEqual([`${hub}.Catalog`, { target: request }]);
  });

  it('name a resource by the authority the plugin of the connection says is current, whatever the saved address carries, and ask for it once for a kind', async () => {
    const calls = answering();
    const reads = createGraphReads();

    await expect(reads.neighbourhood(naming('saved'))).resolves.toBe(`${hub}.Neighbourhood`);
    await expect(reads.neighbourhood(naming('older'))).resolves.toBe(`${hub}.Neighbourhood`);

    expect(calls().map(([method]) => method)).toEqual([
      `${plugin}.ResolveTarget`,
      `${hub}.Neighbourhood`,
      `${hub}.Neighbourhood`,
    ]);
    expect(calls()[0]).toEqual([
      `${plugin}.ResolveTarget`,
      'acme',
      { route: { connection: 'north' }, type: 'widgets' },
    ]);
    expect(
      calls()
        .slice(1)
        .map(
          ([, request]) =>
            (request as GraphNeighbourhoodRequest).target.reference?.address.authority,
        ),
    ).toEqual(['current', 'current']);
  });

  it('answer the promise of the call itself, so that a read that is no longer wanted can be ended', () => {
    const ended = vi.fn();
    transport.call.mockImplementation(() =>
      Object.assign(new Promise<never>(() => undefined), { cancel: ended }),
    );
    const read = createGraphReads().info({ pluginID: 'acme', route: { connection: 'north' } });

    read.cancel();

    expect(ended).toHaveBeenCalledTimes(1);
  });
});
