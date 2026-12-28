import type { PagedPickerPage, PagedPickerRequest } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import type { LogSourceListing } from './feed';
import { localFacetValues, localPageOf } from './local';

// The picker of a feed that has no catalog to ask (LOGS-MS S4b): it pages the sources the feed LISTS, as the catalog would, so the reader can search them, narrow them by the dimensions and the states, and choose which of them the
// view draws. Plain functions over a listing; the sources and their words are invented, and nothing here names a kind of source.

const DIMENSIONS = [
  { key: 'group', label: 'Group' },
  { key: 'part', label: 'Part' },
];

const listed = (
  id: string,
  group: string,
  part: string,
  patch: Partial<LogSourceListing> = {},
): LogSourceListing => ({ id, label: id, labels: { group, part }, state: 'streaming', ...patch });

const LISTING: readonly LogSourceListing[] = [
  listed('alpha/app', 'alpha', 'app'),
  listed('alpha/proxy', 'alpha', 'proxy', { state: 'failed', message: 'Forbidden' }),
  listed('beta/app', 'beta', 'app'),
  listed('gamma/app', 'gamma', 'app', { state: 'ended' }),
  listed('gamma/proxy', 'gamma', 'proxy'),
];

const ask = (patch: Partial<PagedPickerRequest> = {}): PagedPickerRequest => ({
  text: '',
  where: [],
  states: [],
  cursor: undefined,
  ...patch,
});
const idsOf = (page: PagedPickerPage): string[] => page.rows.map((row) => row.id);

