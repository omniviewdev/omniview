import type { GraphChip } from '@omniviewdev/kit';
import type {
  MetricsObservationSnapshot,
  MetricsObservationSpec,
  ResourceMetricsCatalog,
  ResourceMetricsCatalogRequest,
} from '@omniviewdev/runtime/models';
import type { GraphSignalSubject } from '@omniviewdev/runtime/api';
import { addressKey } from '@omniviewdev/runtime/ui/v2';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import {
  GraphSignalObserver,
  type GraphSignalChoice,
  type GraphSignalThresholds,
} from './GraphSignalObserver';

// Keep the real demand, catalog and observation hooks. Only the host's catalog RPC and finite transport are replaced.
type Lease = {
  readonly spec: MetricsObservationSpec;
  readonly receive: (snapshot: MetricsObservationSnapshot) => void;
  readonly close: () => void;
};
const host = vi.hoisted(() => ({
  catalog:
    vi.fn<(request: ResourceMetricsCatalogRequest) => Promise<ResourceMetricsCatalog | null>>(),
  leases: [] as Lease[],
}));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/metric/servicewrapper',
  () => ({ GetResourceMetricsCatalog: host.catalog }),
);
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/metric/observationClient', () => ({
  observeMetrics(spec: MetricsObservationSpec, receive: Lease['receive']) {
    const close = vi.fn();
    host.leases.push({ spec, receive, close });
    return { close, refresh: vi.fn() };
  },
}));

const client = new QueryClient({
  defaultOptions: { queries: { retry: false, staleTime: Infinity, gcTime: Infinity } },
});
const onValues = vi.fn<(values: ReadonlyMap<string, readonly GraphChip[]>) => void>();
const onChoices = vi.fn<(choices: readonly GraphSignalChoice[]) => void>();
const latest = () => onValues.mock.lastCall?.[0];

function subject(id: string, connection = 'north', incarnation = 'original'): GraphSignalSubject {
  const address = {
    provider: 'stock',
    authority: 'tenant',
    type: 'widgets',
    scope: [{ dimension: 'zone', value: 'east' }],
    id,
  };
  return {
    id,
    resource: {
      pluginID: 'acme',
      route: { connection },
      reference: { address, incarnation },
      addressKey: addressKey(address)!,
    },
  };
}

function catalog(connection: string): ResourceMetricsCatalog {
  const descriptor = {
    name: 'Size',
    id: 'size',
    unit: 'bytes',
    shapes: ['current'],
    resource_key: 'widgets',
    description: '',
  };
  return {
    source: {
      plugin_id: 'acme',
      connection_id: connection,
      datasource_uid: '',
      datasource_kind: '',
      native: true,
    },
    metrics: [descriptor, { ...descriptor, id: 'trend', shapes: ['range'] }],
    max_targets: 2,
    max_sample_age: 10 * 1_000_000_000,
  };
}

function frame(
  lease: Lease,
  value: number,
  change: Partial<MetricsObservationSnapshot> = {},
): MetricsObservationSnapshot {
  const results = lease.spec.targets.map(({ token }) => ({
    resource_token: token,
    metric_id: 'size',
    value,
    status: 'ok',
    dimensions: {},
    points: [],
    window: 1 * 1_000_000_000,
    observed_at: new Date().toISOString(),
    identity_scope: 'name',
    message: '',
  }));
  return {
    client_token: 'session',
    generation: 1,
    sequence: 1,
    invalidated: false,
    fetching: false,
    error: '',
    domain_start: null,
    domain_end: null,
    catalog: catalog(lease.spec.owner_connection_id),
    data: { complete: true, warnings: [], results },
    ...change,
  };
}

function limit(subject: GraphSignalSubject, attentionAbove: number): GraphSignalThresholds {
  const hint = { fact: 'size', format: 'bytes', attentionAbove } as const;
  return new Map([[subject.id, { subject, metrics: new Map([[hint.fact, hint]]) }]]);
}

function draw(
  subjects: readonly GraphSignalSubject[],
  measures: readonly string[] | 'catalog' = 'catalog',
  enabled = true,
  thresholds?: GraphSignalThresholds,
) {
  return (
    <QueryClientProvider client={client}>
      <GraphSignalObserver
        subjects={subjects}
        measures={measures}
        enabled={enabled}
        thresholds={thresholds}
        onValues={onValues}
        onChoices={onChoices}
      />
    </QueryClientProvider>
  );
}

async function settle() {
  // First publish the viewport, then deliver the query client's catalog notification.
  await act(async () => {
    await vi.advanceTimersByTimeAsync(250);
  });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1);
  });
}

