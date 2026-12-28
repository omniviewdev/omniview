import type {
  GraphSignalSubject,
  MetricCatalog,
  PreparedMetricResult,
} from '@omniviewdev/runtime/api';
import { addressKey, type GraphChipHint } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import {
  graphSignalGroups,
  graphSignalPlan,
  graphSignalValues,
  visibleSignalSubjects,
  type GraphSignalThresholds,
} from './graphSignalValues';

function subject(
  id: string,
  owner = 'acme',
  connection = 'north',
  type = 'widgets',
): GraphSignalSubject {
  const address = {
    provider: 'inventory',
    authority: 'tenant',
    type,
    scope: [{ dimension: 'zone', value: 'east' }],
    id,
  };
  return {
    id: `card:${id}`,
    resource: {
      pluginID: owner,
      route: { connection },
      addressKey: addressKey(address)!,
      reference: { address, incarnation: `birth:${id}` },
    },
  };
}

const native = {
  plugin_id: 'acme',
  connection_id: 'north',
  datasource_uid: '',
  datasource_kind: '',
  native: true,
};
const external = {
  plugin_id: 'meters',
  connection_id: 'readings',
  datasource_uid: '1',
  datasource_kind: 'series',
};
const size: MetricCatalog['metrics'][number] = {
  id: 'size',
  name: 'Size',
  unit: 'bytes',
  resource_key: 'widgets',
  description: '',
  shapes: ['current', 'range'],
};
const rate: MetricCatalog['metrics'][number] = {
  ...size,
  id: 'rate',
  name: 'Rate',
  unit: 'count_per_second',
  source: external,
};
const catalog: MetricCatalog = {
  source: native,
  metrics: [size, rate],
  max_targets: 2,
  max_sample_age: 60_000_000_000,
};
const first = subject('one');
const second = subject('two');
const group = graphSignalGroups([first, second]).at(0)!;
const batch = graphSignalPlan(group, catalog, ['rate', 'size']).batches.at(0)!;

function sample(
  member: GraphSignalSubject,
  changes: Partial<PreparedMetricResult> = {},
): PreparedMetricResult {
  const { addressKey: token, route, reference } = member.resource;
  return {
    id: 'series',
    resourceIdentity: 'admitted',
    resourceToken: token,
    resourceRoute: route,
    resourceReference: {
      address: reference.address,
      incarnation: reference.incarnation ?? undefined,
    },
    metricID: 'size',
    value: 768 * 1024,
    unit: { kind: 'bytes', display: 'binary' },
    status: 'ok',
    points: [],
    observedAt: 1000,
    freshUntilMs: 61_000,
    freshness: 'fresh',
    windowMs: 15_000,
    source: native,
    dimensions: { id: 'not an identity' },
    message: '',
    identityScope: 'name',
    ...changes,
  };
}

describe('graph interests', () => {
  it('partitions colliding names by owner, access route and resource key, preserving the admitted targets', () => {
    const south = subject('one', 'acme', 'south');
    const other = subject('one', 'other');
    const part = subject('one', 'acme', 'north', 'parts');
    const groups = graphSignalGroups([first, south, other, second, part]);
    expect(
      groups.map(({ owner, subjects }) => [
        owner.ownerPluginID,
        owner.ownerConnectionID,
        owner.resourceKey,
        subjects,
      ]),
    ).toEqual([
      ['acme', 'north', 'widgets', [first, second]],
      ['acme', 'south', 'widgets', [south]],
      ['other', 'north', 'widgets', [other]],
      ['acme', 'north', 'parts', [part]],
    ]);
    expect(batch.targets).toEqual(
      [first, second].map(({ resource }) => ({
        token: resource.addressKey,
        reference: resource.reference,
        route: resource.route,
      })),
    );
    expect(batch.targets[0]?.reference).toBe(first.resource.reference);
    expect(batch.targets[0]?.route).toBe(first.resource.route);
  });

  it('splits only at the catalog limit and never asks for a range-only, unavailable or unrelated measure', () => {
    const members = [first, second, subject('three'), subject('four'), subject('five')] as const;
    const owner = graphSignalGroups(members).at(0)!;
    const mixed = {
      ...catalog,
      metrics: [
        size,
        rate,
        { ...size, id: 'trend', shapes: ['range'] },
        { ...size, id: 'other', resource_key: 'parts' },
      ],
    };
    const { batches } = graphSignalPlan(owner, mixed, [
      'unknown',
      'other',
      'size',
      'size',
      'trend',
    ]);
    expect(batches.map(({ targets }) => targets.map(({ token }) => token))).toEqual([
      [first.resource.addressKey, second.resource.addressKey],
      [members[2].resource.addressKey, members[3].resource.addressKey],
      [members[4].resource.addressKey],
    ]);
    expect(batches.map(({ metricIDs }) => metricIDs)).toEqual([['size'], ['size'], ['size']]);
    expect(graphSignalPlan(owner, mixed, ['unknown']).batches).toEqual([]);
    expect(graphSignalPlan(owner, null, ['size']).batches).toEqual([]);
    expect(graphSignalPlan(owner, { ...catalog, metrics: [] }, ['size']).batches).toEqual([]);
  });

  it('discovers current choices and takes the first two by ID, never by the translated name or catalog order', () => {
    const measures = [
      size,
      rate,
      { ...size, name: 'Zulu', id: 'amount' },
      { ...size, id: 'average', shapes: ['range'] },
    ];
    const plan = graphSignalPlan(group, { ...catalog, metrics: measures }, []);
    expect(plan.choices).toEqual([
      { id: 'amount', name: 'Zulu' },
      { id: 'rate', name: 'Rate' },
      { id: 'size', name: 'Size' },
    ]);
    expect(plan.batches[0]?.metricIDs).toEqual(['amount', 'rate']);
  });

  it('masks departures, rerouting and reincarnation before another demand can publish', () => {
    const replacement = {
      ...first,
      resource: {
        ...first.resource,
        reference: { ...first.resource.reference, incarnation: 'replacement' },
      },
    };
    for (const next of [
      replacement,
      subject('one', 'other'),
      subject('one', 'acme', 'south'),
      subject('one', 'acme', 'north', 'parts'),
    ]) {
      expect(visibleSignalSubjects([first, second], [next]).size).toBe(0);
    }

    expect([
      ...visibleSignalSubjects([first, second], [subject('two'), subject('three')]).keys(),
    ]).toEqual([second.id]);
  });
});

