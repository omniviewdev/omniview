import { jsonToValue } from '@omniviewdev/runtime/ui/v1';
import { expect, it, vi } from 'vitest';
import type { ResourceReviewDraft } from '../../../packages/omniviewdev-runtime/src/resource/v2/review';
import { createNoticesStore } from '../../shell/core/notices';
import { createResourceReviews, reviewAddressMatches } from './resourceReview';

const draft: ResourceReviewDraft = {
  root: {
    owner: 'kubernetes', connection: 'test', viewId: 'live', viewGeneration: 'first:1', rowKey: 'fixture',
    reference: {
      address: { provider: 'kubernetes', authority: 'kind', type: 'k8s:/configmaps', scope: [{ dimension: 'namespace', value: 'test' }], id: 'fixture' },
      incarnation: 'uid',
    },
  },
  expectedRevision: '1', representation: { id: 'kubernetes.object.v1/v1', revision: 'v1' },
  input: jsonToValue({ data: { exact: 9007199254740995n, authored: 'draft' } }),
};

function scenario() {
  const reserved = Promise.withResolvers<void>();
  const started = Promise.withResolvers<void>();
  const reviewed = Promise.withResolvers<void>();
  const transport = {
    reserve: vi.fn(async (_reviewId: string) => reserved.promise),
    prepare: vi.fn(async (_encoded: string) => {
      started.resolve();
      return reviewed.promise;
    }),
    discard: vi.fn(async (_reviewId: string) => undefined),
  };
  const reviews = createResourceReviews(createNoticesStore(), transport);
  const signal = new AbortController();
  const refresh = vi.fn();
  let current = true;
  let observed: (() => void) | undefined;
  const origin = {
    current: () => current,
    onVisit: () => current,
    watch: (listener: () => void) => {
      observed = listener;
      return () => {
        observed = undefined;
      };
    },
    refresh,
  };
  const leave = () => {
    current = false;
    observed?.();
  };

  return { reviews, origin, reserved, started, reviewed, leave, transport, signal, refresh };
}

const nativeError = (code: string, status: number) => JSON.stringify({ type: 'resource.apply', title: 'Review failed', status, detail: '', code });

it('does not register the draft after withdrawal before the reservation acknowledgement', async () => {
  const { reviews, origin, reserved, transport, signal } = scenario();
  const result = reviews.open(origin, draft, signal.signal);
  signal.abort();
  expect(transport.discard).not.toHaveBeenCalled();
  reserved.resolve();
  await expect(result).resolves.toBe('cancelled');
  expect(transport.prepare).not.toHaveBeenCalled();
  expect(transport.discard).toHaveBeenCalledExactlyOnceWith(transport.reserve.mock.calls[0][0]);
});

it.each(['draft edit', 'visit or access withdrawal'] as const)('withdraws exactly one pending native review on %s', async reason => {
  const { reviews, origin, reserved, started, reviewed, leave, transport, signal, refresh } = scenario();
  const result = reviews.open(origin, draft, signal.signal);
  reserved.resolve();
  await started.promise;
  if (reason === 'draft edit') {
    signal.abort();
  } else {
    leave();
  }

  const id = transport.reserve.mock.calls[0][0];
  expect(transport.discard).toHaveBeenCalledExactlyOnceWith(id);
  expect(JSON.parse(transport.prepare.mock.calls[0][0])).toEqual({ prepare: { reviewId: id, ...draft } });
  reviewed.reject(nativeError('REVIEW_CANCELLED', 499));
  await expect(result).resolves.toBe('cancelled');
  expect(refresh).not.toHaveBeenCalled();
});

it.each([
  ['TIMEOUT', 408, 'timeout'],
  ['PROVIDER_ERROR', 502, 'unavailable'],
  ['INTERNAL', 500, 'unavailable'],
  ['CREDENTIAL_TARGET_MISMATCH', 424, 'unavailable'],
] as const)(
  'treats an explicit native %s as definite non-submission', async (code, status, expected) => {
    const { reviews, origin, reserved, started, reviewed, signal, refresh, transport } = scenario();
    const result = reviews.open(origin, draft, signal.signal);
    reserved.resolve();
    await started.promise;
    reviewed.reject(nativeError(code, status));
    await expect(result).resolves.toBe(expected);
    expect(refresh).not.toHaveBeenCalled();
    expect(transport.prepare).toHaveBeenCalledTimes(1);
    expect(transport.discard).toHaveBeenCalledExactlyOnceWith(transport.reserve.mock.calls[0][0]);
  },
);

it.each([new DOMException('Connection interrupted', 'AbortError'), nativeError('OUTCOME_UNKNOWN', 502)])(
  'refreshes without retrying an ambiguous submission', async error => {
    const { reviews, origin, reserved, started, reviewed, signal, refresh, transport } = scenario();
    const result = reviews.open(origin, draft, signal.signal);
    reserved.resolve();
    await started.promise;
    reviewed.reject(error);
    await expect(result).resolves.toBe('outcome-unknown');
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(transport.prepare).toHaveBeenCalledTimes(1);
  },
);

it('does not strand a window when an owner supplies a malformed signal', async () => {
  const { reviews, origin, reserved, reviewed, signal, transport, refresh } = scenario();
  await expect(reviews.open(origin, draft, Object.create(AbortSignal.prototype) as AbortSignal)).resolves.toBe('invalid');
  expect(transport.reserve).not.toHaveBeenCalled();
  const result = reviews.open(origin, draft, signal.signal);
  reserved.resolve();
  reviewed.resolve();
  await expect(result).resolves.toBe('applied');
  expect(refresh).toHaveBeenCalledTimes(1);
});

it('requires the declared resource type and both directions of exact scope equality', () => {
  const address = draft.root.reference.address;
  const staticRoute = { type: 'k8s:/configmaps', identity: { name: 'name', facets: ['namespace'] } };
  const dynamicRoute = { type: { param: 'type' }, identity: { name: 'name', facets: ['type', 'namespace'] } };
  const params = { name: 'fixture', namespace: 'test' };
  expect(reviewAddressMatches(address, staticRoute, params)).toBe(true);
  expect(reviewAddressMatches({ ...address, type: 'k8s:/services' }, staticRoute, params)).toBe(false);
  expect(reviewAddressMatches({ ...address, scope: [] }, staticRoute, params)).toBe(false);
  expect(reviewAddressMatches(address, staticRoute, { name: 'fixture' })).toBe(false);
  expect(reviewAddressMatches(address, dynamicRoute, { ...params, type: 'k8s:/configmaps' })).toBe(true);
  expect(reviewAddressMatches(address, dynamicRoute, { ...params, type: 'k8s:/services' })).toBe(false);
  expect(reviewAddressMatches(address, dynamicRoute, params)).toBe(false);
});
