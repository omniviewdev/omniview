import { act, renderHook } from '@testing-library/react';
import type { GraphBinding } from '@omniviewdev/runtime/api';
import type { GraphHistoryInfo } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { REFERENCE, createBindingDouble, stateOf } from '../plugins/host/relationships/testing';
import { LIVE_STATE, LOADING_STATE, NO_CHANGES, createGraphDouble } from './graphDouble';

// What the doubles of the host's graph arm report as the `generation` of a binding: the runtime's own rule, for each binding, from what a test says.

/** Says something to a double, inside `act`, as the host tells a page. */
const said = <Args extends unknown[]>(say: (...args: Args) => void, ...args: Args): void => {
  act(() => {
    say(...args);
  });
};

const info = (over: Partial<GraphHistoryInfo> = {}): GraphHistoryInfo => ({
  available: true,
  usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' },
  size: { usedBytes: 0, capBytes: 0, overCap: false },
  historyStart: '',
  settings: [],
  neighbourhoodDepth: 1,
  promptness: 'live',
  skipped: [],
  ...over,
});
const infoOf = (id: string): GraphBinding => ({
  source: 'graph',
  read: 'info',
  request: { pluginID: id },
});
const FEED: GraphBinding = { source: 'graph', read: 'changes', request: {} };
const NEIGHBOURHOOD: GraphBinding = {
  source: 'graph',
  read: 'neighbourhood',
  request: { target: { pluginID: 'acme', route: { connection: 'north' }, reference: REFERENCE } },
};
const GONE = {
  ...LIVE_STATE,
  phase: 'not-found',
  freshness: 'stale',
  coverage: 'unknown',
} as const;
const REPLACED = {
  ...LIVE_STATE,
  phase: 'replaced',
  freshness: 'stale',
  coverage: 'unknown',
} as const;

describe('the generation that the graph double reports', () => {
  it('is 0 until the test says, counts an answer that differs, and not an equal answer while steadily ready, a status alone, or one that is withheld', () => {
    const { bindings } = createGraphDouble();
    const view = renderHook(() => bindings.use(infoOf('acme')));
    expect(view.result.current.generation).toBe(0);
    said(bindings.say, 'info', info());
    expect(view.result.current.generation).toBe(1);
    said(bindings.say, 'info', info());
    expect(view.result.current.generation, 'an equal answer while steadily ready').toBe(1);
    said(bindings.status, 'info', REPLACED);
    said(bindings.status, 'info', LIVE_STATE);
    expect(view.result.current.generation, 'a status alone').toBe(1);
    said(bindings.say, 'info', info());
    expect(view.result.current.generation, 'an equal answer after a state that was not ready').toBe(
      2,
    );
    said(bindings.say, 'info', info({ neighbourhoodDepth: 2 }));
    expect(view.result.current.generation).toBe(3);
    said(bindings.say, 'info', info({ neighbourhoodDepth: 3 }), GONE);
    expect(view.result.current.generation, 'an answer that the state withholds').toBe(3);
  });

  it('is counted for each binding: what is said of another read or of a binding that `matches` leaves out does not count', () => {
    const { bindings } = createGraphDouble();
    const acme = renderHook(() => bindings.use(infoOf('acme')));
    const other = renderHook(() => bindings.use(infoOf('other')));
    const feed = renderHook(() => bindings.use(FEED));
    const isAcme = (binding: GraphBinding): boolean =>
      binding.read === 'info' && binding.request.pluginID === 'acme';
    said(bindings.say, 'info', info({ neighbourhoodDepth: 2 }), LIVE_STATE, isAcme);
    expect([
      acme.result.current.generation,
      other.result.current.generation,
      feed.result.current.generation,
    ]).toEqual([1, 0, 0]);
    said(bindings.say, 'info', info({ neighbourhoodDepth: 3 }));
    expect([
      acme.result.current.generation,
      other.result.current.generation,
      feed.result.current.generation,
    ]).toEqual([2, 1, 0]);
    said(bindings.more);
    expect([
      acme.result.current.generation,
      other.result.current.generation,
      feed.result.current.generation,
    ]).toEqual([2, 1, 1]);
  });

  it('counts a binding that is bound after the host answered as having its first answer, and a feed that is told from its start again as a new delivery', () => {
    const { bindings } = createGraphDouble();
    said(bindings.feed, NO_CHANGES);
    const feed = renderHook(() => bindings.use(FEED));
    expect(feed.result.current.generation).toBe(1);
    said(bindings.feed, NO_CHANGES);
    expect(feed.result.current.generation, 'the same page again while steadily ready').toBe(1);
    said(bindings.reset);
    expect(
      feed.result.current.generation,
      'a page that is read again is a delivery, equal as it is',
    ).toBe(2);
  });

  it('keeps what a binding holds through a status that is not ready', () => {
    const { bindings } = createGraphDouble();
    const view = renderHook(() => bindings.use(infoOf('acme')));
    said(bindings.say, 'info', info());
    said(bindings.status, 'info', LOADING_STATE);
    expect(view.result.current.state.phase).toBe('loading');
    expect(view.result.current.data).toEqual(info());
    expect(view.result.current.generation).toBe(1);
  });
});

