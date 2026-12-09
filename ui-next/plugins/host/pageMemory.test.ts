import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createElement, useLayoutEffect } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ListPageDefinition } from '../../page/definition';
import { ListPage } from '../../page/ListPage';
import { SCROLL_SETTLE_MS } from '../../page/useScrollMemory';
import { createTabsStore, Shell, type TabId, type TabsStore } from '../../shell';
import type { FrameV1 } from '../contract/v1';
import { acme } from '../testing';
import { createContributions, type PluginSource } from './contributions';
import { pageMemoryOf, usePageMemory, type TabPageMemory } from './pageMemory';
import type { PluginEntry } from './pluginStore';
import { Published } from './published';

// A page's memory in this window is its tab's `pageState`, on the real tab model: what a page writes is what it reads back, for as long as the tab lives and the window with it, and it is the tab's own. A page the window draws has it held to the page it is drawn for:
// once the tab is at another page, the page writes nothing there.

/** A memory held to a page that is always at its tab, as a page drawn outside a page host is. */
const ALWAYS = () => true;

const entries: readonly PluginEntry[] = [{ id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() }];
const plugins: PluginSource = { getSnapshot: () => entries, subscribe: () => () => undefined };

function world(keepAlive?: { readonly cap: number }) {
  const contributions = createContributions({ plugins, frames: new Published<FrameV1>() });
  const tabs = createTabsStore({ contributions, ...(keepAlive === undefined ? {} : { keepAlive }) });
  const open = (page: string, connection?: string): TabId => {
    const result = tabs.open({ route: { plugin: 'acme', contribution: page, ...(connection === undefined ? {} : { connection }), params: {} } }, { how: 'new', source: 'test' });
    if (result.status !== 'done') {
      throw new Error(`the tab did not open: ${result.status}`);
    }

    return result.id;
  };

  return { tabs, open };
}

const held = (tabs: TabsStore, id: TabId): unknown => tabs.selectors.tab(tabs.getSnapshot(), id)?.pageState;

const SORT = { sort: { column: 'count', direction: 'descending' } };

