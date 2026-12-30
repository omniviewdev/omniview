import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import type { DataState } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { info, neighbourhood, node, recording } from '../../../graph/testing';
import { activity } from '../../../shell/activity';
import {
  problemOf,
  RESET_WAIT_MS,
  useRelationships,
  type Relationship,
  type RelationshipsRequest,
} from './read';
import { createRefreshes } from './refreshes';
import { createBindingDouble, createPortDouble, link, REQUEST, stateOf } from './testing';

// How the Relationships section reads, apart from how it looks: what the state of its binding comes to (nothing drawn, hidden, failed with or without a Retry, ready), what it asks again and when, and what it holds no longer. `useGraphBinding` is a double that
// says what each test says; the host's side of a binding (its watch, its reads, the far connections that links reach) is tested at the host.

const hub = vi.hoisted(() => ({ use: undefined as unknown as (binding: unknown) => unknown }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeApi>()),
  useGraphBinding: (binding: unknown) => hub.use(binding),
}));

const TWO = neighbourhood(
  [node('widgets', 'alpha', 0), node('gadgets', 'g', 1), node('gadgets', 'h', 1)],
  [link(0, 1, 'uses'), link(0, 2, 'uses')],
);
const GONE = stateOf({ phase: 'not-found', freshness: 'stale', coverage: 'unknown' });
const NAMED: RelationshipsRequest = {
  ...REQUEST,
  reference: { ...REQUEST.reference, incarnation: 'old' },
};

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

/** Reads an object over a binding that says `answer` in `state`, once what is asked at once has answered. */
async function read(
  answer: GraphNeighbourhood | undefined,
  state: DataState = stateOf(),
  request: RelationshipsRequest = REQUEST,
) {
  const binding = createBindingDouble(answer, state);
  hub.use = binding.use as (binding: unknown) => unknown;
  const double = createPortDouble();
  const refreshes = createRefreshes();
  const view = renderHook(() => useRelationships(double.port, request, refreshes));
  await act(async () => undefined);
  return {
    ...double,
    binding,
    refreshes,
    view,
    state: (): Relationship['state'] => view.result.current.state,
  };
}

describe('what a failed binding comes to', () => {
  it.each([
    ['INVALID_REQUEST', 'failed', false],
    ['UNSUPPORTED', 'failed', false],
    ['FORBIDDEN', 'denied', false],
    ['UNAUTHORIZED', 'denied', false],
    ['UNAVAILABLE', 'unavailable', true],
    ['NOT_FOUND', 'failed', true],
    ['RESET_REQUIRED', 'failed', true],
    ['RESOURCE_LIMIT', 'failed', true],
    ['INTERNAL', 'failed', true],
    ['', 'failed', true],
  ] as const)(
    'says a %s of a binding that is %s as one that asking again %s change',
    (code, phase, retry) => {
      expect(
        problemOf(stateOf({ phase, error: { code, class: 'internal', message: 'It failed.' } }))
          .retry,
      ).toBe(retry);
    },
  );

  it("says the host's sentence as one line, and cut", () => {
    const problem = problemOf(
      stateOf({
        phase: 'failed',
        error: {
          code: 'INTERNAL',
          class: 'internal',
          message: `It failed\n\u001b[31mbadly\u001b[0m ${'x'.repeat(400)}`,
        },
      }),
    );

    expect(problem.detail).not.toContain('\n');
    expect(problem.detail).not.toContain('\u001b');
    expect(problem.detail.startsWith('It failed badly xxx')).toBe(true);
    expect(problem.detail.length).toBeLessThanOrEqual(300);
  });
});

