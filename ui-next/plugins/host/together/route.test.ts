import { expect, it, vi } from 'vitest';
import type { PageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { recordsOf, togetherOf, togetherRoute } from './route';

vi.mock('../../../shell/newFrame', () => ({ NEW_FRAME: true }));
vi.mock('./proven', () => ({ PROVEN: new Set(['type:acme/shop:/gears']) }));

const page = (over: Record<string, unknown> = {}, columns: readonly string[] = ['name']) =>
  ({
    kind: 'filter-list',
    resourceType: 'type:acme/shop:/gears',
    definition: { columns: columns.map((id) => ({ id })) },
    records: { reads: ['/name'], row: () => ({}), columns: ['name'] },
    ...over,
  }) as unknown as PageV1;

it('draws only a list that was proven, of the plugin that has the type', () => {
  expect(recordsOf('acme', page())).toBeDefined();
  expect(recordsOf('acme', page({ resourceType: 'type:acme/shop:/bolts' }))).toBeUndefined();
  // Another plugin that names the proven type of this one.
  expect(recordsOf('other', page())).toBeUndefined();
});

it('draws none with a member that it does not know, or with a column that is called as the host calls its own', () => {
  const { records } = page() as unknown as { records: Record<string, unknown> };
  expect(recordsOf('acme', page({ records: { ...records, more: 1 } }))).toBeUndefined();
  expect(recordsOf('acme', page({}, ['name', 'omniview.connection']))).toBeUndefined();
});

it('takes no parameter of a page for a set', () => {
  const own = { plugin: 'acme', contribution: 'gears', params: { together: 'all' } };
  expect(togetherOf(own)).toBeUndefined();
  expect(togetherOf(togetherRoute('acme', 'gears', 'all'))).toBe('all');
});