describe('what the graph double tells a page, as the runtime does', () => {
  const DENIED = {
    ...LIVE_STATE,
    phase: 'denied',
    freshness: 'stale',
    coverage: 'unknown',
  } as const;

  it('gives the object it held for an equal answer and draws nothing, and draws once for a different one', () => {
    const { bindings } = createGraphDouble();
    let draws = 0;
    const view = renderHook(() => {
      draws += 1;
      return bindings.use(infoOf('acme'));
    });
    said(bindings.say, 'info', info());
    const held = view.result.current.data;
    const drawn = draws;
    said(bindings.say, 'info', info(), { ...LIVE_STATE });
    said(bindings.status, 'info', { ...LIVE_STATE });
    expect(draws, 'an equal answer and an equal status draw nothing').toBe(drawn);
    expect(view.result.current.data).toBe(held);
    said(bindings.say, 'info', info({ neighbourhoodDepth: 2 }));
    expect(draws).toBe(drawn + 1);
  });

  it('draws nothing for an equal status followed by an equal answer, and keeps the generation', () => {
    const { bindings } = createGraphDouble();
    let draws = 0;
    const view = renderHook(() => {
      draws += 1;
      return bindings.use(infoOf('acme'));
    });
    said(bindings.say, 'info', info());
    const drawn = draws;
    const generation = view.result.current.generation;
    said(bindings.status, 'info', { ...LIVE_STATE });
    said(bindings.say, 'info', info());
    expect(draws).toBe(drawn);
    expect(view.result.current.generation).toBe(generation);
  });

  it('clears what a binding holds for a denial, or a subject that is gone, told as an answer or as a status, and a later `ready` does not bring it back', () => {
    const { bindings } = createGraphDouble();
    const view = renderHook(() => bindings.use(infoOf('acme')));
    said(bindings.say, 'info', info());
    said(bindings.status, 'info', DENIED);
    expect(view.result.current.data).toBeUndefined();
    said(bindings.status, 'info', LIVE_STATE);
    expect(view.result.current.data, 'a status alone does not bring it back').toBeUndefined();
    said(bindings.say, 'info', info());
    said(bindings.say, 'info', info({ neighbourhoodDepth: 2 }), GONE);
    expect(view.result.current.data).toBeUndefined();
  });
});

describe('the generation that the relationships double reports', () => {
  const neighbourhood = (nodes: number) => ({
    nodes: Array.from({ length: nodes }, (_, index) => ({ id: index })),
  });

  it('gives the object it held for an equal answer and draws nothing, and clears the data for a denial told as a status', () => {
    const double = createBindingDouble(neighbourhood(1) as never);
    let draws = 0;
    const view = renderHook(() => {
      draws += 1;
      return double.use(NEIGHBOURHOOD);
    });
    const held = view.result.current.data;
    const drawn = draws;
    said(double.say, neighbourhood(1) as never);
    said(double.sayState, stateOf());
    expect(draws).toBe(drawn);
    expect(view.result.current.data).toBe(held);
    said(double.sayState, stateOf({ phase: 'denied', freshness: 'stale' }));
    expect(view.result.current.data).toBeUndefined();
    said(double.sayState, stateOf());
    expect(view.result.current.data, 'a status alone does not bring it back').toBeUndefined();
  });

  it('moves as the runtime does: for an answer that differs or follows a state that was not ready, and not for a status alone or an answer that is withheld', () => {
    const double = createBindingDouble(neighbourhood(1) as never);
    const view = renderHook(() => double.use(NEIGHBOURHOOD));
    expect(view.result.current.generation).toBe(1);
    said(double.say, neighbourhood(1) as never);
    expect(view.result.current.generation, 'an equal answer while steadily ready').toBe(1);
    said(double.say, neighbourhood(2) as never);
    expect(view.result.current.generation).toBe(2);
    said(double.sayState, stateOf({ phase: 'replaced', freshness: 'stale' }));
    said(double.sayState, stateOf());
    expect(view.result.current.generation, 'a status alone').toBe(2);
    said(double.say, neighbourhood(2) as never);
    expect(view.result.current.generation, 'an equal answer after a state that was not ready').toBe(
      3,
    );
    said(double.say, undefined, stateOf({ phase: 'denied', freshness: 'stale' }));
    expect(view.result.current.generation, 'an answer that is withheld').toBe(3);
  });
});