describe('what the section says', () => {
  it('shares recording progress across readers and closes the task on the final update', async () => {
    const first = await read(TWO);
    const second = await read(TWO);
    const starting = info({
      recording: recording({
        types: [
          { type: 'widgets', state: 'starting', partial: false },
          { type: 'gadgets', state: 'recording', partial: false },
        ],
      }),
    });
    await act(async () => {
      first.binding.sayInfo(starting);
      second.binding.sayInfo(starting);
    });
    expect(activity.getSnapshot().running).toMatchObject([{ completed: 1, total: 2 }]);
    first.view.unmount();
    expect(activity.getSnapshot().count).toBe(1);
    await act(async () => {
      second.binding.sayInfo(info({ recording: recording() }));
    });
    expect(activity.getSnapshot().count).toBe(0);
    expect(activity.getSnapshot().recent[0]).toMatchObject({
      outcome: 'done',
      detail: expect.stringContaining('2 recording'),
    });
  });

  it('distinguishes the requested one-hop boundary from a cut within the answer', async () => {
    await read({ ...TWO, truncation: { truncated: true, causes: ['depth'] } });
    expect(activity.getSnapshot().recent[0]?.detail).toBe('3 nodes · 2 edges · complete coverage');
    await read({ ...TWO, truncation: { truncated: true, causes: ['depth', 'nodes'] } });
    expect(activity.getSnapshot().recent[0]?.detail).toBe('3 nodes · 2 edges · Node limit');
  });

  it('records a read of a kind outside the graph as done, not as failed', async () => {
    const drawn = await read(undefined, stateOf({ phase: 'loading' }));
    await act(async () => {
      drawn.binding.say(
        undefined,
        stateOf({
          phase: 'unavailable',
          error: {
            code: 'UNSUPPORTED',
            class: 'invalid',
            reason: 'outside_graph',
            message: 'This data could not be read.',
          },
        }),
      );
    });
    expect(activity.getSnapshot().recent[0]).toMatchObject({
      outcome: 'done',
      detail: 'Omniview has no live relationships for this kind.',
    });
    expect(activity.getSnapshot().count).toBe(0);
  });

  it('records a graph failure category, not the resource or error payload', async () => {
    const drawn = await read(undefined, stateOf({ phase: 'loading' }));
    expect(activity.getSnapshot().running[0]?.stage).toBe('Reading graph neighbourhood');
    await act(async () => {
      drawn.binding.say(
        undefined,
        stateOf({
          phase: 'unavailable',
          source: { owner: 'graph', key: `private/${'a'.repeat(52)}abcdef123456` },
          error: {
            code: 'TIMEOUT',
            class: 'offline',
            reason: 'population_wait',
            message: 'private text',
          },
        }),
      );
    });
    expect(activity.getSnapshot().recent[0]).toMatchObject({
      outcome: 'failed',
      detail: 'Graph neighbourhood · TIMEOUT · population_wait · abcdef123456',
    });
    expect(activity.getSnapshot().count).toBe(0);
  });

  it('is loading until the binding has answered, and ready with the relationships it says', async () => {
    const loading = await read(
      undefined,
      stateOf({ phase: 'loading', freshness: 'stale', coverage: 'unknown' }),
    );
    expect(loading.state()).toEqual({ kind: 'loading' });
    cleanup();

    const ready = await read(TWO);
    const state = ready.state();
    expect(state.kind).toBe('ready');
    expect(state.kind === 'ready' && state.relationships.visible).toBe(true);
    expect(ready.view.result.current.live).toBe(true);
  });

  it('is not live when the host does not keep the answer current, however it was read', async () => {
    const stale = await read(TWO, stateOf({ freshness: 'stale' }));
    expect(stale.view.result.current.live).toBe(false);
    cleanup();

    const paused = await read(TWO, stateOf({ freshness: 'paused' }));
    expect(paused.view.result.current.live).toBe(false);
  });

  it('is hidden for an object that is not found when its reference names an incarnation, and for one that was replaced, and a Retry is offered for neither', async () => {
    const named = await read(undefined, GONE, NAMED);
    expect(named.state()).toEqual({ kind: 'missing' });
    cleanup();

    const replaced = await read(
      undefined,
      stateOf({ phase: 'replaced', freshness: 'stale', coverage: 'unknown' }),
    );
    expect(replaced.state()).toEqual({ kind: 'missing' });
  });

  it('is a failure with a Retry for an object that is not found when its reference names no incarnation: another read may find it', async () => {
    const found = await read(undefined, GONE);
    const state = found.state();

    expect(state.kind).toBe('failed');
    expect(state.kind === 'failed' && state.problem).toMatchObject({
      code: 'NOT_FOUND',
      retry: true,
    });
  });

  it("is a failure with the host's sentence for a failed read, and a Retry only where asking again can change the answer", async () => {
    const refused = await read(
      undefined,
      stateOf({
        phase: 'failed',
        freshness: 'stale',
        coverage: 'unknown',
        error: {
          code: 'INVALID_REQUEST',
          class: 'invalid',
          message: 'Name a plugin and a connection together, or neither.',
        },
      }),
    );
    const refusal = refused.state();
    expect(refusal.kind === 'failed' && refusal.problem).toEqual({
      code: 'INVALID_REQUEST',
      detail: 'Name a plugin and a connection together, or neither.',
      retry: false,
    });
    cleanup();

    const down = await read(
      undefined,
      stateOf({
        phase: 'unavailable',
        freshness: 'stale',
        coverage: 'unknown',
        error: {
          code: 'UNAVAILABLE',
          class: 'offline',
          message: 'The connection is not connected.',
        },
      }),
    );
    const outage = down.state();
    expect(outage.kind === 'failed' && outage.problem).toEqual({
      code: 'UNAVAILABLE',
      detail: 'The connection is not connected.',
      retry: true,
    });
  });

  describe('a reset', () => {
    const RESET = stateOf({
      phase: 'failed',
      freshness: 'stale',
      coverage: 'unknown',
      error: {
        code: 'RESET_REQUIRED',
        class: 'retrying',
        message: 'The connection changed while it was read.',
      },
    });

    it('is asked again once with the authority that is current, and is no failure when that answers', async () => {
      const opening = await read(undefined, RESET);
      expect(opening.state()).toEqual({ kind: 'loading' });
      expect(opening.binding.refreshed()).toBe(1);
      expect(opening.bound).toHaveLength(2);
      expect(activity.getSnapshot().count).toBe(1);

      await act(async () => {
        opening.binding.say(TWO, stateOf());
      });
      expect(opening.state().kind).toBe('ready');
      expect(activity.getSnapshot().recent[0]).toMatchObject({ outcome: 'done' });
    });

    it('leaves the answer that is drawn, and says it is not live', async () => {
      const drawn = await read(TWO);
      await act(async () => {
        drawn.binding.sayState(RESET);
      });
      expect(drawn.state()).toMatchObject({ kind: 'ready', graph: { answer: TWO } });
      expect(drawn.view.result.current.live).toBe(false);
    });

    it('leaves the answer that is drawn while the view of another authority is read, and until the host says how that ended', async () => {
      vi.useFakeTimers();
      const drawn = await read(TWO);
      await act(async () => {
        drawn.binding.sayState(RESET);
      });
      // Another authority is another binding: its view begins with no answer.
      await act(async () => {
        drawn.binding.say(undefined, stateOf({ phase: 'loading' }));
      });
      await act(async () => {
        vi.advanceTimersByTime(RESET_WAIT_MS * 2);
      });
      expect(drawn.state()).toMatchObject({ kind: 'ready', graph: { answer: TWO } });
      expect(drawn.view.result.current.live).toBe(false);

      await act(async () => {
        drawn.binding.say(undefined, RESET);
      });
      expect(drawn.state()).toMatchObject({ kind: 'failed', problem: { code: 'RESET_REQUIRED' } });
    });

    it('leaves the answer that is drawn where the view of the other authority is reset too, until the wait ends', async () => {
      vi.useFakeTimers();
      const drawn = await read(TWO);
      await act(async () => {
        drawn.binding.sayState(RESET);
      });
      await act(async () => {
        drawn.binding.say(undefined, stateOf({ phase: 'loading' }));
      });
      await act(async () => {
        drawn.binding.say(undefined, RESET);
      });
      expect(drawn.state()).toMatchObject({ kind: 'ready', graph: { answer: TWO } });
      await act(async () => {
        vi.advanceTimersByTime(RESET_WAIT_MS);
      });
      expect(drawn.state()).toMatchObject({ kind: 'failed', problem: { code: 'RESET_REQUIRED' } });
    });

    it.each(['denied', 'not-found', 'replaced'] as const)(
      'draws nothing of the answer before once the host says %s, nor while the next view is read',
      async (phase) => {
        const drawn = await read(TWO);
        await act(async () => {
          drawn.binding.sayState(RESET);
        });
        await act(async () => {
          drawn.binding.say(undefined, stateOf({ phase }));
        });
        expect(drawn.state().kind).not.toBe('ready');
        await act(async () => {
          drawn.binding.say(undefined, stateOf({ phase: 'loading' }));
        });
        expect(drawn.state()).toEqual({ kind: 'loading' });
      },
    );

    it('does not put a failed ask for the authority in the place of what the binding says, and asks for no names', async () => {
      const drawn = await read(TWO);
      const names = drawn.named();
      // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
      vi.spyOn(drawn.port, 'binding').mockImplementationOnce(() =>
        Object.assign(Promise.reject(new Error('gone')), { cancel: () => undefined }),
      );
      await act(async () => {
        drawn.binding.sayState(RESET);
      });
      expect(drawn.state().kind).toBe('ready');
      await act(async () => {
        drawn.binding.say(TWO, stateOf());
      });
      expect(drawn.state().kind).toBe('ready');
      expect(drawn.view.result.current.live).toBe(true);
      expect(drawn.named()).toBe(names);
    });

    it('tells a failed ask for the authority that also stood for a change of the links', async () => {
      const drawn = await read(TWO);
      const { promise } = Promise.withResolvers<never>();
      vi.spyOn(drawn.port, 'binding')
        // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
        .mockImplementationOnce(() => Object.assign(promise, { cancel: () => undefined }))
        // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
        .mockImplementationOnce(() =>
          Object.assign(Promise.reject(new Error('gone')), { cancel: () => undefined }),
        );
      await act(async () => {
        drawn.turnWeak(true);
      });
      await act(async () => {
        drawn.binding.sayState(RESET);
      });
      expect(drawn.state()).toMatchObject({
        kind: 'failed',
        problem: { code: 'AUTHORITY_RESOLUTION', retry: true },
      });
    });

    it('is said as a failure with a Retry when the wait ends, though the host tells the same failure to nobody, and is not asked for in a loop', async () => {
      vi.useFakeTimers();
      const stuck = await read(undefined, RESET);
      await act(async () => {
        vi.advanceTimersByTime(RESET_WAIT_MS - 1);
      });
      expect(stuck.state()).toEqual({ kind: 'loading' });

      await act(async () => {
        vi.advanceTimersByTime(1);
      });
      expect(stuck.state()).toMatchObject({
        kind: 'failed',
        busy: false,
        problem: { code: 'RESET_REQUIRED', retry: true },
      });
      expect(activity.getSnapshot().recent[0]).toMatchObject({
        outcome: 'failed',
        detail: expect.stringContaining('RESET_REQUIRED'),
      });

      await act(async () => {
        stuck.binding.sayState(stateOf({ phase: 'loading' }));
      });
      await act(async () => {
        stuck.binding.sayState(RESET);
      });
      expect(stuck.state().kind).toBe('failed');
      expect(stuck.binding.refreshed()).toBe(1);
    });
  });

  it('is a failure that a Retry reads again, and busy until the host has taken the request', async () => {
    const failed = await read(
      undefined,
      stateOf({
        phase: 'failed',
        freshness: 'stale',
        coverage: 'unknown',
        error: { code: 'INTERNAL', class: 'internal', message: 'The read failed.' },
      }),
    );
    expect(failed.state()).toMatchObject({ kind: 'failed', busy: false });

    const taken = failed.binding.holdRefresh();
    await act(async () => {
      failed.view.result.current.refresh();
    });
    expect(failed.binding.refreshed()).toBe(1);
    expect(failed.bound).toHaveLength(2);
    expect(failed.state()).toMatchObject({ kind: 'failed', busy: true });

    await act(async () => {
      taken();
    });
    expect(failed.state()).toMatchObject({ kind: 'failed', busy: false });
  });
});