function deliver(lease: Lease, value: number, change?: Partial<MetricsObservationSnapshot>) {
  act(() => {
    lease.receive(frame(lease, value, change));
  });
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date('2026-12-10T10:00:00Z'));
  host.leases.length = 0;
  host.catalog
    .mockReset()
    .mockImplementation(async (request) => catalog(request.owner_connection_id));
  onValues.mockClear();
  onChoices.mockClear();
});

afterEach(() => {
  cleanup();
  client.clear();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

it('opens bounded current observations per route, combines concurrent answers and reuses unchanged chips', async () => {
  const members = [subject('a'), subject('b'), subject('c'), subject('d', 'south')];
  const { container, rerender, unmount } = render(draw(members));
  expect(container).toBeEmptyDOMElement();
  expect(host.catalog).not.toHaveBeenCalled();
  await settle();
  expect(host.catalog).toHaveBeenCalledTimes(2);
  expect(onChoices.mock.lastCall?.[0]).toEqual([{ id: 'size', name: 'Size' }]);
  expect(
    host.leases.map(({ spec }) => [spec.owner_connection_id, spec.targets.length]).sort(),
  ).toEqual([
    ['north', 1],
    ['north', 2],
    ['south', 1],
  ]);
  for (const { spec } of host.leases) {
    expect(spec).toMatchObject({
      owner_plugin_id: 'acme',
      resource_key: 'widgets',
      shape: 'current',
      metric_ids: ['size'],
    });
    expect(spec.interval_ms).toBeGreaterThan(0);
    for (const target of spec.targets) {
      const { resource } = members.find((member) => member.resource.addressKey === target.token)!;
      expect(target).toEqual({
        token: resource.addressKey,
        reference: resource.reference,
        route: resource.route,
      });
      expect(target.route.connection).toBe(spec.owner_connection_id);
    }
  }

  const south = host.leases.find(({ spec }) => spec.owner_connection_id === 'south')!;
  deliver(south, 1024);
  const original = latest()?.get('d');
  expect(original?.[0]?.text).toBe('1 KiB');
  for (const lease of host.leases) {
    if (lease !== south) {
      deliver(lease, 0);
    }
  }

  expect([...latest()!.keys()]).toEqual(['a', 'b', 'c', 'd']);
  expect(latest()?.get('a')?.[0]?.text).toBe('0 B');
  expect(latest()?.get('d')).toBe(original);
  const count = onValues.mock.calls.length;
  deliver(south, 1024, { sequence: 2 });
  rerender(draw([...members].reverse()));
  await settle();
  expect(onValues).toHaveBeenCalledTimes(count);
  expect(host.leases).toHaveLength(3);
  deliver(south, 0, { error: 'denied', data: null });
  expect([...latest()!.keys()]).toEqual(['a', 'b', 'c']);
  unmount();
  expect(latest()?.size).toBe(0);
  expect(onChoices.mock.lastCall?.[0]).toEqual([]);
  for (const lease of host.leases) {
    expect(lease.close).toHaveBeenCalledTimes(1);
  }
});

it('repaints tone changes even with the same text, without renewing demand or repainting identical declarations', async () => {
  const a = subject('a');
  const members = [a, subject('b')];
  const watch = (above: number) => draw(members, 'catalog', true, limit(a, above));
  const { rerender } = render(watch(1024));
  await settle();
  const lease = host.leases.at(0)!;
  expect(onValues).not.toHaveBeenCalled();
  deliver(lease, 1024);
  const chip = { id: 'signal:size', text: '1 KiB', tip: 'Size: 1 KiB' };
  expect(latest()?.get('a')).toEqual([chip]);
  const sibling = latest()?.get('b');
  deliver(lease, 1025, { sequence: 2 });
  expect(latest()?.get('a')).toEqual([{ ...chip, tone: 'warning' }]);
  expect(latest()?.get('b')).toBe(sibling);

  const paints = onValues.mock.calls.length;
  rerender(watch(1024));
  await settle();
  expect(onValues).toHaveBeenCalledTimes(paints);
  rerender(watch(1025));
  expect(latest()?.get('a')).toEqual([chip]);
  rerender(watch(0));
  expect(latest()?.get('a')?.[0]?.tone).toBe('warning');
  rerender(draw(members));
  expect(latest()?.get('a')).toEqual([chip]);
  expect(latest()?.get('b')).toBe(sibling);
  expect(host.catalog).toHaveBeenCalledTimes(1);
  expect(host.leases).toHaveLength(1);
  expect(lease.close).not.toHaveBeenCalled();
});

it('bounds combined choices by ID while each owner sees only the measures its own catalog serves', async () => {
  host.catalog.mockImplementation(async ({ owner_connection_id: connection }) => {
    const base = catalog(connection);
    const descriptor = base.metrics.at(0)!;
    const metrics = Array.from({ length: 32 }, (_, index) => ({
      ...descriptor,
      id: `${connection}.${31 - index}`,
    }));
    return { ...base, metrics };
  });
  render(draw([subject('a', 'south'), subject('b')]));
  await settle();
  const ids = onChoices.mock.lastCall?.[0].map(({ id }) => id);
  expect(ids).toEqual(Array.from({ length: 32 }, (_, index) => `north.${index}`).sort());
  expect(host.leases).toHaveLength(2);
  for (const { spec } of host.leases) {
    expect(spec.metric_ids).toEqual([
      `${spec.owner_connection_id}.0`,
      `${spec.owner_connection_id}.1`,
    ]);
  }
});

it('never transfers a threshold, answer or in-flight delivery to the same address through another connection', async () => {
  const a = subject('a');
  const limits = limit(a, 0);
  const { rerender } = render(draw([a], 'catalog', true, limits));
  await settle();
  const north = host.leases.at(0)!;
  deliver(north, 1024);
  expect(latest()?.get('a')?.[0]?.tone).toBe('warning');
  rerender(draw([subject('a', 'south')], 'catalog', true, limits));
  expect(latest()?.size).toBe(0);
  expect(north.close).toHaveBeenCalledTimes(1);
  await settle();
  const south = host.leases.at(1)!;
  expect(south.spec.targets[0]?.token).toBe(north.spec.targets[0]?.token);
  expect(south.spec.owner_connection_id).toBe('south');
  deliver(south, 2048);
  deliver(north, 4096);
  expect(latest()?.get('a')).toEqual([{ id: 'signal:size', text: '2 KiB', tip: 'Size: 2 KiB' }]);
});

it('drops an absent or replaced node immediately and ignores the retired lease after reuse of its key', async () => {
  const a = subject('a');
  const b = subject('b');
  const { rerender } = render(draw([a, b], ['size', 'trend', 'absent']));
  await settle();
  const old = host.leases.at(0)!;
  expect(old.spec.metric_ids).toEqual(['size']);
  deliver(old, 1024);
  rerender(draw([b], ['size']));
  expect([...latest()!.keys()]).toEqual(['b']);
  deliver(old, 2048);
  expect(latest()?.has('a')).toBe(false);
  const replacement = subject('b', 'north', 'new');
  rerender(draw([replacement], ['size']));
  expect(latest()?.size).toBe(0);
  await settle();
  expect(old.close).toHaveBeenCalledTimes(1);
  const next = host.leases.at(-1)!;
  expect(next.spec.targets[0]?.reference.incarnation).toBe('new');
  deliver(next, 3072);
  deliver(old, 4096);
  expect(latest()?.get('b')?.[0]?.text).toBe('3 KiB');
  act(() => {
    vi.advanceTimersByTime(10_001);
  });
  expect(latest()?.size).toBe(0);
  deliver(next, 5120);
  expect(latest()?.get('b')?.[0]?.text).toBe('5 KiB');
  deliver(next, 0, { invalidated: true, data: null, catalog: null });
  expect(latest()?.size).toBe(0);
});

it('revokes on hide, empty selection and inactive tab, and never accepts a delivery after release', async () => {
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
  const members = [subject('one')];
  const { rerender } = render(draw(members));
  await settle();
  expect(host.catalog).not.toHaveBeenCalled();
  for (const stop of ['hidden', 'empty', 'inactive', 'gone']) {
    visibility.mockReturnValue('visible');
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    rerender(draw(members));
    await settle();
    const lease = host.leases.at(-1)!;
    deliver(lease, 0);
    expect(latest()?.size).toBe(1);
    if (stop === 'hidden') {
      visibility.mockReturnValue('hidden');
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
    } else {
      rerender(
        draw(
          stop === 'gone' ? [] : members,
          stop === 'empty' ? [] : 'catalog',
          stop !== 'inactive',
        ),
      );
    }

    expect(lease.close).toHaveBeenCalledTimes(1);
    expect(latest()?.size).toBe(0);
    deliver(lease, 1024);
    await settle();
    expect(latest()?.size).toBe(0);
  }
});

it('never opens an observation from a denied, absent, unsupported or late catalog', async () => {
  const deferred = Promise.withResolvers<ResourceMetricsCatalog>();
  host.catalog
    .mockRejectedValueOnce(new Error('denied'))
    .mockResolvedValueOnce(null)
    .mockResolvedValueOnce(catalog('unsupported'))
    .mockReturnValueOnce(deferred.promise);
  const { rerender } = render(draw([subject('a', 'denied')]));
  await settle();
  rerender(draw([subject('b', 'missing')]));
  await settle();
  rerender(draw([subject('c', 'unsupported')], ['trend']));
  await settle();
  rerender(draw([subject('d', 'late')]));
  await settle();
  expect(host.catalog).toHaveBeenCalledTimes(4);
  rerender(draw([]));
  deferred.resolve(catalog('late'));
  await settle();
  expect(host.leases).toEqual([]);
});
