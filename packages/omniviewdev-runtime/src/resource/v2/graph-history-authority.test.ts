import { describe, expect, it, vi } from 'vitest';
import { parseAppError } from '../../errors/parseAppError';
import { ErrorTypes } from '../../errors/types';
import type { ResolveTargetRequest } from './host';
import type {
  GraphActionRunsResult,
  GraphFindRequest,
  GraphHistoryInfo,
  GraphMatches,
  GraphNeighbourhood,
  GraphNeighbourhoodRequest,
  GraphActionRunsRequest,
  GraphHistoryRequest,
  GraphTarget,
  GraphHistoryResult,
} from './graph-history';
import {
  withCurrentAuthority,
  type AuthorityClient,
  type Cancellable,
  type GraphHistoryReads,
  type ResolvedAuthority,
} from './graph-history-authority';

/** A read that waits for the test to answer it, and says whether it was cancelled. */
type Deferred<T> = Cancellable<T> & {
  readonly resolve: (value: T) => void;
  readonly reject: (error: unknown) => void;
  readonly cancelled: () => boolean;
};

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  let cancelled = false;
  const promise = new Promise<T>((done, fail) => {
    resolve = done;
    reject = fail;
  });
  return Object.assign(promise, {
    resolve,
    reject,
    cancelled: () => cancelled,
    cancel: () => {
      cancelled = true;
    },
  });
}

const PLUGIN = 'acme';
const CONNECTION = 'north';

const resolved = (authority: string, provider?: string): ResolvedAuthority => ({
  target: provider === undefined ? { authority } : { authority, provider },
});

const resetRequired = () => ({
  code: 'RESET_REQUIRED',
  title: 'Reset required',
  message: 'Reference authority is not current for this route',
});

const named = (type: string, id: string, provider = PLUGIN): GraphTarget => ({
  pluginID: PLUGIN,
  route: { connection: CONNECTION },
  reference: { address: { provider, authority: 'saved-authority', type, scope: [], id } },
});

const flush = async (): Promise<void> => {
  for (let turn = 0; turn < 20; turn += 1) {
    await Promise.resolve();
  }
};

/** The connection's plugin, and the history behind it: each resolution and each read waits for the test. */
function window() {
  const asked: ResolveTargetRequest[] = [];
  const answers: Array<Deferred<ResolvedAuthority>> = [];
  const client: AuthorityClient = {
    resolve: (_plugin, request) => {
      asked.push(request);
      const answer = deferred<ResolvedAuthority>();
      answers.push(answer);
      return answer;
    },
  };
  const neighbourhoods: Array<{
    readonly request: GraphNeighbourhoodRequest;
    readonly answer: Deferred<GraphNeighbourhood>;
  }> = [];
  const versionReads: Array<{
    readonly request: GraphHistoryRequest;
    readonly answer: Deferred<GraphHistoryResult>;
  }> = [];
  const actionRunReads: Array<{
    readonly request: GraphActionRunsRequest;
    readonly answer: Deferred<GraphActionRunsResult>;
  }> = [];
  const finds: GraphFindRequest[] = [];
  const info = vi.fn((): Deferred<GraphHistoryInfo> => deferred());
  const reads: GraphHistoryReads = {
    info,
    neighbourhood: (request) => {
      const answer = deferred<GraphNeighbourhood>();
      neighbourhoods.push({ request, answer });
      return answer;
    },
    changes: () => deferred(),
    coverage: () => deferred(),
    history: (request) => {
      const answer = deferred<GraphHistoryResult>();
      versionReads.push({ request, answer });
      return answer;
    },
    actionRuns: (request) => {
      const answer = deferred<GraphActionRunsResult>();
      actionRunReads.push({ request, answer });
      return answer;
    },
    find: (request) => {
      finds.push(request);
      return deferred<GraphMatches>();
    },
  };
  return {
    client,
    asked,
    answers,
    reads,
    neighbourhoods,
    versionReads,
    actionRunReads,
    finds,
    info,
  };
}

const empty = (): GraphNeighbourhood => ({
  nodes: [],
  edges: [],
  coverage: {
    partial: false,
    unobserved: [],
    unobservedTotal: 0,
    historyStart: '1',
    beforeHistoryStart: false,
    skipped: [],
  },
  truncation: { truncated: false, causes: [] },
});

