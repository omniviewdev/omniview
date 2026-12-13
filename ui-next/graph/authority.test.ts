import type { GraphHistoryFindRequest, GraphHistoryInfo, GraphHistoryMatches, GraphHistoryNeighbourhood, GraphHistoryNeighbourhoodRequest, GraphHistoryRequest, GraphHistoryVersions, ResolveTargetRequest } from '@omniviewdev/runtime/models';
import { describe, expect, it, vi } from 'vitest';
import { withCurrentAuthority, type AuthorityClient, type ResolvedAuthority } from './authority';
import type { HistoryPort } from './core/types';
import { CONNECTION, PLUGIN, address, deferred, neighbourhood, node, version, versions, type Deferred } from './testing';

type Resolved = ResolvedAuthority;

const resolved = (authority: string): Resolved => ({ target: { authority } });

/** What the host answers when the authority an address carries is not current, as the window's reads see it: the SDK's refusal, or the host's own envelope of it. */
const resetRequired = () => ({ code: 'RESET_REQUIRED', title: 'Reset required', message: 'Reference authority is not current for this route' });
const resetEnvelope = () => ({ type: 'omniview:resource/reset-required', title: 'Reset required', status: 409, detail: 'Reference authority is not current for this route' });

/** The connection's plugin: each resolution waits for the test to answer it. */
function plugin() {
  const asked: ResolveTargetRequest[] = [];
  const answers: Array<Deferred<Resolved>> = [];
  const client: AuthorityClient = {
    resolve: (_plugin, request) => {
      asked.push(request);
      const answer = deferred<Resolved>();
      answers.push(answer);
      return answer;
    },
  };
  return { client, asked, answers };
}

/** The history: each read waits for the test to answer it, and keeps its request. */
function history() {
  const finds: GraphHistoryFindRequest[] = [];
  const neighbourhoods: Array<{ readonly request: GraphHistoryNeighbourhoodRequest; readonly answer: Deferred<GraphHistoryNeighbourhood> }> = [];
  const versionReads: Array<{ readonly request: GraphHistoryRequest; readonly answer: Deferred<GraphHistoryVersions> }> = [];
  const info = vi.fn(() => deferred<GraphHistoryInfo>());
  const actionRuns = vi.fn<HistoryPort['actionRuns']>(() => deferred());
  const port: HistoryPort = {
    info,
    neighbourhood: (request) => {
      const answer = deferred<GraphHistoryNeighbourhood>();
      neighbourhoods.push({ request, answer });
      return answer;
    },
    changes: () => deferred(),
    coverage: () => deferred(),
    history: (request) => {
      const answer = deferred<GraphHistoryVersions>();
      versionReads.push({ request, answer });
      return answer;
    },
    actionRuns,
    find: (request) => {
      finds.push(request);
      return deferred<GraphHistoryMatches>();
    },
    statement: () => deferred(),
    catalog: () => deferred(),
  };
  return { port, info, neighbourhoods, versionReads, actionRuns, finds };
}

const named = (type: string, id: string): GraphHistoryNeighbourhoodRequest => ({
  target: { pluginID: PLUGIN, route: { connection: CONNECTION }, reference: { address: address(type, id) } },
  at: '',
  up: 2,
  down: 2,
  relationships: [],
  maxNodes: 250,
});

/** Lets the promises the decorator is waiting on run: each step of it waits on one more. */
const flush = async (): Promise<void> => {
  for (let turn = 0; turn < 20; turn += 1) {
    await Promise.resolve();
  }
};