describe('a page of the sources a feed lists', () => {
  it('is every listed source in the order they are listed, as the picker draws a row, all in one page, with the counts of the listing', () => {
    const page = localPageOf(LISTING, ask(), DIMENSIONS);
    expect(page.rows).toEqual([
      {
        id: 'alpha/app',
        label: 'alpha/app',
        values: { group: 'alpha', part: 'app' },
        default: true,
        state: 'streaming',
        note: undefined,
      },
      {
        id: 'alpha/proxy',
        label: 'alpha/proxy',
        values: { group: 'alpha', part: 'proxy' },
        default: true,
        state: 'failed',
        note: 'Forbidden',
      },
      {
        id: 'beta/app',
        label: 'beta/app',
        values: { group: 'beta', part: 'app' },
        default: true,
        state: 'streaming',
        note: undefined,
      },
      {
        id: 'gamma/app',
        label: 'gamma/app',
        values: { group: 'gamma', part: 'app' },
        default: true,
        state: 'ended',
        note: undefined,
      },
      {
        id: 'gamma/proxy',
        label: 'gamma/proxy',
        values: { group: 'gamma', part: 'proxy' },
        default: true,
        state: 'streaming',
        note: undefined,
      },
    ]);
    expect(page.next).toBeUndefined();
    expect(page.total).toBe(5);
    expect(page.matching).toBe(5);
  });

  it('says the name the feed gave a source, else its id, and a state of streaming for a source the feed gives none', () => {
    const page = localPageOf(
      [
        { id: 'plain/one' },
        { id: 'plain/two', label: '' },
        { id: 'plain/three', label: 'The third', state: 'waiting' },
      ],
      ask(),
      undefined,
    );
    expect(page.rows.map((row) => [row.label, row.state])).toEqual([
      ['plain/one', 'streaming'],
      ['plain/two', 'streaming'],
      ['The third', 'waiting'],
    ]);
  });

  it('keeps the sources whose name, id or value of a dimension holds the text, in any case, and says how many match of how many are listed', () => {
    expect(idsOf(localPageOf(LISTING, ask({ text: 'PROXY' }), DIMENSIONS))).toEqual([
      'alpha/proxy',
      'gamma/proxy',
    ]);
    expect(idsOf(localPageOf(LISTING, ask({ text: ' bet ' }), DIMENSIONS))).toEqual(['beta/app']);
    const named = localPageOf(
      [{ id: 'x/1', label: 'The orders worker', labels: { group: 'north' } }],
      ask({ text: 'orders' }),
      DIMENSIONS,
    );
    expect(idsOf(named)).toEqual(['x/1']);
    const valued = localPageOf(
      [
        { id: 'x/1', label: 'one', labels: { group: 'north' } },
        { id: 'x/2', label: 'two', labels: { group: 'south' } },
      ],
      ask({ text: 'south' }),
      DIMENSIONS,
    );
    expect(idsOf(valued)).toEqual(['x/2']);
    const narrowed = localPageOf(LISTING, ask({ text: 'proxy' }), DIMENSIONS);
    expect(narrowed.matching).toBe(2);
    expect(narrowed.total).toBe(5);
  });

  it('keeps the sources that have one of the values of a filter, every filter holding at once, and with `not` the ones that have none: a source with no value for the key fails a filter and passes a negated one', () => {
    expect(
      idsOf(localPageOf(LISTING, ask({ where: [{ key: 'part', values: ['proxy'] }] }), DIMENSIONS)),
    ).toEqual(['alpha/proxy', 'gamma/proxy']);
    expect(
      idsOf(
        localPageOf(
          LISTING,
          ask({ where: [{ key: 'group', values: ['alpha', 'beta'] }] }),
          DIMENSIONS,
        ),
      ),
    ).toEqual(['alpha/app', 'alpha/proxy', 'beta/app']);
    expect(
      idsOf(
        localPageOf(
          LISTING,
          ask({
            where: [
              { key: 'group', values: ['alpha', 'gamma'] },
              { key: 'part', values: ['app'] },
            ],
          }),
          DIMENSIONS,
        ),
      ),
    ).toEqual(['alpha/app', 'gamma/app']);
    expect(
      idsOf(
        localPageOf(
          LISTING,
          ask({ where: [{ key: 'part', values: ['proxy'], not: true }] }),
          DIMENSIONS,
        ),
      ),
    ).toEqual(['alpha/app', 'beta/app', 'gamma/app']);
    expect(
      idsOf(localPageOf(LISTING, ask({ where: [{ key: 'zone', values: ['north'] }] }), DIMENSIONS)),
    ).toEqual([]);
    expect(
      idsOf(
        localPageOf(
          LISTING,
          ask({ where: [{ key: 'zone', values: ['north'], not: true }] }),
          DIMENSIONS,
        ),
      ),
    ).toHaveLength(5);
  });

  it('keeps the sources in one of the states asked for, and every state when none is asked for', () => {
    expect(idsOf(localPageOf(LISTING, ask({ states: ['failed'] }), DIMENSIONS))).toEqual([
      'alpha/proxy',
    ]);
    expect(idsOf(localPageOf(LISTING, ask({ states: ['failed', 'ended'] }), DIMENSIONS))).toEqual([
      'alpha/proxy',
      'gamma/app',
    ]);
    expect(
      idsOf(localPageOf([{ id: 'plain/one' }], ask({ states: ['streaming'] }), undefined)),
    ).toEqual(['plain/one']);
    expect(idsOf(localPageOf(LISTING, ask({ states: ['waiting'] }), DIMENSIONS))).toEqual([]);
  });

  it('keeps the sources that pass the text, the filters and the states together', () => {
    expect(
      idsOf(
        localPageOf(
          LISTING,
          ask({ text: 'a', where: [{ key: 'part', values: ['app'] }], states: ['streaming'] }),
          DIMENSIONS,
        ),
      ),
    ).toEqual(['alpha/app', 'beta/app']);
  });
});

