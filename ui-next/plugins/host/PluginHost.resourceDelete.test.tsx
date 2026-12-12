import { MenuHost } from '@omniviewdev/kit';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useLayoutEffect, useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { executeResourceDelete } from '../../../packages/omniviewdev-runtime/src/resource/v2/delete';
import type { TabsStore } from '../../shell';
import { createNoticesStore } from '../../shell/core/notices';
import { installPopover, teardown } from '../../shell/notices/testing';
import type { LoadedSession } from '../../shell/session';
import { admitOrThrow } from '../contract/admit';
import type { ContextV1, DetailPageV1, FilterListPageV1, ListFilterField, ListFilterSource, ListPageDefinition, ListPageViewV1, ListSelectionActionV1, ResourceDeleteTargetV1 } from '../contract/v1';
import { acme, answering, startedOn, widgetPage, type Widget } from '../testing';
import type { ConnectionsApi } from './connections/api';
import { pluginSource, unusedVerbs } from './homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import { createResourceDeletes, deleteIdentity, ResourceDeleteQuestion } from './resourceDelete';
import type { HostRoute } from './route';

vi.mock(import('../../../packages/omniviewdev-runtime/src/resource/v2/delete'), async original => ({
  ...await original(), executeResourceDelete: vi.fn(),
}));

const execute = vi.mocked(executeResourceDelete);
const route = (page: string, params = {}): HostRoute => ({ plugin: 'acme', page, connection: 'north', params });
const noShells = Object.freeze([]);
const rowTarget = (name: string, incarnation: string | undefined, expectedRevision = '7'): ResourceDeleteTargetV1 => ({
  name, kind: 'Widget', scope: 'Bay 2', expectedRevision,
  reference: {
    address: { provider: 'acme', authority: 'workshop', type: 'widget', scope: [{ dimension: 'bay', value: '2' }], id: name },
    ...(incarnation === undefined ? {} : { incarnation }),
  },
});

type Row = Widget & { readonly incarnation: string | undefined; readonly revision?: string; readonly unavailable?: boolean; readonly terminating?: boolean };
const ALPHA: Row = { key: 'a', name: 'alpha', incarnation: 'first-alpha' };
const BETA: Row = { key: 'b', name: 'beta', incarnation: 'first-beta' };
const GAMMA: Row = { key: 'c', name: 'gamma', incarnation: 'first-gamma' };

function resourceState<T>(initial: T) {
  let snapshot = initial;
  const listeners = new Set<() => void>();
  const subscribe = (listener: () => void) => {
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  };

  const read = () => snapshot;
  return {
    useValue() {
      return useSyncExternalStore(subscribe, read);
    },
    set(value: T) {
      snapshot = value;
      for (const listener of listeners) {
        listener();
      }
    },
  };
}

const READABLE_FILTERING = { contextKey: 'widgets/north', access: 'readable', received: 'snapshot', enumeration: 'exhausted' } as const;
const DENIED_FILTERING = { ...READABLE_FILTERING, access: 'denied', received: 'none', enumeration: 'unknown' } as const;

type Filters = {
  readonly useFiltering: () => ListFilterSource<Widget>['filtering'];
  readonly keyMode?: Extract<ListFilterField<Widget>, { kind: 'keyed' }>['keyMode'];
};

type ListOptions = {
  readonly deletion?: 'current' | 'legacy' | 'none';
  readonly selectionActions?: ReadonlyArray<ListSelectionActionV1<Widget>>;
  readonly rowMenu?: ListPageDefinition<Widget>['rowMenu'];
  readonly headerOutlet?: boolean;
  readonly selectionIdentity?: ListPageViewV1<Widget>['selectionIdentity'];
  readonly resolveDelete?: (row: Row) => ResourceDeleteTargetV1 | undefined;
  readonly captureTabs?: boolean;
  readonly filters?: Filters;
};

