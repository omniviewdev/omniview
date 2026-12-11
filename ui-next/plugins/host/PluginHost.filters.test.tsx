import { Link, MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useSyncExternalStore } from 'react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import type * as Wails from '@wailsio/runtime';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { FELT_MS } from '../../page/useRefreshFeedback';
import { createPanelStore, type PanelStore, type TabsStore } from '../../shell';
import { installPopover, teardown } from '../../shell/notices/testing';
import type { LoadedSession } from '../../shell/session';
import { admitOrThrow } from '../contract/admit';
import type { DetailPageV1, FilterListPageV1, ListFilterSource, ListPageV1 } from '../contract/v1';
import { acme, answering, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
import { pluginSource } from './homeTesting';
import { listProviderAccess } from './listProviderAccess';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import { NO_ROUTE } from './route';

const snapshotWire = vi.hoisted(() => vi.fn<(method: string, ...args: unknown[]) => unknown>());
vi.mock('@wailsio/runtime', async load => {
  const wails = await load<typeof Wails>();
  return { ...wails, Call: {
    ...wails.Call,
    // eslint-disable-next-line @typescript-eslint/promise-function-async -- An async wrapper drops Wails' cancellation methods.
    ByName: (method: string, ...args: unknown[]) => args[0] === 'snapshot-owner'
      ? wails.CancellablePromise.resolve(snapshotWire(method.slice(method.lastIndexOf('.') + 1), ...args))
      : wails.Call.ByName(method, ...args),
  } };
});

Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 1117 });

const noShells: readonly never[] = [];
const base = widgetPage('Widgets', answering(WIDGETS));
const detail: DetailPageV1 = {
  kind: 'detail',
  definition: { kind: 'Widget', tile: { icon: 'box' }, identity: { name: 'name' }, list: { page: 'widgets', label: 'Widgets' }, tabs: [{ id: 'overview', label: 'Overview' }] },
  usePage: () => ({ source: { state: { kind: 'ready' }, refreshing: false, refresh: async () => undefined,
    view: { tabs: { overview: { kind: 'overview', sections: [] } } } } }),
};

function filtered(contextKey = 'scope/target', received: 'none' | 'snapshot' = 'snapshot') {
  const usePage = vi.fn<FilterListPageV1<Widget>['usePage']>((ctx) => {
    const { source, frame } = base.usePage(ctx);
    return { frame, source: { ...source, filtering: { contextKey, access: 'readable', received, enumeration: received === 'none' ? 'unknown' : 'exhausted' } } };
  });
  const page: FilterListPageV1<Widget> = {
    kind: 'filter-list',
    definition: {
      title: base.definition.title, nouns: base.definition.nouns, lines: base.definition.lines,
      getRowKey: base.definition.getRowKey, searchText: base.definition.searchText,
      columns: [{ id: 'name', header: 'Name', fit: 'flex', width: 160, text: (row) => row.name,
        cell: (row) => <Link to={{ page: 'widget', params: { name: row.name } }}>{row.name}</Link> }],
      filters: { fields: [{ id: 'node', label: 'Node', kind: 'string', suggest: 'observed', read: (row) => `${row.key}-node` }] },
    },
    usePage,
  };
  return { page, usePage };
}

function entry(page: FilterListPageV1<Widget> | ListPageV1<Widget>, generation: string): PluginEntry {
  const contribution = acme({ pages: { ...acme().pages, widgets: page, widget: detail } });
  return { id: 'acme', name: 'Acme', phase: 'ready', generation, contribution: admitOrThrow({ contributionV1: contribution }) };
}

