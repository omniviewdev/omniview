import { MenuHost } from '@omniviewdev/kit';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useLayoutEffect, useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { executeResourceDelete } from '../../../packages/omniviewdev-runtime/src/resource/v2/delete';
import { createNoticesStore } from '../../shell/core/notices';
import { installPopover, teardown } from '../../shell/notices/testing';
import type { ContextV1, DetailPageV1, FilterListPageV1, ListFilterField, ListFilterSource, ResourceDeleteTargetV1 } from '../contract/v1';
import { acme, answering, widgetPage, type Widget } from '../testing';
import type { ConnectionsApi } from './connections/api';
import { pluginSource, unusedVerbs } from './homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import { createResourceDeletes, ResourceDeleteQuestion } from './resourceDelete';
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

function scenario(link = route('widgets'), initialRows: readonly Row[] = [ALPHA, BETA], filters?: Filters) {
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
      deleteTarget: row => {
        const latest = current.find(candidate => candidate === row);
        return latest === undefined || latest.unavailable ? undefined : rowTarget(latest.name, latest.incarnation, latest.revision);
      },
    };
  });
  const definition = { ...widgets.definition, rowLabel: (row: Widget) => row.name };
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
    contribution: acme({ pages: {
      ...acme().pages,
      widgets: filtered ?? { ...widgets, definition },
      widget,
    } }),
  };
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [{ connection: { id: 'north', name: 'North lab' }, readiness: 'CONNECTED' }] }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const props: PluginHostProps = {
    plugins: pluginSource([entry]), inventory: 'ready', link, connections: api,
    onRetry: vi.fn(), onRetryInventory: vi.fn(), terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
  };
  const host = (at: HostRoute) => <MenuHost><PluginHost {...props} link={at} /></MenuHost>;
  const view = render(host(link));
  return {
    user: userEvent.setup(), rows, detail, refresh,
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
    checkbox.focus();
    // Native input context menus belong to the input. Invoke the row's menu on the row itself.
    fireEvent.contextMenu(screen.getByRole('row', { name: /alpha/ }), { button: 2, clientX: 40, clientY: 60 });
    await user.click(screen.getByRole('menuitem', { name: 'Delete' }));

    const dialog = screen.getByRole('dialog', { name: 'Delete Widget?', description: /North lab/ });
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
    const dialog = screen.getByRole('dialog', { name: `Delete ${count} resources?`, description: /North lab/ });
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
        { target: targets[2], status: 'failed', error: { type: 'omniview:resource/reset-required', title: 'Connection changed', status: 409, detail: 'The request was not sent.' } },
      ];
    });
    await user.click(selected('alpha'));
    await user.click(selected('beta'));
    await user.click(selected('gamma'));
    const trigger = bulk();
    await user.click(trigger);
    const dialog = screen.getByRole('dialog', { name: 'Delete 3 resources?' });
    const items = within(within(dialog).getByRole('list', { name: 'Resources to delete' })).getAllByRole('listitem');
    expect(items.map(item => within(item).getByText(/^(alpha|beta|gamma)$/).textContent)).toEqual(['alpha', 'beta', 'gamma']);
    expect(execute).not.toHaveBeenCalled();
    const confirm = inDialog().getByRole('button', { name: 'Delete' });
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
    expect(third).toHaveTextContent('Connection changed');
    expect(third).toHaveTextContent('The request was not sent.');
    const done = within(results).getByRole('button', { name: 'Done' });
    expect(done).toHaveFocus();
    expect(within(results).queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
    await user.click(done);
    expect(trigger).toHaveFocus();
    expect(selected('alpha')).not.toBeChecked();
    expect(selected('beta')).toBeChecked();
    expect(selected('gamma')).toBeChecked();
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it('disables Delete selected after a list context request for the selection is accepted', async () => {
    const { user, deleteFromList } = scenario();
    execute.mockImplementationOnce(async ({ targets }) => targets.map(target => ({ target, status: 'accepted', reference: target.reference })));
    const checkbox = await screen.findByRole('checkbox', { name: 'Select alpha' });
    await user.click(checkbox);
    expect(bulk()).not.toHaveAttribute('aria-disabled', 'true');

    act(() => {
      deleteFromList(rowTarget('alpha', 'first-alpha'));
    });
    await user.click(inDialog().getByRole('button', { name: 'Delete' }));

    expect(checkbox).toBeChecked();
    expect(bulk()).toHaveAttribute('aria-disabled', 'true');
  });

  it('refuses the whole selection when a row key now points to a different incarnation', async () => {
    const { user, rows } = scenario();
    await screen.findByRole('checkbox', { name: 'Select alpha' });
    await user.click(selected('alpha'));
    await user.click(selected('beta'));
    act(() => {
      rows.set([{ ...ALPHA, incarnation: 'replacement' }, BETA]); 
    });
    expect(bulk()).toHaveAccessibleDescription('Some selected resources are hidden, changed, or unavailable for deletion.');
    await user.click(bulk());
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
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
    const confirm = inDialog().getByRole('button', { name: 'Delete' });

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
    const confirm = inDialog().getByRole('button', { name: 'Delete' });

    act(() => {
      rows.set([ALPHA, { ...BETA, revision: '8' }]); 
    });
    await user.click(confirm);
    expect(execute).toHaveBeenCalledExactlyOnceWith({ pluginID: 'acme', route: { connection: 'north' }, targets: [
      expect.objectContaining({ reference: rowTarget('alpha', 'first-alpha').reference, expectedRevision: '7' }),
    ] });
  });

  it.each(['presence', 'hidden'] as const)('refuses confirmation after value policy changes to %s without new rows', async revoked => {
    installPopover();
    let mode: 'values' | typeof revoked = 'values';
    const { user } = scenario(route('widgets'), [ALPHA, BETA], {
      useFiltering: () => READABLE_FILTERING,
      keyMode: () => mode,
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

    await user.click(selected('alpha'));
    await user.click(bulk());
    const confirm = within(screen.getByRole('dialog', { name: 'Delete Widget?' })).getByRole('button', { name: 'Delete' });
    mode = revoked;
    fireEvent.click(confirm);

    expect(execute).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog', { name: 'Delete Widget?' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Remove unavailable key from Labels' })).toBeVisible();
  });

  it.each([
    ['read access is denied', DENIED_FILTERING],
    ['the readable scope changes', { ...READABLE_FILTERING, contextKey: 'widgets/elsewhere' }],
  ] as const)('withdraws an open question immediately when %s', async (_, next) => {
    const filtering = resourceState<ListFilterSource<Widget>['filtering']>(READABLE_FILTERING);
    const { user } = scenario(route('widgets'), [ALPHA, BETA], { useFiltering: filtering.useValue });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    expect(within(screen.getByRole('dialog', { name: 'Delete Widget?' })).getByText('Bay 2')).toBeVisible();

    act(() => {
      filtering.set(next);
    });

    expect(screen.queryByRole('dialog', { name: 'Delete Widget?' })).toBeNull();
    expect(execute).not.toHaveBeenCalled();
  });

  it('hides a submitted prompt on denial without starting another request or restoring the withdrawn result', async () => {
    const filtering = resourceState<ListFilterSource<Widget>['filtering']>(READABLE_FILTERING);
    const { user } = scenario(route('widgets'), [ALPHA, BETA], { useFiltering: filtering.useValue });
    const release = Promise.withResolvers<void>();
    execute.mockImplementationOnce(async ({ targets }) => {
      await release.promise;
      return targets.map(target => ({ target, status: 'failed', error: {
        type: 'omniview:resource/forbidden', title: 'Access denied', status: 403, code: 'FORBIDDEN', detail: 'Permission was withdrawn.',
      } }));
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    await user.click(inDialog().getByRole('button', { name: 'Delete' }));
    expect(execute).toHaveBeenCalledOnce();

    act(() => {
      filtering.set(DENIED_FILTERING);
    });
    expect(screen.queryByRole('dialog')).toBeNull();
    act(() => {
      filtering.set(READABLE_FILTERING);
    });
    await user.click(bulk());
    expect(screen.queryByRole('dialog')).toBeNull();

    await act(async () => {
      release.resolve();
    });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(execute).toHaveBeenCalledOnce();
  });

  it('shows the batch limit before confirmation', async () => {
    const rows = Array.from({ length: 51 }, (_, index): Row => ({ key: String(index), name: `item-${index}`, incarnation: `first-${index}` }));
    const { user } = scenario(route('widgets'), rows);
    await screen.findByRole('checkbox', { name: 'Select item-0' });
    for (const row of rows) {
      fireEvent.click(selected(row.name));
    }

    expect(bulk()).toHaveAccessibleDescription('Select at most 50 resources to delete.');
    await user.click(bulk());
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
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
    await user.click(inDialog().getByRole('button', { name: 'Delete' }));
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
    await user.click(inDialog().getByRole('button', { name: 'Delete' }));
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
    expect(screen.getByRole('dialog', { name: 'Delete Widget?' })).toBeVisible();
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
    await user.click(inDialog().getByRole('button', { name: 'Delete' }));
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
    const confirm = inDialog().getByRole('button', { name: 'Delete' });
    open(route('gadgets'));
    expect(await screen.findByRole('heading', { name: 'Gadgets' })).toBeVisible();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    fireEvent.click(confirm);
    expect(execute).not.toHaveBeenCalled();
  });
});