function scenario(link = route('widgets'), initialRows: readonly Row[] = [ALPHA, BETA], options: ListOptions = {}) {
  const { deletion = 'current', selectionActions, rowMenu, headerOutlet, selectionIdentity, resolveDelete, captureTabs = false, filters } = options;
  const rows = resourceState(initialRows);
  const detail = resourceState<Row | undefined>(ALPHA);
  const refresh = vi.fn<() => Promise<void>>(async () => undefined);
  const { useValue: useRows } = rows;
  const { useValue: useDetail } = detail;
  let askFromList: ContextV1['deleteResources'];
  const widgets = widgetPage('Widgets', function useWidgetsPage(context) {
    const current = useRows();
    const ask = context.deleteResources;
    useLayoutEffect(() => {
      askFromList = ask;
    }, [ask]);
    const list = answering(current)(context);
    return {
      ...list, source: { ...list.source, refresh },
      ...(headerOutlet ? { headerMenuOutlet: { point: 'actions', context: {} } } : {}),
      ...(selectionActions === undefined ? {} : { selectionActions }),
      ...(deletion === 'current' ? {
        selectionIdentity: selectionIdentity ?? ((widget: Widget) => {
          const { name, incarnation } = widget as Row;
          return rowTarget(name, incarnation).reference;
        }),
      } : {}),
      ...(deletion === 'none' ? {} : {
        deleteTarget: (row: Widget) => {
          const latest = current.find(candidate => candidate === row);
          if (latest === undefined) {
            return undefined;
          }

          return resolveDelete === undefined
            ? latest.unavailable ? undefined : rowTarget(latest.name, latest.incarnation, latest.revision)
            : resolveDelete(latest);
        },
      }),
    };
  });
  const definition = { ...widgets.definition, rowLabel: (row: Widget) => row.name, ...(rowMenu === undefined ? {} : { rowMenu }) };
  const { quickFilters: _legacy, ...structured } = definition;
  const filtered: FilterListPageV1<Widget> | undefined = filters === undefined ? undefined : {
    kind: 'filter-list',
    definition: {
      ...structured,
      filters: { fields: [{
        id: 'labels', label: 'Labels', kind: 'keyed',
        keys: () => ({ names: ['track'], complete: true }),
        read: row => row.key === 'a' ? 'stable' : 'canary',
        keyMode: filters.keyMode ?? (() => 'values'),
      }] },
    },
    usePage(context) {
      const filtering = filters.useFiltering();
      const view = widgets.usePage(context);
      return { ...view, source: { ...view.source, filtering } };
    },
  };
  const widget: DetailPageV1 = {
    kind: 'detail',
    definition: { kind: 'Widget', tile: { icon: 'box' }, list: { page: 'widgets', label: 'Widgets' }, identity: { name: 'name' }, tabs: [{ id: 'overview', label: 'Overview' }] },
    usePage(context) {
      const row = useDetail();
      if (row === undefined) {
        return { source: { state: { kind: 'not-found' }, view: undefined, refreshing: false, refresh } };
      }

      const target = rowTarget(row.name, row.incarnation);
      return {
        resourceReference: row.unavailable ? undefined : target.reference,
        source: {
          state: { kind: 'ready' }, refreshing: false, refresh,
          view: {
            state: { role: 'error', label: 'Needs repair' },
            operation: row.terminating ? { title: 'Termination', state: 'running', text: 'Resource is terminating' } : undefined,
            commands: context.deleteResources === undefined ? undefined : { danger: { id: 'delete', label: 'Delete', onSelect: () => context.deleteResources?.([target]) } },
            tabs: { overview: { kind: 'custom', content: `Observed ${row.incarnation}` } },
          },
        },
      };
    },
  };
  const entry: PluginEntry = {
    id: 'acme', name: 'Acme', phase: 'ready',
    contribution: admitOrThrow({ contributionV1: acme({ pages: {
      ...acme().pages,
      widgets: filtered ?? { ...widgets, definition },
      widget,
    } }) }),
  };
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [{ connection: { id: 'north', name: 'North lab' }, readiness: 'CONNECTED' }] }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  let tabs: TabsStore | undefined;
  const started = captureTabs ? startedOn([entry]) : undefined;
  const session: LoadedSession | undefined = started === undefined ? undefined : {
    ...started,
    attach(parts) {
      tabs = parts.tabs as TabsStore;
      return started.attach(parts);
    },
  };
  const props: PluginHostProps = {
    plugins: pluginSource([entry]), inventory: 'ready', link, connections: api, session,
    onRetry: vi.fn(), onRetryInventory: vi.fn(), terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
  };
  const host = (at: HostRoute) => <MenuHost><PluginHost {...props} link={at} /></MenuHost>;
  const view = render(host(link));
  return {
    user: userEvent.setup(), rows, detail, refresh,
    reload: () => tabs?.reload(),
    deleteFromList: (target: ResourceDeleteTargetV1) => askFromList?.([target]),
    open: (at: HostRoute) => {
      view.rerender(host(at));
    },
  };
}

const nativeShowModal = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal');

beforeEach(() => {
  execute.mockReset();
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(4000);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1000);
  const prototype = HTMLDialogElement.prototype;
  if (typeof prototype.showModal !== 'function') {
    Object.defineProperty(prototype, 'showModal', { configurable: true, writable: true, value: function showModal(this: HTMLDialogElement) {
      this.setAttribute('open', '');
    } });
  }
});

afterEach(() => {
  teardown();
  if (nativeShowModal === undefined) {
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
  }
});

const selected = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const bulk = () => screen.getByRole('button', { name: 'Delete selected' });
const inDialog = () => within(screen.getByRole('dialog'));

const copyNames: ListSelectionActionV1<Widget> = {
  id: 'copy-names', label: 'Copy selected names', icon: 'copy',
  onSelect: async rows => {
    await navigator.clipboard.writeText(rows.map(row => row.name).join('\n'));
  },
};