function mount(initial: PluginEntry, panel?: PanelStore) {
  const entries = [initial];
  const plugins = pluginSource(entries);
  let store: TabsStore | undefined;
  const session = startedOn(entries);
  const captured: LoadedSession | undefined = session === undefined ? undefined : {
    ...session,
    attach: (parts) => {
      store = parts.tabs as TabsStore;
      return session.attach(parts);
    },
  };
  render(
    <MenuHost>
      <PluginHost plugins={plugins} inventory="ready" link={NO_ROUTE} session={captured} panel={panel} onRetry={vi.fn()} onRetryInventory={vi.fn()}
        terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }} />
    </MenuHost>,
  );
  return { user: userEvent.setup(), tabs: () => store!, replace: (next: PluginEntry) => {
    act(() => {
      plugins.set([next]); 
    }); 
  } };
}

async function chooseNode(user: UserEvent, name: string) {
  await user.click(screen.getByRole('button', { name: 'Add filter' }));
  const panel = screen.getByRole('dialog', { name: 'Filter fields' });
  const section = panel.querySelector<HTMLButtonElement>('button[data-ov-filter-section="node"]');
  if (section === null) {
    throw new Error('No Node filter section');
  }

  await user.click(section);
  await user.click(await within(screen.getByRole('group', { name: 'Node values' })).findByRole('checkbox', { name }));
  await user.keyboard('{Escape}');
}

const READABLE_FILTERING = { contextKey: 'east', received: 'snapshot', enumeration: 'exhausted', access: 'readable' } as const;

function liveFiltering(initial: ListFilterSource<Widget>['filtering']) {
  let evidence = initial;
  const subscribers = new Set<() => void>();
  const subscribe = (notify: () => void) => {
    subscribers.add(notify);
    return () => {
      subscribers.delete(notify);
    };
  };

  const getSnapshot = () => evidence;
  return {
    useFiltering: () => useSyncExternalStore(subscribe, getSnapshot),
    publish(next: typeof initial) {
      evidence = next;
      for (const notify of subscribers) {
        notify();
      }
    },
  };
}

const nativeShowModal = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal');
beforeAll(() => {
  installPopover();
  if (typeof HTMLDialogElement.prototype.showModal !== 'function') {
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', { configurable: true, value: function showModal(this: HTMLDialogElement) {
      this.setAttribute('open', '');
    } });
  }
});
afterAll(() => {
  teardown();
  if (nativeShowModal === undefined) {
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
  }
});
afterEach(cleanup);