describe('pageMemoryOf: the tab\'s page state as a page\'s memory', () => {
  it('reads nothing from a tab that has kept nothing, and what it wrote from one that has', () => {
    const { tabs, open } = world();
    const id = open('widgets');
    const memory = pageMemoryOf(tabs, id, ALWAYS);

    expect(memory.read()).toBeNull();
    memory.write(SORT);
    expect(memory.read()).toEqual(SORT);
    expect(held(tabs, id)).toEqual(SORT);
  });

  it('is a tab\'s own: another tab, of the same page or another, keeps its own', () => {
    const { tabs, open } = world();
    const first = open('widgets', 'north');
    const second = open('widgets', 'south');
    const third = open('gadgets');
    pageMemoryOf(tabs, first, ALWAYS).write(SORT);

    expect(pageMemoryOf(tabs, second, ALWAYS).read()).toBeNull();
    expect(pageMemoryOf(tabs, third, ALWAYS).read()).toBeNull();
    pageMemoryOf(tabs, second, ALWAYS).write({ sort: { column: 'name', direction: 'ascending' } });
    expect(pageMemoryOf(tabs, first, ALWAYS).read()).toEqual(SORT);
  });

  it('tells the store once for a change, and not at all for a write of what it already holds', () => {
    const { tabs, open } = world();
    const id = open('widgets');
    const memory = pageMemoryOf(tabs, id, ALWAYS);
    const heard = vi.fn();
    tabs.subscribe(heard);

    memory.write(SORT);
    expect(heard).toHaveBeenCalledTimes(1);
    memory.write(JSON.parse(JSON.stringify(SORT)));
    expect(heard).toHaveBeenCalledTimes(1);
  });

  it('is what the tab holds after a reload: the page is drawn again and finds it', () => {
    const { tabs, open } = world();
    const id = open('widgets');
    pageMemoryOf(tabs, id, ALWAYS).write(SORT);
    const before = tabs.selectors.tab(tabs.getSnapshot(), id)?.location.generation ?? -1;

    expect(tabs.reload(id)).toMatchObject({ status: 'done', id });
    expect(tabs.selectors.tab(tabs.getSnapshot(), id)?.location.generation).toBe(before + 1);
    expect(pageMemoryOf(tabs, id, ALWAYS).read()).toEqual(SORT);
  });

  it('keeps a legacy scope across sort, Back, and a new visit without recording a migration', () => {
    const { tabs, open } = world();
    const id = open('widgets');
    const memory = pageMemoryOf(tabs, id, ALWAYS);
    const legacy = { search: 'private', scroll: { top: 40, left: 0 } };
    memory.write(legacy);
    const heard = vi.fn();
    tabs.subscribe(heard);
    memory.legacyFilterScope(memory.read())!.bind('east');
    expect(memory.boundLegacyFilterScope(memory.read())).toBe('east');
    expect(heard).not.toHaveBeenCalled();

    memory.write({ ...legacy, ...SORT });
    const go = (contribution: string) => tabs.open({ route: { plugin: 'acme', contribution, params: {} } }, { how: 'here', source: 'test' });
    go('gadgets');
    tabs.back(id);
    expect(pageMemoryOf(tabs, id, ALWAYS).boundLegacyFilterScope(memory.read())).toBe('east');
    tabs.forward(id);
    go('widgets');
    expect(memory.read()).toEqual({ search: 'private', ...SORT });
    expect(pageMemoryOf(tabs, id, ALWAYS).boundLegacyFilterScope(memory.read())).toBe('east');

    memory.write(SORT);
    expect(memory.boundLegacyFilterScope(memory.read())).toBeUndefined();
    expect(memory.read()).toEqual(SORT);
    // Re-entering the same text is a new legacy choice, not an inherited view from the older visit.
    memory.write({ search: 'private', ...SORT });
    expect(memory.boundLegacyFilterScope(memory.read())).toBeUndefined();
  });

  it.each([
    {
      name: 'a scrolled visit with a quick filter',
      legacy: { search: 'private', filter: 'needs-attention' },
      scroll: { scroll: { top: 40, left: 0 } },
      equivalent: { search: 'private', filter: 'needs-attention' },
    },
    {
      name: 'an unscrolled visit with All selected',
      legacy: { search: ' Private ', filter: null },
      scroll: {},
      equivalent: { search: 'private' },
    },
  ])('keeps older history scope-bound after sorting $name before binding', ({ legacy, scroll, equivalent }) => {
    const { tabs, open } = world();
    const id = open('widgets');
    const memory = pageMemoryOf(tabs, id, ALWAYS);
    const go = (contribution: string) => tabs.open({ route: { plugin: 'acme', contribution, params: {} } }, { how: 'here', source: 'test' });
    memory.write({ ...legacy, ...scroll });
    go('gadgets');
    go('widgets');
    expect(memory.read()).toEqual(legacy);

    memory.write({ ...legacy, ...SORT });
    memory.write({ ...equivalent, ...SORT, scroll: { top: 80, left: 0 } });
    memory.legacyFilterScope(memory.read())!.bind('east');

    tabs.back(id);
    tabs.back(id);
    expect(memory.read()).toEqual({ ...legacy, ...scroll });
    expect(memory.boundLegacyFilterScope(memory.read())).toBe('east');
    memory.legacyFilterScope(memory.read())!.bind('west');
    expect(memory.boundLegacyFilterScope(memory.read())).toBe('east');
  });

  it.each([
    { name: 'a changed search term', criteria: { search: 'other', filter: 'needs-attention' } },
    { name: 'All instead of the old preset', criteria: { search: 'private' } },
  ])('binds $name independently from older history', ({ criteria }) => {
    const { tabs, open } = world();
    const id = open('widgets');
    const memory = pageMemoryOf(tabs, id, ALWAYS);
    const go = (contribution: string) => tabs.open({ route: { plugin: 'acme', contribution, params: {} } }, { how: 'here', source: 'test' });
    memory.write({ search: 'private', filter: 'needs-attention' });
    go('gadgets');
    go('widgets');
    memory.write(criteria);
    memory.legacyFilterScope(memory.read())!.bind('east');

    tabs.back(id);
    tabs.back(id);
    expect(memory.boundLegacyFilterScope(memory.read())).toBeUndefined();
    memory.legacyFilterScope(memory.read())!.bind('west');
    tabs.forward(id);
    tabs.forward(id);
    expect(memory.boundLegacyFilterScope(memory.read())).toBe('east');
  });

  it.each([
    { name: 'scoped filters', replacement: { listFilters: { version: 1, text: 'private', clauses: [], contextKey: 'west' } } },
    { name: 'a corrupt scoped filter record', replacement: { listFilters: null } },
    { name: 'a corrupt quick filter', replacement: { filter: {} } },
  ])('does not carry legacy scope through $name', ({ replacement }) => {
    const { tabs, open } = world();
    const memory = pageMemoryOf(tabs, open('widgets'), ALWAYS);
    const legacy = { search: 'private', filter: 'needs-attention' };
    memory.write(legacy);
    memory.legacyFilterScope(memory.read())!.bind('east');

    memory.write({ ...legacy, ...replacement });
    expect(memory.boundLegacyFilterScope(memory.read())).toBeUndefined();
    expect(memory.legacyFilterScope(memory.read())).toBeUndefined();
    memory.write(legacy);
    expect(memory.boundLegacyFilterScope(memory.read())).toBeUndefined();
  });

  it('comes back with the tab when the tab is closed and reopened', () => {
    const { tabs, open } = world();
    const id = open('widgets');
    open('gadgets');
    pageMemoryOf(tabs, id, ALWAYS).write(SORT);

    tabs.close(id);
    expect(tabs.selectors.tab(tabs.getSnapshot(), id)).toBeUndefined();
    expect(tabs.reopen()).toMatchObject({ status: 'done' });
    expect(pageMemoryOf(tabs, id, ALWAYS).read()).toEqual(SORT);
  });

  it('is kept when the keep-alive cap lets the page go: the page is unmounted, the tab is not, and the page that is drawn again reads it', () => {
    const { tabs, open } = world({ cap: 1 });
    const first = open('widgets', 'north');
    pageMemoryOf(tabs, first, ALWAYS).write(SORT);
    const second = open('widgets', 'south');

    expect(tabs.selectors.mounted(tabs.getSnapshot())).not.toContain(first);
    expect(tabs.selectors.tab(tabs.getSnapshot(), second)).toBeDefined();
    expect(pageMemoryOf(tabs, first, ALWAYS).read()).toEqual(SORT);
  });

  it('reads nothing, and writes nothing, for a tab that is gone', () => {
    const { tabs, open } = world();
    const id = open('widgets');
    tabs.close(id);
    const memory = pageMemoryOf(tabs, id, ALWAYS);

    expect(memory.read()).toBeUndefined();
    expect(() => {
      memory.write(SORT);
    }).not.toThrow();
    expect(memory.read()).toBeUndefined();
  });
});