describe('one finite sample per graph chip', () => {
  function thresholds(...hints: GraphChipHint[]): GraphSignalThresholds {
    return new Map([
      [first.id, { subject: first, metrics: new Map(hints.map((hint) => [hint.fact, hint])) }],
    ]);
  }

  it('keeps a real zero and honors each lane’s base unit in stable metric order', () => {
    const results = [
      sample(second),
      sample(first, { value: 0 }),
      sample(first, {
        metricID: 'rate',
        value: 1200,
        source: external,
        unit: { kind: 'rate', numerator: 'count' },
      }),
    ];
    const values = graphSignalValues(
      batch,
      { results, catalog, error: null },
      thresholds({ fact: 'size', format: 'bytes', attentionAbove: 0 }),
    );
    expect(values.get(first.id)).toEqual([
      { id: 'signal:rate', text: '1,200/s', tip: 'Rate: 1,200/s' },
      { id: 'signal:size', text: '0 B', tip: 'Size: 0 B' },
    ]);
    expect(values.get(second.id)).toEqual([
      { id: 'signal:size', text: '768 KiB', tip: 'Size: 768 KiB' },
    ]);
  });

  it('compares the unrounded sample strictly above a threshold in its own unit', () => {
    const at = (value: number, hint: GraphChipHint) =>
      graphSignalValues(
        batch,
        { catalog, error: null, results: [sample(first, { value })] },
        thresholds(hint),
      ).get(first.id)?.[0];
    const hint = { fact: 'size', format: 'bytes', attentionAbove: 1025 } as const;
    const chip = { id: 'signal:size', text: '1 KiB', tip: 'Size: 1 KiB' };
    expect(at(1024, hint)).toEqual(chip);
    expect(at(1025, hint)).toEqual(chip);
    expect(at(1026, hint)).toEqual({ ...chip, tone: 'warning' });
    expect(at(1026, { ...hint, format: 'bytes_per_second' })).toEqual(chip);
    expect(at(1026, { ...hint, fact: 'other' })).toEqual(chip);
    expect(at(1026, { fact: 'size' })).toEqual(chip);
    expect(at(1026, { ...hint, attentionAbove: -Infinity })).toEqual(chip);
    expect(at(0, { fact: 'size', attentionAbove: -1 })).toMatchObject({
      text: '0 B',
      tone: 'warning',
    });
  });

  it('applies a millisecond duration hint to a seconds lane without rounding either side', () => {
    const timed = {
      ...catalog,
      metrics: [{ ...size, id: 'delay', name: 'Delay', unit: 'seconds' }],
    };
    const lane = graphSignalPlan(group, timed, ['delay']).batches.at(0)!;
    const limits = thresholds({ fact: 'delay', format: 'duration', attentionAbove: 1000 });
    const at = (value: number) =>
      graphSignalValues(
        lane,
        {
          catalog: timed,
          error: null,
          results: [
            sample(first, {
              metricID: 'delay',
              value,
              unit: { kind: 'duration', base: 'seconds' },
            }),
          ],
        },
        limits,
      ).get(first.id)?.[0];
    const chip = { id: 'signal:delay', text: '1 s', tip: 'Delay: 1 s' };
    expect(at(1)).toEqual(chip);
    expect(at(1.001)).toEqual({ ...chip, tone: 'warning' });
  });

  it('does not substitute another time, unit, scope, incarnation, route, source or token for a missing sample', () => {
    const { address, incarnation } = sample(first).resourceReference;
    const limits = thresholds({ fact: 'size', format: 'bytes', attentionAbove: 0 });
    const excluded: Array<Partial<PreparedMetricResult>> = [
      { status: 'denied' },
      { status: 'missing' },
      { status: 'failed' },
      { status: 'invalid_context' },
      { value: null },
      { value: Number.NaN },
      { value: Infinity },
      { points: [{ timeMs: 1000, value: 1 }] },
      { freshness: 'delayed' },
      { freshness: 'unknown' },
      { unit: null },
      { unit: { kind: 'ratio' } },
      { metricID: 'other' },
      { resourceToken: 'gone' },
      { resourceRoute: { connection: 'south' } },
      { source: external },
      { source: null },
      { resourceReference: { address, incarnation: 'older' } },
      {
        resourceReference: {
          address: { ...address, scope: [{ dimension: 'zone', value: 'west' }] },
          incarnation,
        },
      },
    ];
    for (const change of excluded) {
      expect(
        graphSignalValues(batch, { catalog, error: null, results: [sample(first, change)] }, limits)
          .size,
      ).toBe(0);
    }

    const results = [sample(first)];
    expect(graphSignalValues(batch, { catalog, results, error: new Error('denied') }).size).toBe(0);
    for (const changed of [
      null,
      { ...catalog, metrics: [rate] },
      { ...catalog, source: external },
      { ...catalog, metrics: [{ ...size, unit: 'seconds' }] },
    ]) {
      expect(graphSignalValues(batch, { catalog: changed, results, error: null }).size).toBe(0);
    }
  });
});