describe('what it asks again', () => {
  it("asks the host to read again, and the plugin for its names, when the page's Refresh is asked, and no longer once it is gone", async () => {
    const drawn = await read(TWO);
    expect(drawn.named()).toBe(1);

    await act(async () => {
      drawn.refreshes.ask();
    });
    expect(drawn.binding.refreshed()).toBe(1);
    expect(drawn.named()).toBe(2);

    drawn.view.unmount();
    await act(async () => {
      drawn.refreshes.ask();
    });
    expect(drawn.binding.refreshed()).toBe(1);
    expect(drawn.named()).toBe(2);
  });

  it('asks the plugin for its names again when what the host records of the connection changes, and only then', async () => {
    const drawn = await read(TWO);
    const recorded = recording();

    await act(async () => {
      drawn.binding.sayInfo(info({ recording: recorded }));
    });
    expect(drawn.named(), 'the first thing the host says is what is recorded now').toBe(1);

    await act(async () => {
      drawn.binding.sayInfo(
        info({
          recording: recording(),
          usage: { fileBytes: 5, logBytes: 0, usedBytes: 5, freeBytes: 0, historyStart: '' },
        }),
      );
    });
    expect(drawn.named(), 'another answer that records the same').toBe(1);

    await act(async () => {
      drawn.binding.sayInfo(info({ recording: recording({ connected: false }) }));
    });
    expect(drawn.named()).toBe(2);

    await act(async () => {
      drawn.binding.sayInfo(info({ recording: undefined }));
    });
    expect(drawn.named(), 'a connection that is not recorded at all is another change').toBe(3);
    expect(
      drawn.binding.refreshed(),
      'the names are asked again, and the answer is not read again',
    ).toBe(0);
  });

  it('does not reload the catalog for each type that finishes starting', async () => {
    const drawn = await read(TWO);
    const current = recording();
    await act(async () => {
      drawn.binding.sayInfo(
        info({
          recording: recording({
            types: current.types.map((type) => ({ ...type, state: 'starting' })),
          }),
        }),
      );
    });
    await act(async () => {
      drawn.binding.sayInfo(info({ recording: current }));
    });
    expect(drawn.named()).toBe(1);
    await act(async () => {
      drawn.binding.sayInfo(info({ recording: recording({ types: current.types.slice(1) }) }));
    });
    expect(drawn.named()).toBe(2);
  });

  it('binds what the hub says of the connection by the plugin and the connection, and the neighbourhood of the object, once each', async () => {
    const drawn = await read(TWO);

    expect(drawn.binding.infos).toEqual([{ pluginID: 'acme', route: { connection: 'north' } }]);
    expect(drawn.binding.asked).toEqual([
      {
        target: { pluginID: 'acme', route: { connection: 'north' }, reference: REQUEST.reference },
        up: 1,
        down: 1,
        links: 'strong',
      },
    ]);
  });
});
