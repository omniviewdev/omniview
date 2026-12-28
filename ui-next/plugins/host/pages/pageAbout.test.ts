import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { detailAbout, listAbout } from './pageAbout';

// What a page says it is about reaches the tab's context from the view the page's own hook answered: a list names its type by `typeTarget`, a detail page names its type and its resource by `record`. What the page answers is plugin data,
// so a view that gives nothing usable says nothing, and a page that throws is not taken down by being asked.

function hostRecord(
  patch: { readonly provider?: string; readonly type?: string; readonly addressKey?: string } = {},
): HostRecord {
  const { provider = 'acme', type = 'widgets', addressKey = 'widgets/alpha' } = patch;
  return {
    key: 'alpha',
    addressKey,
    targetId: 'collection',
    route: { connection: 'north' },
    record: {
      reference: {
        address: { provider, authority: 'workshop', type, scope: [], id: 'alpha' },
        incarnation: 'birth',
      },
      sourceRevision: '1',
      representation: { id: 'current', revision: '1' },
      coverage: { kind: 'complete', paths: [] },
      body: {},
    },
  };
}

describe('a list page', () => {
  it('names its type by the provider and type of its typeTarget, and its scope makes no other type', () => {
    const scoped = {
      provider: 'acme',
      authority: 'workshop',
      type: 'widgets',
      scope: [{ dimension: 'bay', match: 'oneOf', values: ['2'] }],
    };
    expect(listAbout(scoped)).toEqual({ resourceType: 'type:acme/widgets' });
    expect(listAbout({ ...scoped, scope: [] })).toEqual({ resourceType: 'type:acme/widgets' });
  });

  it('says nothing for a view that has no typeTarget, as a mixed or non-resource list has none', () => {
    expect(listAbout(undefined)).toBeUndefined();
    expect(listAbout(null)).toBeUndefined();
  });

  it.each([
    ['a text', 'acme/widgets'],
    ['no type', { provider: 'acme', authority: 'workshop', scope: [] }],
    ['no provider', { authority: 'workshop', type: 'widgets', scope: [] }],
    ['an empty provider', { provider: '', type: 'widgets' }],
    ['an empty type', { provider: 'acme', type: '' }],
    ['a provider that is not text', { provider: 4, type: 'widgets' }],
    ['a type that is not text', { provider: 'acme', type: ['widgets'] }],
  ])('says nothing for a typeTarget that is %s', (_, typeTarget) => {
    expect(listAbout(typeTarget)).toBeUndefined();
  });
});

describe('a detail page', () => {
  it('names its type and its resource by the record it displays', () => {
    expect(detailAbout(() => hostRecord())).toEqual({
      resourceType: 'type:acme/widgets',
      resourceKey: 'widgets/alpha',
    });
    expect(
      detailAbout(() =>
        hostRecord({ provider: 'other', type: 'gadgets', addressKey: 'gadgets/beta' }),
      ),
    ).toEqual({ resourceType: 'type:other/gadgets', resourceKey: 'gadgets/beta' });
  });

  it('says nothing while it displays no record, or no reader of one', () => {
    expect(detailAbout(undefined)).toBeUndefined();
    expect(detailAbout(() => undefined)).toBeUndefined();
  });

  it('keeps the member the record has when it lacks the other', () => {
    expect(detailAbout(() => hostRecord({ addressKey: '' }))).toEqual({
      resourceType: 'type:acme/widgets',
      resourceKey: undefined,
    });
    expect(detailAbout(() => hostRecord({ type: '' }))).toEqual({
      resourceType: undefined,
      resourceKey: 'widgets/alpha',
    });
    expect(detailAbout(() => hostRecord({ provider: '' }))).toEqual({
      resourceType: undefined,
      resourceKey: 'widgets/alpha',
    });
  });

  it('says nothing for a record that names neither its type nor its resource', () => {
    expect(
      detailAbout(() => hostRecord({ provider: '', type: '', addressKey: '' })),
    ).toBeUndefined();
  });

  it('says nothing for a record that throws, and for one that is not a record', () => {
    expect(
      detailAbout(() => {
        throw new Error('Source closed');
      }),
    ).toBeUndefined();
    expect(detailAbout((() => ({ key: 'alpha' })) as unknown as () => HostRecord)).toBeUndefined();
  });
});
