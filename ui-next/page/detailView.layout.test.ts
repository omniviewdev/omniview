import type {
  DetailPageDefinition,
  DetailSection,
  DetailSource,
} from '@omniviewdev/runtime/ui/pages/v1';
import { describe, expect, it } from 'vitest';
import { arrangeItems, deriveDetailModel, overviewColumns } from './detailView';

// What a person arranged for a kind of detail page: the owner's tabs and sections in their order, hidden ones left out, the first tab fixed. The arrangement is plain data (`columnLayout`), so the decisions are tested as functions.

const tab = (id: string) => ({ id, label: id.toUpperCase() });
const definition = {
  kind: 'Widget',
  title: 'Widget',
  identity: { name: 'name' },
  tile: { icon: 'box' },
  tabs: [tab('overview'), tab('logs'), tab('events'), tab('yaml')],
} as unknown as DetailPageDefinition;
const source = {
  state: { kind: 'ready' },
  view: {
    tabs: {
      overview: { kind: 'custom', content: null },
      logs: { kind: 'custom', content: null },
      events: { kind: 'custom', content: null },
      yaml: { kind: 'custom', content: null },
      extra: { kind: 'custom', content: null },
    },
    extraTabs: [{ id: 'extra', label: 'Extra' }],
  },
  refresh: async () => undefined,
  refreshing: false,
} as unknown as DetailSource;
type Identified = { readonly id: string };
const ids = (tabs: readonly Identified[]) => tabs.map(({ id }) => id);

describe('arrangeItems', () => {
  it("returns the owner's items as they are when nothing is arranged", () => {
    const items = [{ id: 'a' }, { id: 'b' }];
    expect(arrangeItems(items, [])).toBe(items);
  });

  it("follows the person's order, puts what the arrangement does not name after it in the owner's order, and leaves out what is hidden", () => {
    const items = [{ id: 'a' }, { id: 'b' }, { id: 'c' }, { id: 'd' }];
    expect(ids(arrangeItems(items, [{ id: 'c' }, { id: 'a', hidden: true }, { id: 'b' }]))).toEqual(
      ['c', 'b', 'd'],
    );
  });

  it('ignores an id nothing offers, and keeps the pinned items first and shown whatever is arranged', () => {
    const items = [{ id: 'first' }, { id: 'b' }, { id: 'c' }];
    expect(
      ids(
        arrangeItems(
          items,
          [{ id: 'gone' }, { id: 'c' }, { id: 'first', hidden: true }, { id: 'b', hidden: true }],
          1,
        ),
      ),
    ).toEqual(['first', 'c']);
    expect(ids(arrangeItems(items, [{ id: 'c' }, { id: 'first' }], 1))).toEqual([
      'first',
      'c',
      'b',
    ]);
  });

  it('never hides or moves an item that has no id', () => {
    const items = [{ id: 'a' }, { label: 'loose' }, { id: 'b' }];
    expect(
      arrangeItems(items, [{ id: 'b' }, { id: 'a', hidden: true }]).map((item) =>
        'id' in item ? item.id : item.label,
      ),
    ).toEqual(['b', 'loose']);
  });
});

describe('the tabs of a detail page', () => {
  it("keeps the first tab first and shown, orders and hides the others by id, and puts the object's extra tabs among them", () => {
    const arranged = {
      tabs: [
        { id: 'overview', hidden: true },
        { id: 'yaml' },
        { id: 'extra' },
        { id: 'logs', hidden: true },
      ],
      sections: [],
      panels: [],
    };
    const model = deriveDetailModel(definition, {}, source, { tab: undefined }, arranged);
    expect(ids(model.tabs)).toEqual(['overview', 'yaml', 'extra', 'events']);
    expect(
      deriveDetailModel(definition, {}, source, { tab: undefined }).tabs.map(({ id }) => id),
    ).toEqual(['overview', 'logs', 'events', 'yaml', 'extra']);
  });

  it('falls back to the first tab when the tab that was chosen is hidden, as it does for a tab that is not there', () => {
    const arranged = { tabs: [{ id: 'events', hidden: true }], sections: [], panels: [] };
    expect(deriveDetailModel(definition, {}, source, { tab: 'events' }, arranged).selected).toBe(
      'overview',
    );
    expect(deriveDetailModel(definition, {}, source, { tab: 'logs' }, arranged).selected).toBe(
      'logs',
    );
  });
});

describe('the sections of an Overview', () => {
  const section = (id: string, over: Partial<DetailSection> = {}): DetailSection => {
    const made: unknown = {
      kind: 'kv',
      id,
      title: id,
      rows: [{ label: 'k', cell: { kind: 'text', text: 'v' } }],
      ...over,
    };
    return made as DetailSection;
  };

  const sections = [
    section('a', { priority: 1 }),
    section('b', { priority: 2 }),
    section('c', { priority: 3 }),
    section('x', { priority: 1, placement: 'aside' }),
    section('y', { priority: 2, placement: 'aside' }),
  ];

  it("orders the sections inside their columns by the person's order and hides the ones they hid, and a section never changes column", () => {
    const { main, aside } = overviewColumns(sections, [
      { id: 'c' },
      { id: 'y' },
      { id: 'a', hidden: true },
      { id: 'x' },
    ]);
    expect(main.map(({ id }) => id)).toEqual(['c', 'b']);
    expect(aside.map(({ id }) => id)).toEqual(['y', 'x']);
    expect(
      overviewColumns(sections, [{ id: 'x', hidden: true }, { id: 'b' }]).aside.map(({ id }) => id),
    ).toEqual(['y']);
  });

  it('is the priority order when nothing is arranged, and ignores an id the page does not have', () => {
    expect(overviewColumns(sections).main.map(({ id }) => id)).toEqual(['a', 'b', 'c']);
    expect(
      overviewColumns(sections, [{ id: 'gone', hidden: true }]).main.map(({ id }) => id),
    ).toEqual(['a', 'b', 'c']);
  });
});