describe('plugin list selection commands', () => {
  it.each(['none', 'current'] as const)('copies the whole selection with Delete mode %s', async deletion => {
    const { user } = scenario(route('widgets'), [ALPHA, { ...BETA, unavailable: true }, GAMMA], {
      deletion, selectionActions: [copyNames], headerOutlet: deletion === 'current',
    });

    await screen.findByRole('checkbox', { name: 'Select beta' });
    expect(screen.queryByRole('button', { name: 'Copy selected names' })).not.toBeInTheDocument();
    await user.click(selected('beta'));
    await user.click(selected('alpha'));
    await user.click(screen.getByRole('button', { name: 'Copy selected names' }));
    expect(await navigator.clipboard.readText()).toBe('alpha\nbeta');

    if (deletion === 'current') {
      await user.click(bulk());
      expect(screen.getByText('Couldn’t delete resources')).toBeVisible();
    } else {
      expect(screen.queryByRole('button', { name: 'Delete selected' })).not.toBeInTheDocument();
    }

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(execute).not.toHaveBeenCalled();
  });

  it('admits an older row-menu bundle and keeps its menu without adding selection', async () => {
    installPopover();
    const { user } = scenario(route('widgets'), [ALPHA, BETA], {
      deletion: 'none',
      rowMenu: row => [{ kind: 'action', id: 'copy-name', label: 'Copy name', onSelect: async () => {
        await navigator.clipboard.writeText(row.name);
      } }],
    });

    const row = await screen.findByRole('row', { name: /beta/ });
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
    fireEvent.contextMenu(row, { button: 2, clientX: 40, clientY: 60 });
    await user.click(screen.getByRole('menuitem', { name: 'Copy name' }));
    expect(await navigator.clipboard.readText()).toBe('beta');
  });

  it('keeps one actionable command for duplicate IDs, with busy used as a spinner', async () => {
    const { user } = scenario(route('widgets'), [ALPHA, BETA], {
      selectionActions: [{ ...copyNames, busy: true }, { ...copyNames, label: 'Conflicting duplicate' }],
    });

    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    expect(screen.queryByRole('button', { name: 'Conflicting duplicate' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Copy selected names' }));
    expect(await navigator.clipboard.readText()).toBe('alpha');
  });

  it.each(['legacy', 'filtered'] as const)('retries a rejected command against the latest %s observation of the same selection', async kind => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const copy = vi.fn(async (rows: readonly Widget[]) => {
      await navigator.clipboard.writeText(rows.map(widget => (widget as Row).revision ?? widget.name).join('\n'));
    }).mockRejectedValueOnce(new Error('Clipboard was unavailable'));
    const { user, rows } = scenario(route('widgets'), [ALPHA, BETA], {
      selectionActions: [{ ...copyNames, onSelect: copy }],
      ...(kind === 'filtered' ? { filters: { useFiltering: () => READABLE_FILTERING } } : {}),
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(screen.getByRole('button', { name: 'Copy selected names' }));
    const retry = await screen.findByRole('button', { name: 'Retry' });

    act(() => {
      rows.set([{ ...ALPHA, revision: 'revised alpha' }, BETA]);
    });
    await user.click(retry);
    expect(await navigator.clipboard.readText()).toBe('revised alpha');
    report.mockRestore();
  });

  it('does not revive a selection Retry when the filter list regains read access', async () => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    try {
      const filtering = resourceState<ListFilterSource<Widget>['filtering']>(READABLE_FILTERING);
      const copy = vi.fn<(rows: readonly Widget[]) => Promise<void>>().mockRejectedValueOnce(new Error('Clipboard was unavailable'));
      const { user } = scenario(route('widgets'), [ALPHA, BETA], {
        filters: { useFiltering: filtering.useValue },
        selectionActions: [{ ...copyNames, onSelect: copy }],
      });
      await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
      await user.click(screen.getByRole('button', { name: 'Copy selected names' }));
      const retry = await screen.findByRole('button', { name: 'Retry' });

      act(() => {
        filtering.set(DENIED_FILTERING);
      });
      expect(screen.queryByRole('checkbox', { name: 'Select alpha' })).toBeNull();
      act(() => {
        filtering.set(READABLE_FILTERING);
      });
      expect(selected('alpha')).toBeVisible();
      await user.click(retry);

      expect(await screen.findByText('The selection is no longer current. Select the rows again.')).toBeVisible();
      expect(copy).toHaveBeenCalledTimes(1);
    } finally {
      report.mockRestore();
    }
  });

  it('keeps a retired failure separate from another invocation’s Retry, and refuses stale Retry presses', async () => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const timeout = {
      type: 'omniview:resource/timeout', title: 'Timed out', status: 408, code: 'TIMEOUT', detail: 'The operation did not complete.',
    };
    const second = Promise.withResolvers<void>();
    const copy = vi.fn<(rows: readonly Widget[]) => Promise<void>>().mockRejectedValueOnce(timeout).mockReturnValueOnce(second.promise);
    const { user, rows } = scenario(route('widgets'), [ALPHA, BETA], {
      selectionActions: [{ ...copyNames, onSelect: copy }],
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(screen.getByRole('button', { name: 'Copy selected names' }));
    const retry = await screen.findByRole('button', { name: 'Retry' });

    await user.click(screen.getByRole('button', { name: 'Clear selection' }));
    await user.click(selected('beta'));
    await user.click(screen.getByRole('button', { name: 'Copy selected names' }));
    act(() => {
      rows.set([ALPHA, { ...BETA, incarnation: 'replacement' }]);
    });
    await act(async () => {
      second.reject(timeout);
    });

    const errors = screen.getAllByRole('alert', { name: /^Error: Timed out/ });
    expect(errors).toHaveLength(2);
    expect(errors.filter(error => within(error).queryByRole('button', { name: 'Retry' }) !== null)).toHaveLength(1);
    await user.click(retry);
    expect(await screen.findByText('The selection is no longer current. Select the rows again.')).toBeVisible();
    expect(copy).toHaveBeenCalledTimes(2);
    report.mockRestore();
  });

  it('refuses a Retry for the retired tab location when the same route reloads', async () => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const copy = vi.fn<(rows: readonly Widget[]) => Promise<void>>().mockRejectedValueOnce(new Error('Clipboard unavailable'));
    const { user, reload } = scenario(route('widgets'), [ALPHA, BETA], {
      selectionActions: [{ ...copyNames, onSelect: copy }], captureTabs: true,
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(screen.getByRole('button', { name: 'Copy selected names' }));
    const retry = await screen.findByRole('button', { name: 'Retry' });
    act(() => {
      expect(reload()).toMatchObject({ status: 'done' });
      fireEvent.click(retry);
    });

    expect(await screen.findByText('The selection is no longer current. Select the rows again.')).toBeVisible();
    expect(copy).toHaveBeenCalledTimes(1);
    report.mockRestore();
  });
});

describe('confirmed resource deletion in the window', () => {
  it('does not send caller mutations made after the approval snapshot', () => {
    const controller = createResourceDeletes(createNoticesStore());
    const owner = { id: 'acme', name: 'Acme', phase: 'ready', contribution: acme() } as const;
    const target = rowTarget('alpha', 'first-alpha');
    execute.mockImplementationOnce(async ({ targets }) => targets.map(item => ({ target: item, status: 'accepted', reference: item.reference })));
    controller.ask({
      owner, connection: 'north', name: 'North lab',
      current: () => true, stillReady: () => true, watch: () => () => undefined, refresh: () => undefined,
    }, [target]);
    target.reference.address.id = 'beta';
    target.reference.address.scope[0].value = '9';
    target.reference.incarnation = 'replacement';

    controller.confirm();
    expect(execute).toHaveBeenCalledWith({ pluginID: 'acme', route: { connection: 'north' }, targets: [
      expect.objectContaining({ reference: rowTarget('alpha', 'first-alpha').reference, expectedRevision: '7' }),
    ] });
  });

  it('confirms the exact row and connection and lets Cancel return to the row without deleting it', async () => {
    installPopover();
    const { user } = scenario();
    const checkbox = await screen.findByRole('checkbox', { name: 'Select alpha' });
    await user.click(selected('beta'));
    checkbox.focus();
    // Native input context menus belong to the input. Invoke the row's menu on the row itself.
    fireEvent.contextMenu(screen.getByRole('row', { name: /alpha/ }), { button: 2, clientX: 40, clientY: 60 });
    await user.click(screen.getByRole('menuitem', { name: 'Delete' }));

    const dialog = screen.getByRole('dialog', { name: 'Review deletion of Widget', description: /North lab/ });
    const targets = within(dialog).getByRole('list', { name: 'Resources to delete' });
    const target = within(targets).getByRole('listitem');
    expect(within(target).getByText('alpha')).toBeVisible();
    expect(within(target).getByText('Widget')).toBeVisible();
    expect(within(target).getByText('Bay 2')).toBeVisible();
    const cancel = within(dialog).getByRole('button', { name: 'Cancel' });
    expect(cancel).toHaveFocus();
    await user.click(cancel);
    expect(execute).not.toHaveBeenCalled();
    expect(checkbox).toHaveFocus();
    expect(selected('beta')).toBeChecked();
  });

  it.each([10, 50])('keeps all %i resources available to review with one keyboard scroll stop', async count => {
    const deletes = createResourceDeletes(createNoticesStore());
    const owner = { id: 'acme', name: 'Acme', phase: 'ready', contribution: acme() } as const;
    const longName = `component-${'x'.repeat(210)}-tail`;
    const longScope = `workspace-${'y'.repeat(210)}-tail`;
    const targets = Array.from({ length: count }, (_, index) => ({
      ...rowTarget(index === count - 1 ? longName : `component-${index + 1}`, `instance-${index}`),
      kind: index % 2 === 0 ? 'Widget' : 'Archive',
      scope: index === 0 ? undefined : index === count - 1 ? longScope : 'Bay 2',
    }));
    const user = userEvent.setup();
    render(
      <>
        <button type="button" onClick={() => {
          deletes.ask({
            owner, connection: 'north', name: 'North lab',
            current: () => true, stillReady: () => true, watch: () => () => undefined, refresh: () => undefined,
          }, targets);
        }}>Review deletion</button>
        <ResourceDeleteQuestion deletes={deletes} />
      </>,
    );

    const opener = screen.getByRole('button', { name: 'Review deletion' });
    await user.click(opener);
    const dialog = screen.getByRole('dialog', { name: `Review deletion of ${count} resources`, description: /North lab/ });
    const review = within(dialog).getByRole('region', { name: 'Review resources to delete' });
    const list = within(review).getByRole('list', { name: 'Resources to delete' });
    const rows = within(list).getAllByRole('listitem');
    expect(rows).toHaveLength(count);
    expect(within(dialog).getAllByText(/North lab/)).toHaveLength(1);
    expect(within(rows[0]).getByText('Widget')).toBeVisible();
    expect(within(rows[0]).queryByText('Bay 2')).not.toBeInTheDocument();
    expect(within(rows[count - 1]).getByText(longName)).toBeVisible();
    expect(within(rows[count - 1]).getByText(longScope)).toBeVisible();
    expect(within(rows[count - 1]).getByText('Archive')).toBeVisible();

    const cancel = within(dialog).getByRole('button', { name: 'Cancel' });
    expect(cancel).toHaveFocus();
    await user.tab({ shift: true });
    expect(review).toHaveFocus();
    await user.tab();
    expect(cancel).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(dialog).not.toBeInTheDocument();
    expect(opener).toHaveFocus();
    expect(execute).not.toHaveBeenCalled();
  });

  it('keeps pending locked, distinguishes reported outcomes, and removes only accepted rows from selection', async () => {
    const { user, refresh } = scenario(route('widgets'), [ALPHA, BETA, GAMMA]);
    await screen.findByRole('checkbox', { name: 'Select alpha' });
    const release = Promise.withResolvers<void>();
    execute.mockImplementationOnce(async ({ targets }) => {
      await release.promise;
      return [
        { target: targets[0], status: 'accepted', reference: targets[0].reference },
        { target: targets[1], status: 'uncertain', error: { type: 'omniview:resource/forbidden', title: 'Access denied', status: 403, code: 'FORBIDDEN', detail: 'You don’t have permission to delete this resource.', requestId: 'request-2' } },
        { target: targets[2], status: 'failed', error: { type: 'omniview:resource/forbidden', title: 'Access denied', status: 403, code: 'FORBIDDEN', detail: 'The operation is not permitted.', notDispatched: true } },
      ];
    });
    await user.click(selected('alpha'));
    await user.click(selected('beta'));
    await user.click(selected('gamma'));
    const trigger = bulk();
    await user.click(trigger);
    const dialog = screen.getByRole('dialog', { name: 'Review deletion of 3 resources' });
    const items = within(within(dialog).getByRole('list', { name: 'Resources to delete' })).getAllByRole('listitem');
    expect(items.map(item => within(item).getByText(/^(alpha|beta|gamma)$/).textContent)).toEqual(['alpha', 'beta', 'gamma']);
    expect(execute).not.toHaveBeenCalled();
    const confirm = inDialog().getByRole('button', { name: 'Continue to approval' });
    await user.click(confirm);
    expect(confirm).toHaveAttribute('aria-busy', 'true');
    fireEvent.click(confirm);
    fireEvent.click(inDialog().getByRole('button', { name: 'Close' }));
    fireEvent(dialog, new Event('cancel', { cancelable: true }));
    expect(dialog).toBeVisible();
    expect(execute).toHaveBeenCalledTimes(1);
    expect(execute).toHaveBeenCalledWith({ pluginID: 'acme', route: { connection: 'north' }, targets: [
      expect.objectContaining({ reference: rowTarget('alpha', 'first-alpha').reference, expectedRevision: '7' }),
      expect.objectContaining({ reference: rowTarget('beta', 'first-beta').reference, expectedRevision: '7' }),
      expect.objectContaining({ reference: rowTarget('gamma', 'first-gamma').reference, expectedRevision: '7' }),
    ] });

    await act(async () => {
      release.resolve();
    });
    const results = screen.getByRole('dialog', { name: 'Delete results', description: /1 of 3 deletion requests accepted on North lab/ });
    const list = within(results).getByRole('list', { name: 'Resource deletion results' });
    const [first, second, third] = within(list).getAllByRole('listitem');
    expect(first).toHaveTextContent('alpha');
    expect(first).toHaveTextContent('Requested');
    expect(second).toHaveTextContent('beta');
    expect(second).toHaveTextContent('Access denied');
    expect(second).toHaveTextContent('Unverified');
    expect(second).toHaveTextContent('Request ID: request-2');
    expect(third).toHaveTextContent('gamma');
    expect(third).toHaveTextContent('Not sent');
    expect(third).toHaveTextContent('Access denied');
    expect(third).toHaveTextContent('The operation is not permitted.');
    const done = within(results).getByRole('button', { name: 'Done' });
    expect(done).toHaveFocus();
    expect(within(results).queryByRole('button', { name: 'Continue to approval' })).not.toBeInTheDocument();
    await user.click(done);
    expect(trigger).toHaveFocus();
    expect(selected('alpha')).not.toBeChecked();
    expect(selected('beta')).toBeChecked();
    expect(selected('gamma')).toBeChecked();
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it.each(['current', 'legacy'] as const)('disables %s selection after a list context request is accepted', async deletion => {
    const { user, deleteFromList } = scenario(route('widgets'), [ALPHA, BETA], { deletion });
    execute.mockImplementationOnce(async ({ targets }) => targets.map(target => ({ target, status: 'accepted', reference: target.reference })));
    const checkbox = await screen.findByRole('checkbox', { name: 'Select alpha' });
    await user.click(checkbox);
    expect(bulk()).not.toHaveAttribute('aria-disabled', 'true');

    act(() => {
      deleteFromList(rowTarget('alpha', 'first-alpha'));
    });
    await user.click(inDialog().getByRole('button', { name: 'Continue to approval' }));

    expect(checkbox).toBeChecked();
    expect(bulk()).toHaveAttribute('aria-disabled', 'true');
  });

  it.each([
    { name: 'current', config: {} },
    { name: 'legacy', config: { deletion: 'legacy' } },
    { name: 'throwing witness', config: { selectionIdentity: () => {
      throw new Error('Identity unavailable');
    } } },
    { name: 'address-only witness', config: { selectionIdentity: (row: Widget) => rowTarget(row.name, undefined).reference } },
    { name: 'malformed witness', config: { selectionIdentity: (row: Widget) => {
      const { reference } = rowTarget(row.name, 'unverified');
      return { ...reference, address: { ...reference.address, authority: '' } };
    } } },
    { name: 'mixed opaque and native witnesses', config: { selectionIdentity: (row: Widget) => {
      const { reference } = rowTarget(row.name, 'replacement');
      return (row as Row).incarnation === 'replacement' ? reference : deleteIdentity(reference);
    } } },
  ] satisfies ReadonlyArray<{ name: string; config: ListOptions }>)('fences a reused row key ($name)', async ({ config }) => {
    const { user, rows } = scenario(route('widgets'), [ALPHA, BETA], config);
    await screen.findByRole('checkbox', { name: 'Select alpha' });
    await user.click(selected('alpha'));
    await user.click(selected('beta'));
    act(() => {
      rows.set([{ ...ALPHA, incarnation: 'replacement' }, BETA]);
    });
    expect(bulk()).toHaveAccessibleDescription('Some selected rows are hidden, changed, or unavailable. Clear selection or select rows again.');
    await user.click(bulk());
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(execute).not.toHaveBeenCalled();

    await user.click(selected('alpha'));
    await user.click(bulk());
    expect(screen.getByRole('dialog', { name: 'Review deletion of 2 resources' })).toBeVisible();
  });

  it('does not use an opaque witness as a receipt key', async () => {
    const unrelated = rowTarget(BETA.name, BETA.incarnation);
    const { user, deleteFromList } = scenario(route('widgets'), [ALPHA, BETA], {
      selectionIdentity: () => deleteIdentity(unrelated.reference),
    });
    execute.mockImplementationOnce(async ({ targets }) => targets.map(target => ({ target, status: 'accepted', reference: target.reference })));
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    act(() => {
      deleteFromList(unrelated);
    });
    await user.click(inDialog().getByRole('button', { name: 'Continue to approval' }));

    await user.click(bulk());
    expect(inDialog().getByText('alpha')).toBeVisible();
  });

  it.each(['current', 'legacy'] as const)('refuses %s Delete when a retained display object retargets', async deletion => {
    let incarnation = ALPHA.incarnation;
    const { user } = scenario(route('widgets'), [ALPHA, BETA], {
      deletion,
      selectionIdentity: row => rowTarget(row.name, incarnation).reference,
      resolveDelete: row => rowTarget(row.name, incarnation),
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    incarnation = 'replacement';
    await user.click(bulk());
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(execute).not.toHaveBeenCalled();
  });

  it.each(['bulk action', 'row menu'] as const)('rejects a target that conflicts with the displayed v2 witness in the %s', async entry => {
    installPopover();
    const { user } = scenario(route('widgets'), [ALPHA, BETA], {
      resolveDelete: row => rowTarget(row.name, 'replacement'),
    });

    if (entry === 'bulk action') {
      await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
      await user.click(bulk());
      expect(screen.getByText('Couldn’t delete resources')).toBeVisible();
    } else {
      const row = await screen.findByRole('row', { name: /alpha/ });
      fireEvent.contextMenu(row, { button: 2, clientX: 40, clientY: 60 });
      expect(screen.getByRole('menuitem', { name: 'Delete' })).toHaveAttribute('aria-disabled', 'true');
    }

    expect(screen.queryByRole('dialog', { name: /^Delete / })).not.toBeInTheDocument();
    expect(execute).not.toHaveBeenCalled();
  });

  it.each(['bulk action', 'row menu'] as const)('rechecks the displayed identity before an address-only confirmation from the %s', async entry => {
    installPopover();
    const { user, rows } = scenario(route('widgets'), [ALPHA, BETA], {
      selectionIdentity: row => (row as Row).incarnation ?? row.key,
      resolveDelete: row => ({ ...rowTarget(row.name, undefined), expectedRevision: undefined }),
    });
    if (entry === 'bulk action') {
      await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
      await user.click(bulk());
    } else {
      const row = await screen.findByRole('row', { name: /alpha/ });
      fireEvent.contextMenu(row, { button: 2, clientX: 40, clientY: 60 });
      await user.click(screen.getByRole('menuitem', { name: 'Delete' }));
    }

    const dialog = screen.getByRole('dialog', { name: 'Review deletion of Widget' });
    const confirm = within(dialog).getByRole('button', { name: 'Continue to approval' });
    act(() => {
      rows.set([{ ...ALPHA, incarnation: 'replacement' }, BETA]);
    });
    await user.click(confirm);
    expect(screen.getByText('Couldn’t delete resources')).toBeVisible();
    expect(dialog).not.toBeInTheDocument();
    expect(execute).not.toHaveBeenCalled();
  });

  it('verifies an unkeyed request at the source tail again before confirming', async () => {
    const resolveDelete = vi.fn((row: Row) => rowTarget(row.name, row.incarnation, row.revision));
    const { user, rows, deleteFromList } = scenario(route('widgets'), [ALPHA, BETA, GAMMA], { resolveDelete });
    await screen.findByRole('heading', { name: 'Widgets' });
    expect(resolveDelete).not.toHaveBeenCalled();
    act(() => {
      deleteFromList(rowTarget(GAMMA.name, GAMMA.incarnation));
    });

    const confirm = inDialog().getByRole('button', { name: 'Continue to approval' });
    act(() => {
      rows.set([ALPHA, BETA, { ...GAMMA, revision: '8' }]);
    });
    await user.click(confirm);
    expect(resolveDelete.mock.calls.map(([row]) => row.name)).toEqual(['alpha', 'beta', 'gamma', 'alpha', 'beta', 'gamma']);
    expect(screen.getByText('Couldn’t delete resources')).toBeVisible();
    expect(execute).not.toHaveBeenCalled();
  });

  it.each([
    ['disappeared', [BETA]],
    ['became unavailable', [{ ...ALPHA, unavailable: true }, BETA]],
    ['changed incarnation', [{ ...ALPHA, incarnation: 'replacement' }, BETA]],
    ['changed revision', [{ ...ALPHA, revision: '8' }, BETA]],
  ] as const)('refuses the whole confirmation when a selected resource %s', async (_, latest) => {
    const { user, rows } = scenario();
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(selected('beta'));
    await user.click(bulk());
    const confirm = inDialog().getByRole('button', { name: 'Continue to approval' });

    act(() => {
      rows.set(latest);
    });
    await user.click(confirm);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByText('Couldn’t delete resources')).toBeVisible();
    expect(execute).not.toHaveBeenCalled();
  });

  it('can confirm the same selected target after an unrelated row updates', async () => {
    const { user, rows } = scenario();
    execute.mockImplementationOnce(async ({ targets }) => targets.map(target => ({ target, status: 'accepted', reference: target.reference })));
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    const confirm = inDialog().getByRole('button', { name: 'Continue to approval' });

    act(() => {
      rows.set([ALPHA, { ...BETA, revision: '8' }]);
    });
    await user.click(confirm);
    expect(execute).toHaveBeenCalledExactlyOnceWith({ pluginID: 'acme', route: { connection: 'north' }, targets: [
      expect.objectContaining({ reference: rowTarget('alpha', 'first-alpha').reference, expectedRevision: '7' }),
    ] });
  });

  it('retains an explicit identity across row updates and asks with the latest revision', async () => {
    const { user, rows } = scenario();
    execute.mockImplementationOnce(async ({ targets }) => targets.map(target => ({ target, status: 'accepted', reference: target.reference })));
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    act(() => {
      rows.set([{ ...ALPHA, revision: '8' }, BETA]);
    });
    await user.click(bulk());
    await user.click(inDialog().getByRole('button', { name: 'Continue to approval' }));
    expect(execute).toHaveBeenCalledExactlyOnceWith({ pluginID: 'acme', route: { connection: 'north' }, targets: [
      expect.objectContaining({ reference: rowTarget('alpha', 'first-alpha').reference, expectedRevision: '8' }),
    ] });
  });

  it.each([
    ['presence', 'selection'],
    ['hidden', 'selection'],
    ['hidden', 'page request'],
  ] as const)('refuses confirmation after value policy changes to %s without new rows (%s)', async (revoked, origin) => {
    installPopover();
    let mode: 'values' | typeof revoked = 'values';
    const { user, deleteFromList } = scenario(route('widgets'), [ALPHA, BETA], {
      filters: { useFiltering: () => READABLE_FILTERING, keyMode: () => mode },
    });
    await user.click(await screen.findByRole('button', { name: 'Add filter' }));
    const panel = within(screen.getByRole('dialog', { name: 'Filter fields' }));
    await user.click(panel.getByRole('button', { name: 'Labels' }));
    await user.click(await within(panel.getByRole('group', { name: 'Labels keys' })).findByRole('button', { name: 'track' }));
    const editor = within(panel.getByRole('group', { name: 'Labels: track' }));
    await user.click(editor.getByRole('button', { name: 'Any of' }));
    await user.click(await editor.findByRole('checkbox', { name: 'stable' }));
    await user.click(panel.getByRole('button', { name: 'Close filter fields' }));
    expect(screen.queryByRole('checkbox', { name: 'Select beta' })).toBeNull();

    if (origin === 'selection') {
      await user.click(selected('alpha'));
      await user.click(bulk());
    } else {
      act(() => deleteFromList(rowTarget(ALPHA.name, ALPHA.incarnation)));
    }

    const confirm = within(screen.getByRole('dialog', { name: 'Review deletion of Widget' })).getByRole('button', { name: 'Continue to approval' });
    mode = revoked;
    fireEvent.click(confirm);

    expect(execute).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog', { name: 'Review deletion of Widget' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Remove unavailable key from Labels' })).toBeVisible();
  });

  it.each([
    ['read access is denied', DENIED_FILTERING],
    ['the readable scope changes', { ...READABLE_FILTERING, contextKey: 'widgets/elsewhere' }],
  ] as const)('withdraws an open question immediately when %s', async (_, next) => {
    const filtering = resourceState<ListFilterSource<Widget>['filtering']>(READABLE_FILTERING);
    const { user } = scenario(route('widgets'), [ALPHA, BETA], { filters: { useFiltering: filtering.useValue } });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    expect(within(screen.getByRole('dialog', { name: 'Review deletion of Widget' })).getByText('Bay 2')).toBeVisible();

    act(() => {
      filtering.set(next);
    });

    expect(screen.queryByRole('dialog', { name: 'Review deletion of Widget' })).toBeNull();
    expect(execute).not.toHaveBeenCalled();
  });

  it('hides a submitted prompt on denial without starting another request or restoring the withdrawn result', async () => {
    const filtering = resourceState<ListFilterSource<Widget>['filtering']>(READABLE_FILTERING);
    const { user } = scenario(route('widgets'), [ALPHA, BETA], { filters: { useFiltering: filtering.useValue } });
    const release = Promise.withResolvers<void>();
    execute.mockImplementationOnce(async ({ targets }) => {
      await release.promise;
      return targets.map(target => ({ target, status: 'failed', error: {
        type: 'omniview:resource/forbidden', title: 'Access denied', status: 403, code: 'FORBIDDEN', detail: 'Permission was withdrawn.',
      } }));
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    await user.click(inDialog().getByRole('button', { name: 'Continue to approval' }));
    expect(execute).toHaveBeenCalledOnce();

    act(() => {
      filtering.set(DENIED_FILTERING);
    });
    expect(screen.queryByRole('dialog')).toBeNull();
    act(() => {
      filtering.set(READABLE_FILTERING);
    });
    await user.click(selected('beta'));
    expect(bulk()).not.toHaveAttribute('aria-disabled', 'true');
    await user.click(bulk());
    expect(screen.queryByRole('dialog')).toBeNull();

    await act(async () => {
      release.resolve();
    });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(execute).toHaveBeenCalledOnce();
  });

  it.each(['current', 'legacy'] as const)('bounds %s header selection before resolving delete targets', async deletion => {
    const rows = Array.from({ length: 51 }, (_, index): Row => ({ key: String(index), name: `item-${index}`, incarnation: `first-${index}` }));
    const resolveDelete = vi.fn((row: Row) => rowTarget(row.name, row.incarnation));
    const { user } = scenario(route('widgets'), rows, { deletion, resolveDelete });
    await user.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    expect(resolveDelete).not.toHaveBeenCalled();
    expect(bulk()).toHaveAccessibleDescription('Select at most 50 resources to delete.');

    await user.click(selected('item-0'));
    expect(resolveDelete).not.toHaveBeenCalled();
    if (deletion === 'legacy') {
      expect(bulk()).toHaveAccessibleDescription('Select the rows again to verify their delete targets.');
      await user.click(screen.getByRole('button', { name: 'Clear selection' }));
      await user.click(selected('item-50'));
      expect(resolveDelete).toHaveBeenCalledExactlyOnceWith(rows[50]);
      await user.click(bulk());
      expect(inDialog().getByText('item-50')).toBeVisible();
    } else {
      await user.click(bulk());
      expect(screen.getByRole('dialog', { name: 'Review deletion of 50 resources' })).toBeVisible();
      expect(resolveDelete.mock.calls.length).toBeLessThanOrEqual(100);
    }

    expect(execute).not.toHaveBeenCalled();
  });

  it('refuses deletion on a ready detail that does not supply a resource reference', async () => {
    const { user, detail } = scenario(route('widget', { name: 'alpha' }));
    act(() => {
      detail.set({ ...ALPHA, unavailable: true });
    });
    await user.click(await screen.findByRole('button', { name: 'Delete' }));

    expect(screen.getByText('Couldn’t delete resources')).toBeVisible();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(execute).not.toHaveBeenCalled();
  });

  it('keeps the detail open after acceptance and offers return only after the source reports absence', async () => {
    const { user, detail } = scenario(route('widget', { name: 'alpha' }));
    execute.mockImplementationOnce(async ({ targets }) => targets.map(target => ({ target, status: 'accepted', reference: target.reference })));
    const trigger = await screen.findByRole('button', { name: 'Delete' });
    await user.click(trigger);
    await user.click(inDialog().getByRole('button', { name: 'Continue to approval' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByText('Observed first-alpha')).toBeVisible();
    const main = within(screen.getByRole('main'));
    expect(main.getByText('Deletion requested')).toBeVisible();
    expect(main.getByText('Needs repair')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Return to Widgets' })).not.toBeInTheDocument();

    act(() => {
      detail.set({ ...ALPHA, terminating: true });
    });
    expect(main.getByText('Resource is terminating')).toBeVisible();
    expect(main.getByText('Needs repair')).toBeVisible();
    expect(main.queryByText('Deletion requested')).not.toBeInTheDocument();

    act(() => {
      detail.set(undefined);
    });
    expect(screen.getByText('Resource no longer exists')).toBeVisible();
    expect(screen.getByRole('heading', { name: 'alpha' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Return to Widgets' }));
    expect(screen.getByRole('heading', { name: 'Widgets' })).toBeVisible();
  });

  it('recognizes both the provisional and returned identities without blocking a replacement on the same detail route', async () => {
    const { user, detail } = scenario(route('widget', { name: 'alpha' }));
    act(() => {
      detail.set({ ...ALPHA, incarnation: undefined });
    });
    execute.mockImplementationOnce(async ({ targets }) => targets.map(target => ({
      target, status: 'accepted', reference: { ...target.reference, incarnation: 'first-alpha' },
    })));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    await user.click(inDialog().getByRole('button', { name: 'Continue to approval' }));
    const main = within(screen.getByRole('main'));
    expect(main.getByText('Deletion requested')).toBeVisible();
    await user.click(main.getByRole('button', { name: 'Delete' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    act(() => {
      detail.set(ALPHA);
    });
    expect(main.getByText('Deletion requested')).toBeVisible();
    await user.click(main.getByRole('button', { name: 'Delete' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    act(() => {
      detail.set({ ...ALPHA, incarnation: 'replacement' });
    });

    expect(main.getByText('Observed replacement')).toBeVisible();
    expect(main.queryByText('Deletion requested')).not.toBeInTheDocument();
    await user.click(main.getByRole('button', { name: 'Delete' }));
    expect(screen.getByRole('dialog', { name: 'Review deletion of Widget' })).toBeVisible();
    expect(execute).toHaveBeenCalledTimes(1);
  });

  it('does not redirect another page when an earlier tab’s deletion finishes', async () => {
    const { user, open } = scenario(route('widget', { name: 'alpha' }));
    const release = Promise.withResolvers<void>();
    execute.mockImplementationOnce(async ({ targets }) => {
      await release.promise;
      return targets.map(target => ({ target, status: 'accepted', reference: target.reference }));
    });
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    await user.click(inDialog().getByRole('button', { name: 'Continue to approval' }));
    open(route('gadgets'));
    const heading = await screen.findByRole('heading', { name: 'Gadgets' });

    await act(async () => {
      release.resolve();
    });
    expect(heading).toBeVisible();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Return to Widgets' })).not.toBeInTheDocument();
  });

  it('withdraws an unconfirmed question when its tab leaves the screen', async () => {
    const { user, open } = scenario(route('widget', { name: 'alpha' }));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    const confirm = inDialog().getByRole('button', { name: 'Continue to approval' });
    open(route('gadgets'));
    expect(await screen.findByRole('heading', { name: 'Gadgets' })).toBeVisible();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    fireEvent.click(confirm);
    expect(execute).not.toHaveBeenCalled();
  });
});