describe('a filter list under contributionV1', () => {
  it('preserves its resource link and saved condition through detail and Back', async () => {
    const { user } = mount(entry(filtered().page, 'new'));
    await chooseNode(user, 'b-node');
    expect(screen.queryByRole('link', { name: 'alpha' })).toBeNull();
    const link = screen.getByRole('link', { name: 'beta' });
    expect(link).toHaveAttribute('href', '#/acme/widget?name=beta');
    await user.click(link);
    expect(screen.getByRole('heading', { name: 'beta' })).toBeVisible();
    expect(screen.getByRole('treeitem', { name: 'Widgets', selected: true })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(screen.getByRole('link', { name: 'beta' })).toBeVisible();
    expect(screen.queryByRole('link', { name: 'alpha' })).toBeNull();
  });

  it('withholds a malformed provider descriptor without breaking the live list', async () => {
    const { page } = filtered();
    const offered: FilterListPageV1<Widget> = {
      ...page,
      definition: { ...page.definition, filters: {
        ...page.definition.filters, pinned: ['class'],
        fields: [...page.definition.filters.fields, {
          id: 'class', label: 'Class', kind: 'provider-choice', options: [{ value: 'active', label: 'Active' }],
        }],
      } },
      usePage: (context) => {
        const view = page.usePage(context);
        return { ...view, source: { ...view.source, providerQuery: null as unknown as ListFilterSource<Widget>['providerQuery'] } };
      },
    };
    const { user } = mount(entry(offered, 'new'));
    await user.click(screen.getByRole('button', { name: 'Class' }));
    const editor = within(screen.getByRole('group', { name: 'Class values' }));
    expect(editor.getByRole('status')).toHaveTextContent('Snapshot scope is not available.');
    expect(editor.queryByRole('checkbox')).toBeNull();
    expect(screen.getByRole('link', { name: 'alpha' })).toBeVisible();
  });

  it('uses the published scope and path even if the owner edits its descriptor before opening', async () => {
    const path = ['status', 'class'];
    const selected = ['West'];
    const scope = [{ dimension: 'region', match: 'oneOf', values: selected }];
    const descriptor = { field: 'class', contextKey: 'original', scopeLabel: 'West', qualifierLabel: 'Region',
      qualifierDimension: 'region', representationRevision: '1', path, target: {
        route: { connection: 'east' }, provider: 'registry', authority: 'owner', type: 'Widget', representation: 'class', scope,
      } };
    const access = listProviderAccess('snapshot-owner', 'east', descriptor);
    selected[0] = 'East';
    path[1] = 'anotherField';
    if (access === undefined || !('reader' in access)) {
      throw new Error('The scoped descriptor was not admitted.');
    }

    const reader = access.reader();
    snapshotWire.mockReturnValueOnce({ viewId: 'held' }).mockReturnValueOnce({
      count: { kind: 'exact', value: '1' }, truncated: false, source: { observedAt: '2026-12-04T09:45:30Z' },
      facet: { id: 'class', buckets: [{ value: { kind: 'string', value: 'active' }, count: '1' }], missingCount: '0', nullCount: '0', otherCount: '0' },
    });
    try {
      const result = await reader.read([], new AbortController().signal, false);
      expect(result).toMatchObject({ kind: 'ready', count: '1' });
      expect(snapshotWire).toHaveBeenCalledWith('OpenSourceView', 'snapshot-owner', {
        targetId: 'list-facet', updates: 'none', retainOnly: true,
        target: { ...descriptor.target, scope: [{ dimension: 'region', match: 'oneOf', values: ['West'] }] },
      });
      const query = snapshotWire.mock.calls.find(([name]) => name === 'QueryOnce')?.[2];
      expect(typeof query === 'string' ? JSON.parse(query) : query).toMatchObject({
        sourceViewId: 'held',
        targets: [{ scope: [{ dimension: 'region', match: 'oneOf', values: ['West'] }] }],
        facet: { path: [{ kind: 'member', name: 'status' }, { kind: 'member', name: 'class' }] },
      });
    } finally {
      reader.close();
    }

    await waitFor(() => {
      expect(snapshotWire).toHaveBeenCalledWith('CloseSourceView', 'snapshot-owner', 'held');
    });
  });

  it.each(['Node', 'text'] as const)('blocks same-tab rollback with saved %s until the user clears it', async (kind) => {
    const old = { ...base, usePage: vi.fn(base.usePage) };
    const { user, replace } = mount(entry(filtered().page, 'new'));
    if (kind === 'Node') {
      await chooseNode(user, 'a-node');
    } else {
      await user.type(screen.getByRole('searchbox', { name: 'Search Widgets' }), 'alpha{Enter}');
    }

    expect(screen.queryByRole('link', { name: 'beta' })).toBeNull();
    replace(entry(old, 'old'));
    expect(old.usePage).not.toHaveBeenCalled();
    expect(screen.queryByRole('table', { name: 'Widgets' })).toBeNull();
    expect(screen.getByRole('alert')).toHaveTextContent('This plugin version cannot apply the saved filters');
    await user.click(screen.getByRole('button', { name: 'Clear saved filters' }));
    expect(old.usePage).toHaveBeenCalled();
    expect(screen.getByRole('cell', { name: 'alpha' })).toBeVisible();
    expect(screen.getByRole('cell', { name: 'beta' })).toBeVisible();
  });

  it('does not reopen an untouched legacy search under a different scope after remount', async () => {
    const { user, replace } = mount(entry(base, 'old'));
    await user.type(screen.getByRole('searchbox', { name: 'Search Widgets' }), 'alpha{Enter}');
    replace(entry(filtered('scope/first').page, 'new-first'));
    expect(screen.getByRole('link', { name: 'alpha' })).toBeVisible();
    expect(screen.queryByRole('link', { name: 'beta' })).toBeNull();

    replace(entry(filtered('scope/second').page, 'new-second'));
    expect(screen.getByRole('alert')).toHaveTextContent('Saved filters belong to a different data scope');
    expect(screen.queryByRole('searchbox')).toBeNull();
    expect(screen.queryByRole('table', { name: 'Widgets' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Clear saved filters' }));
    expect(screen.getByRole('link', { name: 'beta' })).toBeVisible();
  });

  it('unobserved legacy state works, but rollback cannot prove a legacy binding made by the new renderer', async () => {
    const old = { ...base, usePage: vi.fn(base.usePage) };
    const { user, replace } = mount(entry(old, 'old'));
    await user.type(screen.getByRole('searchbox', { name: 'Search Widgets' }), 'alpha{Enter}');
    replace(entry(old, 'old-reloaded'));
    expect(screen.getByRole('searchbox', { name: 'Search Widgets' })).toHaveValue('alpha');
    expect(screen.queryByRole('cell', { name: 'beta' })).toBeNull();

    replace(entry(filtered().page, 'new'));
    expect(screen.getByRole('link', { name: 'alpha' })).toBeVisible();
    old.usePage.mockClear();
    replace(entry(old, 'old-rolled-back'));
    expect(old.usePage).not.toHaveBeenCalled();
    expect(screen.getByRole('alert')).toHaveTextContent('This plugin version cannot apply the saved filters');
    await user.click(screen.getByRole('button', { name: 'Clear saved filters' }));
    expect(old.usePage).toHaveBeenCalled();
    expect(screen.getByRole('cell', { name: 'beta' })).toBeVisible();
  });

  it.each([
    ['scope replacement', 'Saved filters belong to a different data scope'],
    ['rollback', 'This plugin version cannot apply the saved filters'],
  ] as const)('guards legacy state on %s after an unobserved seeded visit', async (outcome, message) => {
    const old = { ...base, usePage: vi.fn(base.usePage) };
    const { user, tabs, replace } = mount(entry(old, 'old'));
    await user.type(screen.getByRole('searchbox', { name: 'Search Widgets' }), 'alpha{Enter}');
    const store = tabs();
    const id = store.getSnapshot().active!;
    const scrolled = { search: 'alpha', scroll: { top: 40, left: 0 } };
    act(() => {
      store.setPageState(id, scrolled); 
    });
    const go = (contribution: string, params: Record<string, string> = {}) => {
      act(() => {
        expect(store.open({ route: { plugin: 'acme', contribution, params } }, { how: 'here', source: 'test' })).toMatchObject({ status: 'done', id });
      });
    };

    replace(entry(filtered('east').page, 'filtered-east'));
    expect(screen.getByRole('link', { name: 'alpha' })).toBeVisible();
    expect(store.selectors.tab(store.getSnapshot(), id)?.pageState).toEqual(scrolled);
    go('widget', { name: 'alpha' });
    replace(entry(filtered('pending', 'none').page, 'filtered-pending'));
    go('widgets');
    expect(screen.getByRole('status', { name: 'Loading Widgets' })).toBeInTheDocument();
    expect(screen.getByRole('searchbox')).toHaveAttribute('aria-busy', 'true');
    expect(store.selectors.tab(store.getSnapshot(), id)?.pageState).toEqual({ search: 'alpha' });
    go('widget', { name: 'alpha' });

    old.usePage.mockClear();
    replace(outcome === 'rollback' ? entry(old, 'rolled-back') : entry(filtered('west').page, 'filtered-west'));
    go('widgets');
    expect(screen.getByRole('alert')).toHaveTextContent(message);
    expect(screen.queryByRole('searchbox')).toBeNull();
    expect(screen.queryByRole('table', { name: 'Widgets' })).toBeNull();
    expect(old.usePage).not.toHaveBeenCalled();
  });

  it('keeps the real Refresh button and operation slot through handoff, and blocks refresh on denial', async () => {
    vi.useFakeTimers();
    try {
      const ready = READABLE_FILTERING;
      const { publish, useFiltering } = liveFiltering(ready);
      let complete: (() => void) | undefined;

      const retry = vi.fn();
      const refresh = vi.fn(async () => {
        publish({ contextKey: 'pending', received: 'none', enumeration: 'unknown', access: 'unavailable' });
        const { promise, resolve } = Promise.withResolvers<void>();
        complete = resolve;
        return promise;
      });
      const definition = filtered().page.definition;
      const page: FilterListPageV1<Widget> = {
        kind: 'filter-list',
        definition: { ...definition, commands: { primary: { id: 'action', label: 'Act on widgets', onSelect: vi.fn() } } },
        usePage(context) {
          const filtering = useFiltering();
          const view = base.usePage(context);
          const state = filtering.access === 'denied' ? { kind: 'failed', retry } as const
            : filtering.received === 'none' ? { kind: 'loading' } as const : view.source.state;
          return { ...view, source: { ...view.source, filtering, state, refresh } };
        },
      };

      mount(entry(page, 'new'));
      const refreshButton = screen.getByRole('button', { name: 'Refresh Widgets' });
      expect(screen.getByRole('button', { name: 'Act on widgets' })).toBeVisible();
      act(() => {
        refreshButton.focus(); 
      });
      fireEvent.click(refreshButton);
      expect(refresh).toHaveBeenCalledOnce();
      expect(screen.getByRole('button', { name: 'Refresh Widgets' })).toBe(refreshButton);
      expect(refreshButton).toHaveFocus();
      expect(refreshButton).toHaveAttribute('aria-disabled', 'true');
      expect(screen.getByText('Refreshing…')).toBeVisible();
      expect(screen.getAllByRole('row')).toHaveLength(1);
      expect(screen.getByRole('searchbox')).toHaveAttribute('aria-busy', 'true');
      expect(screen.queryByRole('button', { name: 'Act on widgets' })).toBeNull();

      // A fresh publication may have a new binding; that does not replace the page-level utility.
      await act(async () => {
        publish({ ...ready, contextKey: 'west' });
        complete!();
      });
      act(() => {
        vi.advanceTimersByTime(FELT_MS); 
      });
      expect(screen.getByRole('button', { name: 'Refresh Widgets' })).toBe(refreshButton);
      expect(refreshButton).toHaveFocus();
      expect(refreshButton).not.toHaveAttribute('aria-disabled', 'true');
      expect(screen.getByRole('button', { name: 'Act on widgets' })).toBeVisible();
      fireEvent.click(refreshButton);
      expect(refresh).toHaveBeenCalledTimes(2);

      await act(async () => {
        publish({ contextKey: 'revoked', received: 'none', enumeration: 'unknown', access: 'denied' });
        complete!();
      });
      act(() => {
        vi.advanceTimersByTime(FELT_MS); 
      });
      expect(screen.getByRole('alert')).toHaveTextContent('Access to Widgets denied');
      expect(refreshButton).toHaveAttribute('aria-disabled', 'true');
      expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
      expect(screen.queryByRole('button', { name: 'Act on widgets' })).toBeNull();
      fireEvent.click(refreshButton);
      expect(refresh).toHaveBeenCalledTimes(2);
      expect(retry).not.toHaveBeenCalled();
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });

  it.each([
    ['same scope', { ...READABLE_FILTERING, received: 'page', enumeration: 'partial' }, 2],
    ['access denied', { ...READABLE_FILTERING, access: 'denied', received: 'none', enumeration: 'unknown' }, 1],
    ['new scope', { ...READABLE_FILTERING, contextKey: 'west' }, 1],
  ] as const)('checks the originating list before retrying a header command: %s', async (_, next, calls) => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    try {
      const { useFiltering, publish } = liveFiltering(READABLE_FILTERING);
      const command = vi.fn().mockImplementationOnce(() => {
        throw new Error('Widget command failed');
      });
      const definition = filtered().page.definition;
      const page: FilterListPageV1<Widget> = {
        kind: 'filter-list',
        definition: { ...definition, commands: { primary: { id: 'sync', label: 'Sync widgets', onSelect: command } } },
        usePage(context) {
          const filtering = useFiltering();
          const view = base.usePage(context);
          return { ...view, source: { ...view.source, filtering } };
        },
      };
      const { user } = mount(entry(page, 'new'));
      await user.click(screen.getByRole('button', { name: 'Sync widgets' }));
      const toast = await screen.findByRole('alert', { name: 'Error: Operation failed' });
      act(() => {
        publish(next);
      });
      await user.click(within(toast).getByRole('button', { name: 'Retry' }));
      expect(command).toHaveBeenCalledTimes(calls);
    } finally {
      report.mockRestore();
    }
  });

  it('offers Add filter only while the page is visible and checks visibility again before opening it', async () => {
    const panel = createPanelStore();
    const { user } = mount(entry(filtered().page, 'new'), panel);
    const search = async () => {
      await user.click(screen.getByRole('button', { name: /^Search/ }));
      await user.keyboard('>add filter');
      return within(screen.getByRole('dialog', { name: 'Search' }));
    };

    const command = { name: /^Command: Add filter/ };
    const maximize = () => {
      act(() => {
        panel.toggleMaximized();
      });
    };

    const palette = await search();
    expect(await palette.findByRole('option', command)).toBeVisible();
    maximize();
    expect(palette.queryByRole('option', command)).toBeNull();
    maximize();
    expect(await palette.findByRole('option', command)).toBeVisible();

    fireEvent.keyDown(palette.getByRole('combobox'), { key: 'Enter' });
    expect(screen.queryByRole('dialog', { name: 'Search' })).toBeNull();
    maximize();
    const turn = Promise.withResolvers<void>();
    setTimeout(turn.resolve, 0);
    await act(async () => turn.promise);
    expect(screen.queryByRole('dialog', { name: 'Filter fields', hidden: true })).toBeNull();

    maximize();
    const restored = await search();
    await user.click(await restored.findByRole('option', command));
    expect(await screen.findByRole('dialog', { name: 'Filter fields' })).toBeVisible();
  });

  it('does not broaden a saved legacy predicate that the new catalog cannot migrate', async () => {
    const old: ListPageV1<Widget> = { ...base, definition: { ...base.definition, quickFilters: {
      label: 'Archive', filters: [{ id: 'archived', label: 'Archived', tone: 'muted', test: (row) => row.key === 'b' }],
    } } };
    const { user, replace } = mount(entry(old, 'old'));
    await user.click(screen.getByRole('button', { name: /^Archived/ }));
    expect(screen.queryByRole('cell', { name: 'alpha' })).toBeNull();
    const next = filtered();
    replace(entry(next.page, 'new'));
    expect(next.usePage).not.toHaveBeenCalled();
    expect(screen.getByRole('alert')).toHaveTextContent('Unavailable filter');
    await user.click(screen.getByRole('button', { name: 'Clear saved filters' }));
    expect(screen.getByRole('link', { name: 'alpha' })).toBeVisible();
  });

  it('withholds rows when a filter hook answers without authority evidence', () => {
    const missingEvidence = { ...filtered().page, usePage: base.usePage } as unknown as FilterListPageV1<Widget>;
    mount(entry(missingEvidence, 'incomplete'));
    expect(screen.getByRole('alert')).toHaveTextContent('This plugin did not supply a valid filtering source');
    expect(screen.queryByRole('table')).toBeNull();
    expect(screen.queryByRole('link', { name: 'alpha' })).toBeNull();
  });
});