describe('reading with the authority that is current', () => {
  it('puts the authority the plugin names in the address of the read, whatever the saved address carries', async () => {
    const host = plugin();
    const reads = history();
    const port = withCurrentAuthority(reads.port, host.client);
    const answered = vi.fn();
    void port.neighbourhood(named('widgets', 'w1')).then(answered);
    await flush();
    expect(host.asked).toEqual([{ route: { connection: CONNECTION }, type: 'widgets' }]);
    expect(reads.neighbourhoods).toHaveLength(0);
    host.answers[0]?.resolve(resolved('north-authority-2'));
    await flush();
    expect(reads.neighbourhoods).toHaveLength(1);
    expect(reads.neighbourhoods[0]?.request.target.reference?.address).toEqual({ ...address('widgets', 'w1'), authority: 'north-authority-2' });
    expect(reads.neighbourhoods[0]?.request.target.route).toEqual({ connection: CONNECTION });
    const read = neighbourhood([node('widgets', 'w1', 0)]);
    reads.neighbourhoods[0]?.answer.resolve(read);
    await flush();
    expect(answered).toHaveBeenCalledWith(read);
  });

  it('resolves a kind once for every read of it, and each kind of its own', async () => {
    const host = plugin();
    const reads = history();
    const port = withCurrentAuthority(reads.port, host.client);
    void port.neighbourhood(named('widgets', 'w1'));
    void port.history({ target: named('widgets', 'w1').target, limit: 1 });
    const target = { pluginID: PLUGIN, route: { connection: CONNECTION }, reference: { address: address('widgets', 'w1'), incarnation: 'uid-1' } };
    void port.actionRuns({ target, limit: 50, cursor: 'page-2' });
    void port.neighbourhood(named('widgets', 'w2'));
    void port.neighbourhood(named('sprockets', 's1'));
    await flush();
    expect(host.asked.map((request) => request.type)).toEqual(['widgets', 'sprockets']);
    host.answers[0]?.resolve(resolved('a1'));
    host.answers[1]?.resolve(resolved('a2'));
    await flush();
    expect(reads.neighbourhoods.map((read) => read.request.target.reference?.address.authority)).toEqual(['a1', 'a1', 'a2']);
    expect(reads.versionReads[0]?.request.target.reference?.address.authority).toBe('a1');
    expect(reads.actionRuns.mock.calls).toEqual([[{ target: { ...target, reference: { ...target.reference, address: { ...target.reference.address, authority: 'a1' } } }, limit: 50, cursor: 'page-2' }]]);
    void port.neighbourhood(named('widgets', 'w3'));
    await flush();
    expect(host.asked).toHaveLength(2);
    expect(reads.neighbourhoods).toHaveLength(4);
  });

  it('passes a read that names no resource on as it is, and asks nothing of the plugin', async () => {
    const host = plugin();
    const reads = history();
    const port = withCurrentAuthority(reads.port, host.client);
    const whole = { pluginID: '' };
    void port.info(whole);
    void port.coverage({ target: { pluginID: PLUGIN, route: { connection: CONNECTION } }, units: [] });
    await flush();
    expect(reads.info).toHaveBeenCalledWith(whole);
    expect(host.asked).toHaveLength(0);
  });

  it.each([
    ['the refusal of the SDK', resetRequired],
    ['the answer of the host', resetEnvelope],
  ])('resolves once more when the host asks for a reset (%s), and reads with the new authority', async (_shape, reset) => {
    const host = plugin();
    const reads = history();
    const port = withCurrentAuthority(reads.port, host.client);
    const answered = vi.fn();
    void port.neighbourhood(named('widgets', 'w1')).then(answered);
    await flush();
    host.answers[0]?.reject(reset());
    await flush();
    expect(host.asked).toHaveLength(2);
    host.answers[1]?.resolve(resolved('a2'));
    await flush();
    expect(reads.neighbourhoods[0]?.request.target.reference?.address.authority).toBe('a2');
    reads.neighbourhoods[0]?.answer.resolve(neighbourhood([node('widgets', 'w1', 0)]));
    await flush();
    expect(answered).toHaveBeenCalledTimes(1);
  });

  it('reads again with a new authority when the read itself is refused as not current, once, and forgets the old one', async () => {
    const host = plugin();
    const reads = history();
    const port = withCurrentAuthority(reads.port, host.client);
    const answered = vi.fn();
    void port.neighbourhood(named('widgets', 'w1')).then(answered);
    await flush();
    host.answers[0]?.resolve(resolved('a1'));
    await flush();
    reads.neighbourhoods[0]?.answer.reject(resetRequired());
    await flush();
    expect(host.asked).toHaveLength(2);
    host.answers[1]?.resolve(resolved('a2'));
    await flush();
    expect(reads.neighbourhoods).toHaveLength(2);
    expect(reads.neighbourhoods[1]?.request.target.reference?.address.authority).toBe('a2');
    reads.neighbourhoods[1]?.answer.resolve(neighbourhood([node('widgets', 'w1', 0)]));
    await flush();
    expect(answered).toHaveBeenCalledTimes(1);
    void port.neighbourhood(named('widgets', 'w2'));
    await flush();
    expect(host.asked).toHaveLength(2);
    expect(reads.neighbourhoods[2]?.request.target.reference?.address.authority).toBe('a2');
  });

  it('shows a second reset as the answer, and does not ask a third time', async () => {
    const host = plugin();
    const reads = history();
    const port = withCurrentAuthority(reads.port, host.client);
    const failed = vi.fn();
    void port.neighbourhood(named('widgets', 'w1')).then(undefined, failed);
    await flush();
    host.answers[0]?.resolve(resolved('a1'));
    await flush();
    reads.neighbourhoods[0]?.answer.reject(resetRequired());
    await flush();
    host.answers[1]?.resolve(resolved('a2'));
    await flush();
    const refusal = resetRequired();
    reads.neighbourhoods[1]?.answer.reject(refusal);
    await flush();
    expect(failed).toHaveBeenCalledWith(refusal);
    expect(host.asked).toHaveLength(2);
    expect(reads.neighbourhoods).toHaveLength(2);
  });

  it('shows any other failure at once, and asks the plugin again for the next read', async () => {
    const host = plugin();
    const reads = history();
    const port = withCurrentAuthority(reads.port, host.client);
    const failed = vi.fn();
    void port.neighbourhood(named('widgets', 'w1')).then(undefined, failed);
    await flush();
    const unreachable = new Error('The connection is not reachable.');
    host.answers[0]?.reject(unreachable);
    await flush();
    expect(failed).toHaveBeenCalledWith(unreachable);
    expect(host.asked).toHaveLength(1);
    void port.neighbourhood(named('widgets', 'w1'));
    await flush();
    expect(host.asked).toHaveLength(2);
  });

  it('ends the read that is under way when it is cancelled, and never starts one that was cancelled while it waited for the authority', async () => {
    const host = plugin();
    const reads = history();
    const port = withCurrentAuthority(reads.port, host.client);
    const waiting = port.neighbourhood(named('widgets', 'w1'));
    waiting.then(undefined, () => undefined);
    await flush();
    waiting.cancel();
    host.answers[0]?.resolve(resolved('a1'));
    await flush();
    expect(reads.neighbourhoods).toHaveLength(0);
    const under = port.neighbourhood(named('widgets', 'w2'));
    under.then(undefined, () => undefined);
    await flush();
    expect(reads.neighbourhoods).toHaveLength(1);
    under.cancel();
    expect(reads.neighbourhoods[0]?.answer.cancelled()).toBe(true);
  });

  it('reads the versions of a resource with the same authority, and answers what the history answered', async () => {
    const host = plugin();
    const reads = history();
    const port = withCurrentAuthority(reads.port, host.client);
    const answered = vi.fn();
    void port.history({ target: named('widgets', 'w1').target, limit: 1 }).then(answered);
    await flush();
    host.answers[0]?.resolve(resolved('a9'));
    await flush();
    const list = versions([version('1000')]);
    reads.versionReads[0]?.answer.resolve(list);
    await flush();
    expect(reads.versionReads[0]?.request.target.reference?.address.authority).toBe('a9');
    expect(answered).toHaveBeenCalledWith(list);
  });
});

describe('reading a find', () => {
  it('passes it on as it is, with no authority asked for: it names a connection and a kind, and no resource', async () => {
    const host = plugin();
    const reads = history();
    const port = withCurrentAuthority(reads.port, host.client);
    const request: GraphHistoryFindRequest = { target: { pluginID: PLUGIN, route: { connection: CONNECTION } }, type: 'widgets', prefix: 'che', at: '', limit: 50, cursor: '' };
    void port.find(request);
    await flush();

    expect(host.asked).toEqual([]);
    expect(reads.finds).toEqual([request]);
  });
});