describe('usePageMemory: the memory of a page the window draws', () => {
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
  });

  // A page that leaves its memory where the test reaches it, by the page it is drawn for: what it reads and writes is what a list's search, sort and scroll read and write.
  function Kept({ tabs, id, name, memories }: { readonly tabs: TabsStore; readonly id: TabId; readonly name: string; readonly memories: Map<string, TabPageMemory> }) {
    const memory = usePageMemory(tabs, id);
    useLayoutEffect(() => {
      memories.set(name, memory);
    }, [memories, name, memory]);
    return createElement('p', null, name);
  }

  it('gives the page the tab left, held on screen while the page it moved to loads, what it had, and lets it write nothing into the page the tab is at', () => {
    vi.useFakeTimers();
    const { tabs, open } = world();
    const id = open('widgets');
    const memories = new Map<string, TabPageMemory>();
    render(createElement(Shell, {
      registration: { plugin: { name: 'Acme plugin' } },
      tabs,
      renderPage: ({ id: tab, location }) => createElement(Kept, { tabs, id: tab, name: location.route.kind === 'extension-view' ? '' : location.route.contribution, memories }),
      empty: null,
    }));
    act(() => {
      memories.get('widgets')?.write(SORT);
    });
    act(() => {
      tabs.navigate(id, { route: { plugin: 'acme', contribution: 'gadgets', params: {} } });
    });

    // The page the tab left is still drawn: the page it moved to never says it settled.
    const widgets = memories.get('widgets');
    expect(document.querySelector('[data-page-layer="held"]')).toHaveTextContent('widgets');
    expect(widgets?.read()).toEqual(SORT);
    // What it writes now (a scroll that came to rest, a search that is applied) is not the state of the page the tab is at.
    widgets?.write({ ...SORT, scroll: { top: 40, left: 0 } });
    expect(held(tabs, id)).toBeNull();
    expect(memories.get('gadgets')?.read()).toBeNull();

    // Back while it is held: it is the tab's page again, and reads and writes its entry.
    act(() => {
      tabs.back(id);
    });
    expect(widgets?.read()).toEqual(SORT);
    widgets?.write({ ...SORT, search: 'w' });
    expect(held(tabs, id)).toEqual({ ...SORT, search: 'w' });
  });

  type Item = { readonly key: string; readonly name: string };
  const LIST: ListPageDefinition<Item> = {
    title: 'Items',
    nouns: { one: 'Item', other: 'Items' },
    columns: [{ id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => row.name, sortKey: (row) => row.name }],
    lines: 1,
    getRowKey: (row) => row.key,
    searchText: (row) => row.name,
    defaultSort: { column: 'name', direction: 'ascending' },
  };

  // A list in the window, with the memory the window gives a page: where its search and the position of its table are written.
  function Listed({ tabs, id }: { readonly tabs: TabsStore; readonly id: TabId }) {
    const memory = usePageMemory(tabs, id);
    return createElement(ListPage<Item>, { definition: LIST, source: { state: { kind: 'ready' }, rows: [{ key: 'a', name: 'alpha' }], complete: true, refreshing: false, refresh: async () => undefined }, memory });
  }

  it('lets a list the tab left write nothing into the page the tab is at: where its table came to rest while it is held on screen is not that page\'s', () => {
    vi.useFakeTimers();
    const { tabs, open } = world();
    const id = open('widgets');
    render(createElement(Shell, {
      registration: { plugin: { name: 'Acme plugin' }, layout: 'pane' },
      tabs,
      renderPage: ({ id: tab, location }) => (location.route.kind !== 'extension-view' && location.route.contribution === 'widgets' ? createElement(Listed, { tabs, id: tab }) : createElement('p', null, 'gadgets')),
      empty: null,
    }));
    const table = screen.getByRole('region', { name: 'Items' });
    table.scrollTop = 240;
    fireEvent.scroll(table);
    // The tab moves before the scrolling came to rest, by nothing pressed in the page (an entry of the sidebar), and the page it moves to never settles.
    act(() => {
      tabs.navigate(id, { route: { plugin: 'acme', contribution: 'gadgets', params: {} } });
    });
    act(() => {
      vi.advanceTimersByTime(SCROLL_SETTLE_MS);
    });

    expect(document.querySelector('[data-page-layer="held"]')).toContainElement(table);
    expect(held(tabs, id)).toBeNull();
  });
});