describe('the values of each dimension that come with the first page', () => {
  const facetOf = (page: PagedPickerPage, key: string) =>
    page.facets?.find((facet) => facet.key === key);

  it('are the values of the listed sources with how many have each, the most frequent first and the same count in the order of the values', () => {
    const page = localPageOf(LISTING, ask(), DIMENSIONS);
    expect(facetOf(page, 'group')).toEqual({
      key: 'group',
      values: [
        { value: 'alpha', count: 2 },
        { value: 'gamma', count: 2 },
        { value: 'beta', count: 1 },
      ],
      more: false,
    });
    expect(facetOf(page, 'part')).toEqual({
      key: 'part',
      values: [
        { value: 'app', count: 3 },
        { value: 'proxy', count: 2 },
      ],
      more: false,
    });
    expect(page.facets?.map((facet) => facet.key)).toEqual(['group', 'part']);
  });

  it("count the sources that match every filter but the dimension's own, so that a dimension still offers the values its own filter left out", () => {
    const page = localPageOf(
      LISTING,
      ask({ where: [{ key: 'part', values: ['proxy'] }] }),
      DIMENSIONS,
    );
    expect(facetOf(page, 'group')?.values).toEqual([
      { value: 'alpha', count: 1 },
      { value: 'gamma', count: 1 },
    ]);
    expect(facetOf(page, 'part')?.values).toEqual([
      { value: 'app', count: 3 },
      { value: 'proxy', count: 2 },
    ]);
  });

  it('count the sources that match the text and the states too', () => {
    const page = localPageOf(LISTING, ask({ text: 'gamma', states: ['streaming'] }), DIMENSIONS);
    expect(facetOf(page, 'group')?.values).toEqual([{ value: 'gamma', count: 1 }]);
    expect(facetOf(page, 'part')?.values).toEqual([{ value: 'proxy', count: 1 }]);
  });

  it('leave out a source that has no value for the dimension, and say none for a dimension no source has a value of', () => {
    const page = localPageOf(
      [{ id: 'x/1', labels: { group: 'north' } }, { id: 'x/2' }],
      ask(),
      DIMENSIONS,
    );
    expect(facetOf(page, 'group')?.values).toEqual([{ value: 'north', count: 1 }]);
    expect(facetOf(page, 'part')).toEqual({ key: 'part', values: [], more: false });
  });

  it('are at most twenty, with `more` when the dimension has more', () => {
    const many = (count: number): LogSourceListing[] =>
      Array.from({ length: count }, (_, index) =>
        listed(
          `s${String(index).padStart(2, '0')}/app`,
          `g${String(index).padStart(2, '0')}`,
          'app',
        ),
      );
    const twenty = facetOf(localPageOf(many(20), ask(), DIMENSIONS), 'group');
    expect(twenty?.values).toHaveLength(20);
    expect(twenty?.more).toBe(false);
    const more = facetOf(localPageOf(many(23), ask(), DIMENSIONS), 'group');
    expect(more?.values).toHaveLength(20);
    expect(more?.values.map((entry) => entry.value).at(-1)).toBe('g19');
    expect(more?.more).toBe(true);
  });

  it('are a facet for each dimension the feed declares, and none when it declares none', () => {
    expect(localPageOf(LISTING, ask(), undefined).facets).toEqual([]);
    expect(
      localPageOf(LISTING, ask(), [{ key: 'part', label: 'Part' }]).facets?.map(
        (facet) => facet.key,
      ),
    ).toEqual(['part']);
  });
});

describe('the values of one dimension, paged', () => {
  it('are every value the listed sources have for it, with how many have each, in the order of the values, in one page', () => {
    expect(localFacetValues(LISTING, { key: 'group', text: '', cursor: undefined })).toEqual({
      values: [
        { value: 'alpha', count: 2 },
        { value: 'beta', count: 1 },
        { value: 'gamma', count: 2 },
      ],
      next: undefined,
    });
  });

  it('are the values that hold the text, in any case', () => {
    expect(
      localFacetValues(LISTING, { key: 'group', text: 'BE', cursor: undefined }).values,
    ).toEqual([{ value: 'beta', count: 1 }]);
    expect(
      localFacetValues(LISTING, { key: 'group', text: 'A', cursor: undefined }).values.map(
        (entry) => entry.value,
      ),
    ).toEqual(['alpha', 'beta', 'gamma']);
    expect(
      localFacetValues(LISTING, { key: 'group', text: 'zzz', cursor: undefined }).values,
    ).toEqual([]);
  });

  it('are none for a dimension no listed source has a value of', () => {
    expect(localFacetValues(LISTING, { key: 'zone', text: '', cursor: undefined })).toEqual({
      values: [],
      next: undefined,
    });
  });
});
