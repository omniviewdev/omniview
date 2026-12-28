import { describe, expect, expectTypeOf, it, vi } from 'vitest';
import { classOf, type FailureClass } from '../errors/failureClass';
import {
  Coverage,
  Freshness,
  DataState as GeneratedDataState,
  Phase,
  Truncation,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/viewdata/models';
import type { DetailState } from '../../pages-v1/detailDefinition';
import type { ListSourceState } from '../../pages-v1/definition';
import {
  detailStateOf,
  failedState,
  idleState,
  listSourceStateOf,
  loadingState,
  ownState,
  type DataCoverage,
  type DataFreshness,
  type DataPhase,
  type DataState,
  type DataTruncation,
} from './state';
import { Class } from '../bindings/github.com/omniviewdev/omniview/backend/pkg/apperror/models';

const held: DataState = {
  phase: 'ready',
  freshness: 'live',
  coverage: 'complete',
  asOf: '2026-12-16T01:00:00Z',
  source: { owner: 'sessions', key: 'audience:digest' },
};
const failure = (phase: DataPhase, code = 'INTERNAL'): DataState => ({
  ...held,
  phase,
  freshness: 'stale',
  coverage: 'unknown',
  error: { code, class: classOf(code), message: 'Private upstream message.' },
});

// Each table lists every word of its kind: a word that the type gains, and no row for it, does not compile.
const PHASES: Record<DataPhase, true> = {
  idle: true,
  loading: true,
  ready: true,
  failed: true,
  denied: true,
  unavailable: true,
  'not-found': true,
  replaced: true,
};
const FRESHNESS: Record<DataFreshness, true> = { live: true, stale: true, paused: true };
const COVERAGE: Record<DataCoverage, true> = { complete: true, partial: true, unknown: true };
const TRUNCATION: Record<DataTruncation, true> = {
  limit: true,
  budget: true,
  reach: true,
  time: true,
};

const CLASSES: Record<FailureClass, string> = {
  denied: 'Access was denied',
  offline: 'Check the connection',
  retrying: 'Retry to load a fresh copy',
  busy: 'busy with other requests',
  invalid: 'Check the selected scope',
  internal: 'could not be read',
};

describe('the words of a state', () => {
  it('are the words the host tells, which the generated enums list', () => {
    const generated = (words: Record<string, string>) =>
      Object.values(words).filter(Boolean).sort();
    expect(Object.keys(PHASES).sort()).toEqual(generated(Phase));
    expect(Object.keys(FRESHNESS).sort()).toEqual(generated(Freshness));
    expect(Object.keys(COVERAGE).sort()).toEqual(generated(Coverage));
    expect(Object.keys(TRUNCATION).sort()).toEqual(generated(Truncation));
    expect(Object.keys(CLASSES).sort()).toEqual(generated(Class));
  });

  it("are what a state of the host's own model says, member for member", () => {
    expectTypeOf<GeneratedDataState['phase'] extends string ? true : false>().toEqualTypeOf<true>();
    expectTypeOf<keyof GeneratedDataState>().toEqualTypeOf<keyof DataState>();
  });
});

describe('the states the runtime makes itself', () => {
  it.each(['CANCELLED', 'CANCELED', 'canceled'])(
    'explains %s without exposing provider text',
    (code) => {
      const state = failure('failed', code);
      for (const page of [listSourceStateOf(state), detailStateOf(state)]) {
        expect(page).toMatchObject({
          kind: 'failed',
          message: 'The request was canceled. Retry to load this data.',
        });
      }
    },
  );

  it('never read as healthy: no coverage is known, and none is kept current', () => {
    const made = [
      loadingState,
      idleState,
      ownState('loading', held),
      ownState('idle', held),
      failedState('FORBIDDEN', held),
      failedState('UNAVAILABLE', held),
      failedState(undefined, held),
    ];
    for (const state of made) {
      expect(state.coverage, state.phase).toBe('unknown');
      expect(state.freshness, state.phase).toBe('stale');
    }

    expect(made.map((state) => state.phase)).toEqual([
      'loading',
      'idle',
      'loading',
      'idle',
      'denied',
      'unavailable',
      'failed',
    ]);
  });

  it('keep the owner and the key of the last state the host told, and the time it last confirmed the data, but for a denial, which tells nothing of what it withheld', () => {
    for (const state of [
      ownState('loading', held),
      failedState('UNAVAILABLE', held),
      failedState('SOMETHING_ELSE', held),
    ]) {
      expect(state).toMatchObject({ source: held.source, asOf: held.asOf });
    }

    expect(failedState('FORBIDDEN', held)).toMatchObject({ source: held.source });
    expect(failedState('FORBIDDEN', held).asOf).toBeUndefined();
    // What the host said before, a bound that cut the data short or a failure, is not said again by a state that waits for a new answer.
    expect(ownState('loading', { ...failure('failed'), truncated: 'limit' })).toEqual({
      phase: 'loading',
      freshness: 'stale',
      coverage: 'unknown',
      asOf: held.asOf,
      source: held.source,
    });
  });

  it('say beside that time how much of the answer there was, where it was known, and nothing of rows that were never confirmed', () => {
    const part: DataState = { ...held, coverage: 'partial' };
    for (const state of [
      ownState('loading', held),
      ownState('idle', held),
      failedState('UNAVAILABLE', held),
      ownState('loading', failedState('UNAVAILABLE', held)),
    ]) {
      expect(state.heldCoverage, state.phase).toBe('complete');
    }

    expect(ownState('loading', part).heldCoverage).toBe('partial');
    // An owner that read all it may and was cut by a bound holds only a part, which nothing but this would say once the bound is no longer told.
    for (const truncated of Object.keys(TRUNCATION) as DataTruncation[]) {
      const cut = ownState('loading', { ...held, truncated });
      expect(cut.heldCoverage, truncated).toBe('partial');
      expect(ownState('idle', cut).heldCoverage, truncated).toBe('partial');
    }

    expect(ownState('loading', { ...held, coverage: 'unknown' }).heldCoverage).toBeUndefined();
    expect(failedState('FORBIDDEN', held).heldCoverage).toBeUndefined();
    // The rows of a first read are part of a list, and no time dates them.
    const { asOf: _, ...first } = part;
    expect(ownState('loading', first).heldCoverage).toBeUndefined();
  });

  it('say what the host says for the codes that it maps to a denial and to an owner that cannot be reached, and call every other code a failure', () => {
    for (const code of [
      'FORBIDDEN',
      'PERMISSION_DENIED',
      'UNAUTHORIZED',
      'GRANT_DENIED',
      'DELEGATION_NOT_ACTIVE',
    ]) {
      expect(failedState(code), code).toMatchObject({
        phase: 'denied',
        error: { code, message: 'Access to this data was refused.' },
      });
    }

    for (const code of [
      'UNAVAILABLE',
      'CONNECTION_ERROR',
      'CONNECTION_NOT_STARTED',
      'OWNER_UNAVAILABLE',
      'TIMEOUT',
      'CERTIFICATE_ERROR',
    ]) {
      expect(failedState(code), code).toMatchObject({
        phase: 'unavailable',
        error: { code, message: 'This data cannot be reached right now.' },
      });
    }

    for (const code of ['INTERNAL', 'NOT_FOUND', 'sourceViewSyncFailed', 'anything']) {
      expect(failedState(code), code).toMatchObject({
        phase: 'failed',
        error: { code, message: 'This data could not be read.' },
      });
    }

    expect(failedState(undefined)).toMatchObject({ phase: 'failed', error: { code: 'INTERNAL' } });
  });

  it("tell the host's refusal of a binding as it wrote it, and the text of any other error never", () => {
    expect(
      failedState(
        'INVALID_REQUEST',
        loadingState,
        'Binding field "scope" is not defined for source "object".',
      ).error,
    ).toEqual({
      code: 'INVALID_REQUEST',
      class: 'invalid',
      message: 'Binding field "scope" is not defined for source "object".',
    });
    expect(
      failedState(
        'UNSUPPORTED',
        loadingState,
        'Binding field "source" has no arm that reads it yet.',
      ).error?.message,
    ).toBe('Binding field "source" has no arm that reads it yet.');
    expect(failedState('INVALID_REQUEST').error?.message).toBe('This data could not be read.');
    for (const code of ['UNAVAILABLE', 'FORBIDDEN', 'INTERNAL', 'PLUGIN_ERROR']) {
      expect(JSON.stringify(failedState(code, loadingState, 'token=abc123')), code).not.toContain(
        'abc123',
      );
    }
  });
});

it.each([
  ['sourceViewSyncFailed', 'could not finish syncing'],
  ['TIMEOUT', 'timed out'],
  ['CERTIFICATE_ERROR', 'certificate'],
  ['UNAUTHORIZED', 'Sign in again'],
  ['__proto__', 'could not be read'],
])('gives pages safe guidance for %s without echoing upstream details', (code, guidance) => {
  const traceId = '1234567890abcdef1234567890abcdef';
  const state = ownState('failed', held, {
    code,
    class: classOf(code),
    message: 'private message',
    reason: 'private reason',
    traceId,
  });
  for (const map of [listSourceStateOf, detailStateOf]) {
    const result = map(state);
    expect(result).toMatchObject({
      kind: 'failed',
      traceId,
      message: expect.stringContaining(guidance),
    });
    expect(JSON.stringify(result)).not.toContain('private');
  }
});

it('says the sentence of a reason before that of a busy host', () => {
  const state = ownState('failed', held, {
    code: 'RESOURCE_LIMIT',
    class: 'busy',
    message: 'private',
    reason: 'read_limit',
  });
  for (const map of [listSourceStateOf, detailStateOf]) {
    expect(map(state)).toMatchObject({
      kind: 'failed',
      message: 'This plugin has 16 reads open here, the most it may.',
    });
  }
});

describe('what a page tells of a failure whose code it has no sentence for', () => {
  it.each(Object.entries(CLASSES) as [FailureClass, string][])(
    'is the sentence of the class %s',
    (kind, sentence) => {
      const state = ownState(kind === 'denied' ? 'denied' : 'failed', held, {
        code: 'A_CODE_OF_TOMORROW',
        class: kind,
        message: 'private',
      });
      expect(listSourceStateOf(state)).toMatchObject({
        kind: 'failed',
        message: expect.stringContaining(sentence),
      });
    },
  );

  it('asks the person to change the request for a limit of one request, and never for a host that is busy', () => {
    const limit = (kind: FailureClass) =>
      listSourceStateOf(
        ownState('failed', held, { code: 'RESOURCE_LIMIT', class: kind, message: 'private' }),
      );
    expect(limit('invalid')).toMatchObject({
      message: expect.stringContaining('Choose a smaller scope'),
    });
    expect(limit('busy')).toMatchObject({
      message: 'Omniview is busy with other requests. Retry in a moment.',
    });
  });
});

describe('a state in the words of a list', () => {
  const retry = vi.fn();
  // Every phase has its row. `retry` is given where asking again can help: a denial is not one.
  const LIST: Record<DataPhase, ListSourceState> = {
    idle: { kind: 'loading' },
    loading: { kind: 'loading' },
    ready: { kind: 'ready' },
    failed: { kind: 'failed', message: 'This data could not be read.', retry },
    unavailable: { kind: 'failed', message: 'This data could not be read.', retry },
    denied: {
      kind: 'failed',
      message: 'Access was denied. Ask an administrator for read permission.',
    },
    // A list has no object to lose: these are failures of it.
    'not-found': { kind: 'failed', message: 'This data could not be read.', retry },
    replaced: { kind: 'failed', message: 'This data could not be read.', retry },
  };

  it.each(Object.keys(LIST) as DataPhase[])('says %s', (phase) => {
    const state =
      phase === 'failed' || phase === 'unavailable' || phase === 'denied'
        ? failure(phase)
        : { ...held, phase };
    expect(listSourceStateOf(state, retry)).toEqual(LIST[phase]);
  });

  it("draws a Retry for nothing when it is given none, and says ready of rows that are stale, partial or of unknown coverage, as the page's own `complete` says whether they are all there is", () => {
    expect(listSourceStateOf(failure('failed'))).toEqual({
      kind: 'failed',
      message: 'This data could not be read.',
    });
    expect(listSourceStateOf({ ...held, freshness: 'stale', coverage: 'partial' })).toEqual({
      kind: 'ready',
    });
    expect(listSourceStateOf({ ...held, coverage: 'unknown' })).toEqual({ kind: 'ready' });
  });

  it("is the page contract's own type", () => {
    expectTypeOf(listSourceStateOf).returns.toMatchTypeOf<ListSourceState>();
  });
});

describe('a state in the words of a detail page', () => {
  const retry = vi.fn();
  const DETAIL: Record<DataPhase, DetailState> = {
    idle: { kind: 'loading' },
    loading: { kind: 'loading' },
    ready: { kind: 'ready' },
    failed: { kind: 'failed', message: 'This data could not be read.', retry },
    unavailable: { kind: 'failed', message: 'This data could not be read.', retry },
    denied: {
      kind: 'denied',
      message: 'Access was denied. Ask an administrator for read permission.',
    },
    'not-found': { kind: 'not-found' },
    // The address exists, but another object has it: the one that the page names is gone.
    replaced: { kind: 'not-found', message: 'Another object has taken its place.' },
  };

  it.each(Object.keys(DETAIL) as DataPhase[])('says %s', (phase) => {
    const state =
      phase === 'failed' || phase === 'unavailable' || phase === 'denied'
        ? failure(phase)
        : { ...held, phase };
    expect(detailStateOf(state, retry)).toEqual(DETAIL[phase]);
  });

  it('gives a failure its sentence when the state has none, and draws a Retry for nothing when it is given none', () => {
    expect(detailStateOf({ ...held, phase: 'failed' })).toEqual({
      kind: 'failed',
      message: 'This data could not be read.',
    });
    expect(detailStateOf(failure('unavailable'))).toEqual({
      kind: 'failed',
      message: 'This data could not be read.',
    });
  });

  it("is the page contract's own type", () => {
    expectTypeOf(detailStateOf).returns.toMatchTypeOf<DetailState>();
  });
});