const around = (target: GraphTarget): GraphNeighbourhoodRequest => ({
  target,
  at: '',
  up: 1,
  down: 1,
  relationships: [],
  maxNodes: 250,
});

describe('withCurrentAuthority', () => {
  it('reads with the authority the connection names, and with no other part of the address changed', async () => {
    const host = window();
    const port = withCurrentAuthority(host.reads, host.client);
    const answered = vi.fn();
    void port.neighbourhood(around(named('widgets', 'w1'))).then(answered);
    await flush();
    expect(host.asked).toEqual([{ route: { connection: CONNECTION }, type: 'widgets' }]);
    expect(host.neighbourhoods).toHaveLength(0);

    host.answers[0]?.resolve(resolved('current'));
    await flush();
    expect(host.neighbourhoods[0]?.request.target.reference?.address).toEqual({
      provider: PLUGIN,
      authority: 'current',
      type: 'widgets',
      scope: [],
      id: 'w1',
    });
    expect(host.neighbourhoods[0]?.request.target.route).toEqual({ connection: CONNECTION });

    const read = empty();
    host.neighbourhoods[0]?.answer.resolve(read);
    await flush();
    expect(answered).toHaveBeenCalledWith(read);
  });

  it('resolves a kind once for every read of it, and each kind of its own', async () => {
    const host = window();
    const port = withCurrentAuthority(host.reads, host.client);
    void port.neighbourhood(around(named('widgets', 'w1')));
    void port.history({ target: named('widgets', 'w1'), limit: 1 });
    void port.neighbourhood(around(named('sprockets', 's1')));
    await flush();
    expect(host.asked.map((request) => request.type)).toEqual(['widgets', 'sprockets']);

    host.answers[0]?.resolve(resolved('a1'));
    host.answers[1]?.resolve(resolved('a2'));
    await flush();
    expect(
      host.neighbourhoods.map((read) => read.request.target.reference?.address.authority),
    ).toEqual(['a1', 'a2']);
    expect(host.versionReads[0]?.request.target.reference?.address.authority).toBe('a1');
    void port.neighbourhood(around(named('widgets', 'w2')));
    await flush();
    expect(host.asked).toHaveLength(2);
  });

  it('passes on as they are the reads that name no resource, and what else the port holds', async () => {
    const host = window();
    const port = withCurrentAuthority(host.reads, host.client);
    const whole = { pluginID: '' };
    void port.info(whole);
    const find: GraphFindRequest = {
      target: { pluginID: PLUGIN, route: { connection: CONNECTION } },
      type: 'widgets',
      prefix: 'che',
    };
    void port.find(find);
    await flush();
    expect(host.info).toHaveBeenCalledWith(whole);
    expect(host.finds).toEqual([find]);
    expect(host.asked).toHaveLength(0);
  });

  it('resolves once more when the host says the authority is not current, and reads with the new one', async () => {
    const host = window();
    const port = withCurrentAuthority(host.reads, host.client);
    const answered = vi.fn();
    void port.neighbourhood(around(named('widgets', 'w1'))).then(answered);
    await flush();
    host.answers[0]?.resolve(resolved('a1'));
    await flush();
    host.neighbourhoods[0]?.answer.reject(resetRequired());
    await flush();
    expect(host.asked).toHaveLength(2);

    host.answers[1]?.resolve(resolved('a2'));
    await flush();
    expect(host.neighbourhoods[1]?.request.target.reference?.address.authority).toBe('a2');
    host.neighbourhoods[1]?.answer.resolve(empty());
    await flush();
    expect(answered).toHaveBeenCalledTimes(1);
  });

  it('keeps the exact incarnation and cursor when an action run page needs fresh authority', async () => {
    const host = window();
    const port = withCurrentAuthority(host.reads, host.client);
    const reference = {
      address: {
        provider: PLUGIN,
        authority: 'saved-authority',
        type: 'widgets',
        scope: [],
        id: 'w1',
      },
      incarnation: 'removed-uid',
    };
    const request = {
      target: { pluginID: PLUGIN, route: { connection: CONNECTION }, reference },
      cursor: 'opaque-cursor',
    };
    const read = port.actionRuns(request);
    host.answers[0]?.resolve(resolved('a1'));
    await flush();
    host.actionRunReads[0]?.answer.reject(resetRequired());
    await flush();
    host.answers[1]?.resolve(resolved('a2'));
    await flush();

    expect(host.actionRunReads.map((call) => call.request)).toEqual(
      ['a1', 'a2'].map((authority) => ({
        ...request,
        target: {
          ...request.target,
          reference: { ...reference, address: { ...reference.address, authority } },
        },
      })),
    );

    host.actionRunReads[1]?.answer.resolve({ runs: [], next: 'next-page', skipped: [] });
    await expect(read).resolves.toEqual({ runs: [], next: 'next-page', skipped: [] });
  });

  it('shows a second refusal as the answer, and does not ask a third time', async () => {
    const host = window();
    const port = withCurrentAuthority(host.reads, host.client);
    const failed = vi.fn();
    void port.neighbourhood(around(named('widgets', 'w1'))).then(undefined, failed);
    await flush();
    host.answers[0]?.resolve(resolved('a1'));
    await flush();
    host.neighbourhoods[0]?.answer.reject(resetRequired());
    await flush();
    host.answers[1]?.resolve(resolved('a2'));
    await flush();
    const refusal = resetRequired();
    host.neighbourhoods[1]?.answer.reject(refusal);
    await flush();
    expect(failed).toHaveBeenCalledWith(refusal);
    expect(host.asked).toHaveLength(2);
    expect(host.neighbourhoods).toHaveLength(2);
  });

  it('ends the read that is under way when it is cancelled, and never starts one that was cancelled while it waited for the authority', async () => {
    const host = window();
    const port = withCurrentAuthority(host.reads, host.client);
    const waiting = port.neighbourhood(around(named('widgets', 'w1')));
    waiting.then(undefined, () => undefined);
    await flush();
    waiting.cancel();
    host.answers[0]?.resolve(resolved('a1'));
    await flush();
    expect(host.neighbourhoods).toHaveLength(0);

    const under = port.neighbourhood(around(named('widgets', 'w2')));
    under.then(undefined, () => undefined);
    await flush();
    expect(host.neighbourhoods).toHaveLength(1);
    under.cancel();
    expect(host.neighbourhoods[0]?.answer.cancelled()).toBe(true);
  });

  it('refuses a resource of another provider than the connection serves the kind under, and reads nothing', async () => {
    const host = window();
    const port = withCurrentAuthority(host.reads, host.client);
    const failed = vi.fn();
    void port
      .neighbourhood(around(named('widgets', 'w1', 'another-plugin')))
      .then(undefined, failed);
    await flush();
    host.answers[0]?.resolve(resolved('current', PLUGIN));
    await flush();

    expect(host.neighbourhoods).toHaveLength(0);
    expect(failed).toHaveBeenCalledTimes(1);
    const refusal = parseAppError(failed.mock.calls[0]?.[0]);
    expect(refusal).toMatchObject({
      type: ErrorTypes.VALIDATION,
      code: 'INVALID_REQUEST',
      recovery: 'correctRequest',
    });

    // The refusal is the read's own: the host was asked nothing more, and a resource of the right provider reads with the authority that was kept.
    expect(host.asked).toHaveLength(1);
    void port.neighbourhood(around(named('widgets', 'w2')));
    await flush();
    expect(host.neighbourhoods[0]?.request.target.reference?.address).toMatchObject({
      provider: PLUGIN,
      authority: 'current',
      id: 'w2',
    });
  });

  it('forgets an authority whose resolution failed, and asks again for the next read', async () => {
    const host = window();
    const port = withCurrentAuthority(host.reads, host.client);
    const failed = vi.fn();
    void port.neighbourhood(around(named('widgets', 'w1'))).then(undefined, failed);
    await flush();
    const unreachable = new Error('The connection is not reachable.');
    host.answers[0]?.reject(unreachable);
    await flush();
    expect(failed).toHaveBeenCalledWith(unreachable);
    expect(host.asked).toHaveLength(1);

    void port.neighbourhood(around(named('widgets', 'w1')));
    await flush();
    expect(host.asked).toHaveLength(2);
  });
});
