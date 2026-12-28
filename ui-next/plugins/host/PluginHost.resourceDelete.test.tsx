import { MenuHost } from '@omniviewdev/kit';
import type * as Runtime from '@omniviewdev/runtime/runtime';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { CancellablePromise } from '@wailsio/runtime';
import type * as Wails from '@wailsio/runtime';
import type { ActivityRecord } from '@omniviewdev/runtime';
import type { ActionDescriptor, HostRecord } from '@omniviewdev/runtime/ui/v2';
import { useCallback, useLayoutEffect, useMemo, useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  DeleteBatchRequest,
  DeleteBatchResult,
} from '../../../packages/omniviewdev-runtime/src/action/host';
import {
  runDeleteBatch,
  withdrawDeleteBatch,
} from '../../../packages/omniviewdev-runtime/src/action/hostClient';
import { CheckConnection } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper';
import {
  ConnectionStatus,
  ConnectionStatusCode,
} from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
import { resetConnectionReadinessForTests } from '../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import { CollectionRootSource } from '../../../packages/omniviewdev-runtime/src/resource/v2/extensionRoot';
import type { TabsStore } from '../../shell';
import { createActivityFeed, type ActivityFeed } from '../../shell/panel/activity';
import { task } from '../../shell/panel/operations/testing';
import { installPopover, teardown } from '../../shell/notices/testing';
import type { LoadedSession } from '../../shell/session';
import { admitOrThrow } from '../contract/admit';
import type {
  ContextV1,
  DetailPageV1,
  FilterListPageV1,
  ListFilterField,
  ListFilterSource,
  ListPageDefinition,
  ListPageViewV1,
  ListSelectionActionV1,
  ResourceDeleteTargetV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import {
  ColumnLayoutsContext,
  createColumnLayouts,
  type ColumnLayouts,
} from '../../page/columnLayout';
import { fakeBackend } from '../../page/columnLayout/testing';
import { acme, answering, startedOn, widgetPage, type Widget } from '../testing';
import { hostCatalogWithDelete, hostDeleteEntry } from './actions/hostCatalogTesting';
import type { ConnectionsApi } from './connections/api';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import type { HostRoute } from './pages/route';

vi.mock(
  import('../../../packages/omniviewdev-runtime/src/action/hostClient'),
  async (original) => ({
    ...(await original()),
    runDeleteBatch: vi.fn(),
    withdrawDeleteBatch: vi.fn(),
  }),
);
const hostChanged = vi.hoisted(
  () => new Set<(event: { data: unknown; sender?: string }) => void>(),
);
const statusHeard = vi.hoisted(() => new Set<(event: { data: unknown }) => void>());
vi.mock('@wailsio/runtime', async (original) => {
  const wails = await original<typeof Wails>();
  return {
    ...wails,
    Events: {
      ...wails.Events,
      On: (name: string, listen: (event: { data: unknown }) => void) => {
        if (name !== 'connection/status') {
          return wails.Events.On(name, listen);
        }

        statusHeard.add(listen);
        return () => statusHeard.delete(listen);
      },
    },
  };
});
vi.mock('@omniviewdev/runtime/runtime', async (original) => {
  const runtime = await original<typeof Runtime>();
  const on: typeof runtime.Events.On = (name, listen) => {
    if (name !== 'action/host-catalog/changed') {
      return runtime.Events.On(name, listen);
    }

    hostChanged.add(listen as never);
    return () => hostChanged.delete(listen as never);
  };

  return { ...runtime, Events: { ...runtime.Events, On: on } };
});
const listHost = vi.hoisted(() =>
  vi.fn<() => Promise<{ revision: number; actions: ActionDescriptor[] }>>(),
);
vi.mock(import('../../../packages/omniviewdev-runtime/src/action/host'), async (original) => ({
  ...(await original()),
  GetHostActions: listHost,
}));
vi.mock(
  import('../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper'),
  async (original) => ({
    ...(await original()),
    CheckConnection: vi.fn().mockResolvedValue({ status: 'CONNECTED' }),
  }),
);

const submit = vi.mocked(runDeleteBatch);
const withdraw = vi.mocked(withdrawDeleteBatch);
const record: ActivityRecord = {
  id: 'delete-1',
  revision: 1,
  kind: 'task',
  severity: 'info',
  source: { pluginID: 'acme', connectionID: 'north' },
  createdAt: '2026-12-01T00:00:00Z',
  updatedAt: '2026-12-01T00:00:00Z',
  presentation: { title: 'Delete resources' },
  visibility: { collapsed: false, toastDismissed: false, read: false },
};
const accepted = (request: DeleteBatchRequest): DeleteBatchResult => ({
  record,
  outcomes: request.targets.map((target) => ({
    target,
    status: 'accepted',
    reference: target.reference,
  })),
});
const refused = {
  type: 'omniview:resource/forbidden',
  title: 'Access denied',
  status: 403,
  code: 'FORBIDDEN',
  detail: 'The operation is not permitted.',
};

function refuseNext(error: Error) {
  // oxlint-disable-next-line typescript/promise-function-async -- The binding promise retains its own cancel method.
  submit.mockImplementationOnce(() => CancellablePromise.reject(error));
}

function pendingDelete(keepReply = false) {
  const cancel = vi.fn<() => void>();
  let finish!: (result: DeleteBatchResult) => void;
  let fail!: (error: unknown) => void;
  const pending = new CancellablePromise<DeleteBatchResult>((resolve, reject) => {
    finish = resolve;
    fail = reject;
  }, cancel);
  submit.mockReturnValueOnce(pending);
  // oxlint-disable-next-line typescript/promise-function-async -- The withdrawal promise retains its own cancel method.
  withdraw.mockImplementationOnce(() => {
    if (!keepReply) {
      fail({
        type: 'omniview:cancelled',
        title: 'Cancelled',
        status: 499,
        code: 'CANCELLED',
        detail: 'Deletion was cancelled before dispatch.',
        notDispatched: true,
      });
    }

    return CancellablePromise.resolve(true);
  });
  return { cancel, finish, fail };
}

const MOVED =
  'The page or connection changed while the delete question was open, so it was closed. Nothing was deleted.';
const route = (page: string, params = {}): HostRoute => ({
  plugin: 'acme',
  page,
  connection: 'north',
  params,
});
const noShells = Object.freeze([]);
const rowTarget = (
  name: string,
  incarnation: string | undefined,
  expectedRevision = '7',
): ResourceDeleteTargetV1 => ({
  name,
  kind: 'Widget',
  scope: 'Bay 2',
  expectedRevision,
  reference: {
    address: {
      provider: 'acme',
      authority: 'workshop',
      type: 'widget',
      scope: [{ dimension: 'bay', value: '2' }],
      id: name,
    },
    ...(incarnation === undefined ? {} : { incarnation }),
  },
});

type Row = Widget & {
  readonly incarnation: string | undefined;
  readonly revision?: string;
  readonly unavailable?: boolean;
  readonly terminating?: boolean;
};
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

const READABLE_FILTERING = {
  contextKey: 'widgets/north',
  access: 'readable',
  received: 'snapshot',
  enumeration: 'exhausted',
} as const;
const DENIED_FILTERING = {
  ...READABLE_FILTERING,
  access: 'denied',
  received: 'none',
  enumeration: 'unknown',
} as const;

type Filters = {
  readonly useFiltering: () => ListFilterSource<Widget>['filtering'];
  readonly keyMode?: Extract<ListFilterField<Widget>, { kind: 'keyed' }>['keyMode'];
};

type ScenarioOptions = {
  /** The window's store of chosen columns and row buttons; a list without one offers neither. */
  readonly layouts?: ColumnLayouts;
  /** `current`: the list vouches for its rows with `record` and opts in to Delete; `none`: it does neither. */
  readonly deletion?: 'current' | 'none';
  readonly selectionActions?: ReadonlyArray<ListSelectionActionV1<Widget>>;
  readonly rowMenu?: ListPageDefinition<Widget>['rowMenu'];
  readonly headerOutlet?: boolean;
  /** The window's records of runs. */
  readonly activity?: ActivityFeed;
  /** What the list vouches for a row with, in place of the record its fields describe. */
  readonly recordOf?: (row: Row) => HostRecord | undefined;
  /** A further condition of the list's `delete` predicate, on top of a row not being `unavailable`. */
  readonly canDelete?: (row: Row) => boolean;
  /** What the list gives as `delete` in place of its predicate: a plugin's value is not held to its type at run time, so this is any value. */
  readonly optedIn?: unknown;
  readonly captureTabs?: boolean;
  readonly filters?: Filters;
  readonly readDetailRecord?: false | ((record: HostRecord) => HostRecord | undefined);
  readonly readDetailTarget?: (
    target: ResourceDeleteTargetV1,
  ) => ResourceDeleteTargetV1 | undefined;
  readonly requestedDetailRevision?: string;
};

function detailObservation(
  row: Row,
  target = rowTarget(row.name, row.incarnation, row.revision),
): HostRecord {
  return {
    key: row.key,
    addressKey: row.name,
    targetId: 'widgets/north',
    route: { connection: 'north' },
    record: {
      reference: target.reference,
      sourceRevision: target.expectedRevision,
      body: null,
      representation: { id: 'display', revision: '1' },
      coverage: { kind: 'complete', paths: [] },
    },
  };
}

function scenario(
  link = route('widgets'),
  initialRows: readonly Row[] = [ALPHA, BETA],
  options: ScenarioOptions = {},
) {
  const {
    deletion = 'current',
    selectionActions,
    rowMenu,
    headerOutlet,
    recordOf,
    canDelete,
    captureTabs = false,
    filters,
    readDetailRecord,
    readDetailTarget,
    requestedDetailRevision,
  } = options;
  const rows = resourceState(initialRows);
  const detail = resourceState<Row | undefined>(ALPHA);
  const refreshing = resourceState(false);
  const refresh = vi.fn<() => Promise<void>>(async () => undefined);
  const { useValue: useRows } = rows;
  const { useValue: useDetail } = detail;
  const { useValue: useRefreshing } = refreshing;
  let askFromList: ContextV1['deleteResources'];
  // The first one handed out: what a plugin that kept it still holds when the host stops listing a delete.
  let askKept: ContextV1['deleteResources'];
  const widgets = widgetPage('Widgets', function useWidgetsPage(context) {
    const current = useRows();
    const ask = context.deleteResources;
    useLayoutEffect(() => {
      askFromList = ask;
      askKept ??= ask;
    }, [ask]);
    // A row that is no longer listed has nothing displayed.
    const record = useCallback(
      (row: Widget) => {
        const listed = current.find((candidate) => candidate === row);
        return listed === undefined
          ? undefined
          : recordOf === undefined
            ? detailObservation(listed)
            : recordOf(listed);
      },
      [current],
    );
    const deletable = useCallback(
      (row: Widget) => (row as Row).unavailable !== true && canDelete?.(row as Row) !== false,
      [],
    );
    const list = answering(current)(context);
    return {
      ...list,
      source: { ...list.source, refresh },
      ...(headerOutlet ? { headerMenuOutlet: { point: 'actions', context: {} } } : {}),
      ...(selectionActions === undefined ? {} : { selectionActions }),
      ...(deletion === 'none'
        ? {}
        : {
            record,
            delete:
              'optedIn' in options
                ? (options.optedIn as ListPageViewV1<Widget>['delete'])
                : deletable,
          }),
    };
  });
  const definition = {
    ...widgets.definition,
    nouns: { one: 'Widget', other: 'Widgets' },
    rowLabel: (row: Widget) => row.name,
    ...(rowMenu === undefined ? {} : { rowMenu }),
  };
  const filtered: FilterListPageV1<Widget> | undefined =
    filters === undefined
      ? undefined
      : {
          kind: 'filter-list',
          definition: {
            ...definition,
            filters: {
              fields: [
                {
                  id: 'labels',
                  label: 'Labels',
                  kind: 'keyed',
                  keys: () => ({ names: ['track'], complete: true }),
                  read: (row) => (row.key === 'a' ? 'stable' : 'canary'),
                  keyMode: filters.keyMode ?? (() => 'values'),
                },
              ],
            },
          },
          usePage(context) {
            const filtering = filters.useFiltering();
            const view = widgets.usePage(context);
            return { ...view, source: { ...view.source, filtering } };
          },
        };
  const widget: DetailPageV1 = {
    kind: 'detail',
    resourceType: 'type:acme/widgets',
    definition: {
      kind: 'Widget',
      tile: { icon: 'box' },
      list: { page: 'widgets', label: 'Widgets' },
      identity: { name: 'name' },
      tabs: [{ id: 'overview', label: 'Overview' }],
    },
    usePage(context) {
      const row = useDetail();
      const isRefreshing = useRefreshing();
      const observed = useMemo(() => {
        if (row === undefined) {
          return undefined;
        }

        const target = rowTarget(row.name, row.incarnation, row.revision);
        return { target, observation: detailObservation(row, target) };
      }, [row]);
      if (row === undefined || observed === undefined) {
        return {
          source: { state: { kind: 'not-found' }, view: undefined, refreshing: false, refresh },
        };
      }

      const { target, observation } = observed;
      return {
        resourceReference: row.unavailable ? undefined : target.reference,
        record:
          row.unavailable === true || readDetailRecord === false
            ? undefined
            : () => (readDetailRecord === undefined ? observation : readDetailRecord(observation)),
        ...(readDetailTarget === undefined ? {} : { deleteTarget: () => readDetailTarget(target) }),
        source: {
          state: { kind: 'ready' },
          refreshing: isRefreshing,
          refresh,
          view: {
            state: { role: 'error', label: 'Needs repair' },
            operation: row.terminating
              ? { title: 'Termination', state: 'running', text: 'Resource is terminating' }
              : undefined,
            commands:
              context.deleteResources === undefined
                ? undefined
                : {
                    danger: {
                      id: 'delete',
                      label: 'Delete',
                      onSelect: () => {
                        context.deleteResources?.([
                          requestedDetailRevision === undefined
                            ? target
                            : { ...target, expectedRevision: requestedDetailRevision },
                        ]);
                      },
                    },
                  },
            tabs: { overview: { kind: 'custom', content: `Observed ${row.incarnation}` } },
          },
        },
      };
    },
  };
  const entry: PluginEntry = {
    id: 'acme',
    name: 'Acme',
    phase: 'ready',
    contribution: admitOrThrow({
      contributionV1: acme({
        pages: { ...acme().pages, widgets: filtered ?? { ...widgets, definition }, widget },
      }),
    }),
  };
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: [{ connection: { id: 'north', name: 'North lab' }, readiness: 'CONNECTED' }],
    }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  let tabs: TabsStore | undefined;
  const started = captureTabs ? startedOn([entry]) : undefined;
  const session: LoadedSession | undefined =
    started === undefined
      ? undefined
      : {
          ...started,
          attach(parts) {
            tabs = parts.tabs as TabsStore;
            return started.attach(parts);
          },
        };
  const props: PluginHostProps = {
    plugins: pluginSource([entry]),
    inventory: 'ready',
    link,
    connections: api,
    session,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
    activity: options.activity,
  };
  // The host's question draws what the window's catalogs name.
  const client = new QueryClient();
  const host = (at: HostRoute) => (
    <QueryClientProvider client={client}>
      <ColumnLayoutsContext.Provider value={options.layouts}>
        <MenuHost>
          <PluginHost {...props} link={at} />
        </MenuHost>
      </ColumnLayoutsContext.Provider>
    </QueryClientProvider>
  );
  const view = render(host(link));
  return {
    user: userEvent.setup(),
    rows,
    detail,
    refresh,
    refreshing,
    unmount: view.unmount,
    reload: () => tabs?.reload(),
    tabs: () => tabs!,
    deleteFromList: (target: ResourceDeleteTargetV1) => askFromList?.([target]),
    deleteFromKept: (target: ResourceDeleteTargetV1) => askKept?.([target]),
    kept: () => askKept !== undefined,
    open: (at: HostRoute) => {
      view.rerender(host(at));
    },
  };
}

const nativeShowModal = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal');

beforeEach(() => {
  listHost.mockReset().mockImplementation(hostCatalogWithDelete);
  submit
    .mockReset()
    // oxlint-disable-next-line typescript/promise-function-async -- The binding promise retains its own cancel method.
    .mockImplementation((_plugin, request) => CancellablePromise.resolve(accepted(request)));
  withdraw.mockReset();
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(4000);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1000);
  const prototype = HTMLDialogElement.prototype;
  if (typeof prototype.showModal !== 'function') {
    Object.defineProperty(prototype, 'showModal', {
      configurable: true,
      writable: true,
      value: function showModal(this: HTMLDialogElement) {
        this.setAttribute('open', '');
      },
    });
  }
});

afterEach(() => {
  teardown();
  resetConnectionReadinessForTests();
  if (nativeShowModal === undefined) {
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
  }
});

const selected = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const bulk = () => screen.getByRole('button', { name: 'Delete selected' });
function openedDelete(): DeleteBatchRequest {
  const request = submit.mock.calls[0]?.[1];
  if (request === undefined) {
    throw new Error('Expected a native delete request.');
  }

  return request;
}

function expectCooperativeWithdrawal(cancel: () => void) {
  expect(withdraw).toHaveBeenCalledExactlyOnceWith('acme', { token: submit.mock.calls[0][2] });
  expect(cancel).not.toHaveBeenCalled();
}

const copyNames: ListSelectionActionV1<Widget> = {
  id: 'copy-names',
  label: 'Copy selected names',
  icon: 'copy',
  onSelect: async (rows) => {
    await navigator.clipboard.writeText(rows.map((row) => row.name).join('\n'));
  },
};

describe('plugin list selection commands', () => {
  it.each(['none', 'current'] as const)(
    'copies the whole selection with Delete mode %s',
    async (deletion) => {
      const { user } = scenario(route('widgets'), [ALPHA, { ...BETA, unavailable: true }, GAMMA], {
        deletion,
        selectionActions: [copyNames],
        headerOutlet: deletion === 'current',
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
      expect(submit).not.toHaveBeenCalled();
    },
  );

  it('offers Delete for every row that has a record when delete is true', async () => {
    const { user } = scenario(route('widgets'), [ALPHA, { ...BETA, unavailable: true }], {
      optedIn: true,
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(selected('beta'));
    await user.click(bulk());
    expect(submit).toHaveBeenCalledOnce();
    expect(openedDelete().targets.map((target) => target.reference.address.id)).toEqual([
      'alpha',
      'beta',
    ]);
  });

  it.each([[false], [null], [0], [1], [''], ['true'], [{}], [[]]])(
    'does not offer Delete when delete is %j, which is neither true nor a function',
    async (optedIn) => {
      installPopover();
      const { user } = scenario(route('widgets'), [ALPHA, BETA], {
        optedIn,
        selectionActions: [copyNames],
        rowMenu: (row) => [
          {
            kind: 'action',
            id: 'copy-name',
            label: 'Copy name',
            onSelect: async () => {
              await navigator.clipboard.writeText(row.name);
            },
          },
        ],
      });

      await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
      expect(screen.getByRole('button', { name: 'Copy selected names' })).toBeVisible();
      expect(screen.queryByRole('button', { name: 'Delete selected' })).not.toBeInTheDocument();
      fireEvent.contextMenu(screen.getByRole('row', { name: /beta/ }), {
        button: 2,
        clientX: 40,
        clientY: 60,
      });
      expect(await screen.findByRole('menuitem', { name: 'Copy name' })).toBeVisible();
      expect(screen.queryByRole('menuitem', { name: 'Delete' })).not.toBeInTheDocument();
      expect(submit).not.toHaveBeenCalled();
    },
  );

  it('adds Delete to the rows as a button, red, which asks for that row alone', async () => {
    installPopover();
    const backend = fakeBackend();
    const layouts = createColumnLayouts({
      backend,
      lifecycle: { onHide: () => () => undefined },
      report: vi.fn(),
    });
    layouts.activate();
    backend.answer();
    const { user } = scenario(route('widgets'), [ALPHA, BETA], { optedIn: true, layouts });
    await user.click(await screen.findByRole('button', { name: 'Columns' }));
    await user.click(await screen.findByRole('checkbox', { name: 'Delete' }));
    await user.keyboard('{Escape}');

    const button = await screen.findByRole('button', { name: /^Delete for .*beta/ });
    expect(button.getAttribute('data-ov-destructive')).toBe('');
    await user.click(button);

    expect(submit).toHaveBeenCalledOnce();
    expect(openedDelete().targets.map((target) => target.reference.address.id)).toEqual(['beta']);
  });

  it('takes the row and bulk Delete from the host catalog, never from a constant of the page', async () => {
    installPopover();
    listHost.mockImplementation(async () => ({
      revision: 1,
      actions: [{ ...hostDeleteEntry, label: 'Remove' }],
    }));
    const { user } = scenario(route('widgets'), [ALPHA, BETA], { optedIn: true });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    expect(await screen.findByRole('button', { name: 'Remove selected' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Delete selected' })).not.toBeInTheDocument();
    fireEvent.contextMenu(screen.getByRole('row', { name: /beta/ }), {
      button: 2,
      clientX: 40,
      clientY: 60,
    });
    expect(await screen.findByRole('menuitem', { name: 'Remove' })).toBeVisible();
    expect(screen.queryByRole('menuitem', { name: 'Delete' })).not.toBeInTheDocument();
  });

  it('dismisses an open row menu when the host declares the delete differently, rather than showing the old one over the new descriptor', async () => {
    installPopover();
    scenario(route('widgets'), [ALPHA, BETA], { optedIn: true });
    await screen.findByRole('checkbox', { name: 'Select alpha' });
    await vi.waitFor(() => {
      expect(hostChanged.size).toBe(1);
    });
    fireEvent.contextMenu(screen.getByRole('row', { name: /beta/ }), {
      button: 2,
      clientX: 40,
      clientY: 60,
    });
    expect(await screen.findByRole('menuitem', { name: 'Delete' })).toBeVisible();
    listHost.mockImplementation(async () => ({
      revision: 2,
      actions: [{ ...hostDeleteEntry, label: 'Remove' }],
    }));
    await act(async () => {
      for (const listen of hostChanged) {
        listen({ data: undefined, sender: '' });
      }
    });
    await vi.waitFor(() => {
      expect(screen.queryByRole('menuitem')).not.toBeInTheDocument();
    });
    expect(submit).not.toHaveBeenCalled();
  });

  it('offers no Delete on a detail page while the host lists none', async () => {
    listHost.mockImplementation(async () => ({ revision: 1, actions: [] }));
    scenario(route('widget', { name: 'alpha' }));
    expect(await screen.findByText('Observed first-alpha')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
    expect(submit).not.toHaveBeenCalled();
  });

  it('answers a call a plugin kept with the page-unavailable failure when the host stops listing the delete, never with nothing', async () => {
    const { deleteFromKept, kept } = scenario(route('widgets'), [ALPHA, BETA], { optedIn: true });
    await screen.findByRole('checkbox', { name: 'Select alpha' });
    await vi.waitFor(() => {
      expect(kept()).toBe(true);
      expect(hostChanged.size).toBe(1);
    });
    listHost.mockImplementation(async () => ({ revision: 2, actions: [] }));
    await act(async () => {
      for (const listen of hostChanged) {
        listen({ data: undefined, sender: '' });
      }
    });
    await vi.waitFor(() => {
      expect(listHost).toHaveBeenCalledTimes(2);
    });
    await act(async () => deleteFromKept(rowTarget(ALPHA.name, ALPHA.incarnation)));
    expect(await screen.findByText('Couldn’t delete resources')).toBeVisible();
    expect(submit).not.toHaveBeenCalled();
  });

  it('offers no Delete while the host lists none', async () => {
    installPopover();
    listHost.mockImplementation(async () => ({ revision: 1, actions: [] }));
    const { user } = scenario(route('widgets'), [ALPHA, BETA], {
      optedIn: true,
      selectionActions: [copyNames],
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    expect(screen.getByRole('button', { name: 'Copy selected names' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Delete selected' })).not.toBeInTheDocument();
    fireEvent.contextMenu(screen.getByRole('row', { name: /beta/ }), {
      button: 2,
      clientX: 40,
      clientY: 60,
    });
    // With nothing else to offer, the row's menu only copies.
    expect(screen.getAllByRole('menuitem').map((item) => item.getAttribute('aria-label'))).toEqual([
      'Copy',
    ]);
    expect(screen.queryByRole('menuitem', { name: 'Delete' })).not.toBeInTheDocument();
    expect(submit).not.toHaveBeenCalled();
  });

  it('admits an older row-menu bundle and keeps its menu without adding selection', async () => {
    installPopover();
    const { user } = scenario(route('widgets'), [ALPHA, BETA], {
      deletion: 'none',
      rowMenu: (row) => [
        {
          kind: 'action',
          id: 'copy-name',
          label: 'Copy name',
          onSelect: async () => {
            await navigator.clipboard.writeText(row.name);
          },
        },
      ],
    });

    const row = await screen.findByRole('row', { name: /beta/ });
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
    fireEvent.contextMenu(row, { button: 2, clientX: 40, clientY: 60 });
    await user.click(screen.getByRole('menuitem', { name: 'Copy name' }));
    expect(await navigator.clipboard.readText()).toBe('beta');
  });

  it('keeps one actionable command for duplicate IDs, with busy used as a spinner', async () => {
    const { user } = scenario(route('widgets'), [ALPHA, BETA], {
      selectionActions: [
        { ...copyNames, busy: true },
        { ...copyNames, label: 'Conflicting duplicate' },
      ],
    });

    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    expect(screen.queryByRole('button', { name: 'Conflicting duplicate' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Copy selected names' }));
    expect(await navigator.clipboard.readText()).toBe('alpha');
  });

  it.each(['legacy', 'filtered'] as const)(
    'retries a rejected command against the latest %s observation of the same selection',
    async (kind) => {
      const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
      const copy = vi
        .fn(async (rows: readonly Widget[]) => {
          await navigator.clipboard.writeText(
            rows.map((widget) => (widget as Row).revision ?? widget.name).join('\n'),
          );
        })
        .mockRejectedValueOnce(new Error('Clipboard was unavailable'));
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
    },
  );

  it('does not revive a selection Retry when the filter list regains read access', async () => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    try {
      const filtering = resourceState<ListFilterSource<Widget>['filtering']>(READABLE_FILTERING);
      const copy = vi
        .fn<(rows: readonly Widget[]) => Promise<void>>()
        .mockRejectedValueOnce(new Error('Clipboard was unavailable'));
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

      expect(
        await screen.findByText('The selection is no longer current. Select the rows again.'),
      ).toBeVisible();
      expect(copy).toHaveBeenCalledTimes(1);
    } finally {
      report.mockRestore();
    }
  });

  it('keeps a retired failure separate from another invocation’s Retry, and refuses stale Retry presses', async () => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const timeout = {
      type: 'omniview:resource/timeout',
      title: 'Timed out',
      status: 408,
      code: 'TIMEOUT',
      detail: 'The operation did not complete.',
    };
    const second = Promise.withResolvers<void>();
    const copy = vi
      .fn<(rows: readonly Widget[]) => Promise<void>>()
      .mockRejectedValueOnce(timeout)
      .mockReturnValueOnce(second.promise);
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
    expect(
      errors.filter((error) => within(error).queryByRole('button', { name: 'Retry' }) !== null),
    ).toHaveLength(1);
    await user.click(retry);
    expect(
      await screen.findByText('The selection is no longer current. Select the rows again.'),
    ).toBeVisible();
    expect(copy).toHaveBeenCalledTimes(2);
    report.mockRestore();
  });

  it('refuses a Retry for the retired tab location when the same route reloads', async () => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const copy = vi
      .fn<(rows: readonly Widget[]) => Promise<void>>()
      .mockRejectedValueOnce(new Error('Clipboard unavailable'));
    const { user, reload } = scenario(route('widgets'), [ALPHA, BETA], {
      selectionActions: [{ ...copyNames, onSelect: copy }],
      captureTabs: true,
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(screen.getByRole('button', { name: 'Copy selected names' }));
    const retry = await screen.findByRole('button', { name: 'Retry' });
    act(() => {
      expect(reload()).toMatchObject({ status: 'done' });
      fireEvent.click(retry);
    });

    expect(
      await screen.findByText('The selection is no longer current. Select the rows again.'),
    ).toBeVisible();
    expect(copy).toHaveBeenCalledTimes(1);
    report.mockRestore();
  });
});

describe('host resource deletion', () => {
  it('asks native approval for just the row-menu target, retaining the unrelated selection on denial', async () => {
    installPopover();
    refuseNext(Object.assign(new Error(refused.detail), refused, { notDispatched: true }));
    const { user, refresh } = scenario();
    await screen.findByRole('checkbox', { name: 'Select beta' });
    await user.click(selected('beta'));
    fireEvent.contextMenu(screen.getByRole('row', { name: /alpha/ }), {
      button: 2,
      clientX: 40,
      clientY: 60,
    });
    await user.click(screen.getByRole('menuitem', { name: 'Delete' }));

    expect(await screen.findByText('Couldn’t delete resources')).toBeVisible();
    expect(submit).toHaveBeenCalledExactlyOnceWith(
      'acme',
      {
        route: { connection: 'north' },
        targets: [{ reference: rowTarget(ALPHA.name, ALPHA.incarnation).reference }],
      },
      expect.any(String),
      expect.anything(),
    );
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(selected('beta')).toBeChecked();
    expect(refresh).not.toHaveBeenCalled();
  });

  it('pins the page request instead of reading a caller-owned reference after readiness', async () => {
    const { deleteFromList } = scenario();
    await screen.findByRole('checkbox', { name: 'Select alpha' });
    const input = rowTarget(ALPHA.name, ALPHA.incarnation);
    await act(async () => {
      deleteFromList(input);
      input.reference.address.id = BETA.name;
      input.reference.address.scope[0].value = 'replacement';
      input.reference.incarnation = BETA.incarnation;
    });

    expect(submit).toHaveBeenCalledExactlyOnceWith(
      'acme',
      {
        route: { connection: 'north' },
        targets: [{ reference: rowTarget(ALPHA.name, ALPHA.incarnation).reference }],
      },
      expect.any(String),
      expect.anything(),
    );
  });

  it('reports partial and unknown outcomes without another prompt or clearing unaccepted rows', async () => {
    const native = pendingDelete();
    const { user, refresh } = scenario(route('widgets'), [ALPHA, BETA, GAMMA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(selected('beta'));
    await user.click(selected('gamma'));
    await user.click(bulk());
    await user.click(bulk());
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(submit).toHaveBeenCalledExactlyOnceWith(
      'acme',
      {
        route: { connection: 'north' },
        targets: [ALPHA, BETA, GAMMA].map((row) => ({
          reference: rowTarget(row.name, row.incarnation).reference,
        })),
      },
      expect.any(String),
      expect.anything(),
    );
    expect(selected('alpha')).toBeChecked();
    expect(selected('beta')).toBeChecked();
    expect(selected('gamma')).toBeChecked();
    const [first, second, third] = openedDelete().targets;
    await act(async () => {
      native.finish({
        record,
        outcomes: [
          { target: first, status: 'accepted', reference: first.reference },
          { target: second, status: 'uncertain', error: refused },
          { target: third, status: 'skipped', error: { ...refused, notDispatched: true } },
        ],
      });
    });

    expect(screen.getByText('Deletion outcome unverified')).toBeVisible();
    expect(screen.getByText(/1 of 3 deletion requests accepted/)).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
    expect(selected('alpha')).not.toBeChecked();
    expect(selected('beta')).toBeChecked();
    expect(selected('gamma')).toBeChecked();
    expect(refresh).toHaveBeenCalledOnce();
    expect(submit).toHaveBeenCalledOnce();
  });

  it.each([404, 409])(
    'refreshes the live source and shows a safe request ID after native preflight %s',
    async (status) => {
      const requestId = 'c1b0994d-91df-42f5-9474-08127bb86c99';
      const detail = `The pinned observation is no longer current. ${'Read the latest revision before selecting this resource again. '.repeat(3)}`;
      refuseNext(
        Object.assign(new Error(detail), refused, {
          status,
          code: status === 404 ? 'NOT_FOUND' : 'CONFLICT',
          detail,
          requestId: `\u001b[31m${requestId}\u202e`,
          notDispatched: true,
        }),
      );
      const { user, refresh } = scenario();
      await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
      await user.click(bulk());

      const notice = await screen.findByText(/^The pinned observation is no longer current\./);
      expect(notice).toBeVisible();
      expect(notice.textContent?.endsWith(`Request ID: ${requestId}`)).toBe(true);
      expect(selected('alpha')).toBeChecked();
      expect(refresh).toHaveBeenCalledOnce();
      expect(submit).toHaveBeenCalledOnce();
    },
  );

  it('reports nothing and refreshes nothing when the person declines in the confirmation window, as for a cancellation', async () => {
    const native = pendingDelete(true);
    const { user, refresh } = scenario(route('widgets'), [ALPHA, BETA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    await act(async () => {
      native.fail({
        type: 'omniview:action/declined',
        title: 'Declined',
        status: 499,
        code: 'DECLINED',
        detail: 'The request was not approved.',
        notDispatched: true,
      });
    });

    expect(screen.queryByText('Couldn’t delete resources')).not.toBeInTheDocument();
    expect(screen.queryByText('Deletion outcome unverified')).not.toBeInTheDocument();
    expect(screen.queryByText('The request was not approved.')).not.toBeInTheDocument();
    expect(refresh).not.toHaveBeenCalled();
    expect(selected('alpha')).toBeChecked();
    expect(submit).toHaveBeenCalledOnce();
  });

  it('does not refresh a departed page after a late native refusal', async () => {
    const native = pendingDelete(true);
    const { user, refresh, open } = scenario(route('widget', { name: 'alpha' }));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    open(route('gadgets'));
    expect(await screen.findByRole('heading', { name: 'Gadgets' })).toBeVisible();

    await act(async () => {
      native.fail({ ...refused, code: 'NOT_FOUND', status: 404, notDispatched: true });
    });
    expect(refresh).not.toHaveBeenCalled();
    expect(await screen.findByText('Couldn’t delete resources')).toBeVisible();
    expect(submit).toHaveBeenCalledOnce();
  });

  it.each(['DISCONNECTED', 'CONNECTED'])(
    'says why it closes the question when the connection reports %s',
    async (status) => {
      pendingDelete();
      const { user } = scenario(route('widget', { name: 'alpha' }));
      await user.click(await screen.findByRole('button', { name: 'Delete' }));
      await act(async () => {
        for (const listen of statusHeard) {
          listen({ data: { pluginID: 'acme', connectionID: 'north', status } });
        }
      });

      expect(withdraw).toHaveBeenCalledOnce();
      expect(await screen.findByText('Connection lost. Nothing was sent.')).toBeVisible();
    },
  );

  it('takes a delete of other objects while one waits for its receipt, and says of the same object that it is on its way', async () => {
    const first = pendingDelete();
    const second = pendingDelete();
    const { user } = scenario(route('widgets'), [ALPHA, BETA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    expect(submit).toHaveBeenCalledOnce();
    expect(bulk()).toHaveAccessibleDescription(
      'Deletion has already been requested for a selected resource.',
    );

    await user.click(selected('alpha'));
    await user.click(selected('beta'));
    await user.click(bulk());
    expect(submit).toHaveBeenCalledTimes(2);
    await act(async () => {
      first.finish({
        record,
        outcomes: [
          {
            target: { reference: rowTarget('alpha', 'first-alpha').reference },
            status: 'accepted',
            reference: rowTarget('alpha', 'first-alpha').reference,
          },
        ],
      });
      second.finish({
        record,
        outcomes: [
          {
            target: { reference: rowTarget('beta', 'first-beta').reference },
            status: 'accepted',
            reference: rowTarget('beta', 'first-beta').reference,
          },
        ],
      });
    });
  });

  it('shows on the object’s page that its delete is running from the yes on, until the host answers', async () => {
    const native = pendingDelete();
    const { user } = scenario(route('widget', { name: 'alpha' }));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    const main = within(screen.getByRole('main'));
    // Nothing is deleted while the host has yet to ask, and while its question is open.
    expect(main.queryByText('Deleting')).not.toBeInTheDocument();
    // A second press says nothing and sends nothing: before the question there is nothing to show, and after it the question is brought to the front.
    await user.click(main.getByRole('button', { name: 'Delete' }));
    expect(screen.queryByText('Couldn’t delete resources')).not.toBeInTheDocument();
    let yes: Promise<boolean> | undefined;
    await act(async () => {
      yes = submit.mock.calls[0][3]!.ask({
        id: 'q-1',
        title: 'Delete alpha?',
        label: 'Delete',
        destructive: true,
      });
    });
    const question = await screen.findByRole('dialog', { name: 'Delete alpha?' });
    expect(screen.queryByText('Deleting')).not.toBeInTheDocument();
    await user.click(main.getByRole('button', { name: 'Delete' }));
    expect(within(question).getByRole('button', { name: 'Cancel' })).toHaveFocus();
    expect(screen.queryByText('Couldn’t delete resources')).not.toBeInTheDocument();
    expect(submit).toHaveBeenCalledOnce();
    await user.click(within(question).getByRole('button', { name: 'Delete' }));
    expect(await yes).toBe(true);
    expect(main.getByText('Deleting')).toBeVisible();
    await user.click(main.getByRole('button', { name: 'Delete' }));
    expect(await screen.findByText('A selected resource is still being deleted.')).toBeVisible();
    expect(submit).toHaveBeenCalledOnce();

    await act(async () => {
      native.fail({
        type: 'omniview:action/declined',
        title: 'Declined',
        status: 499,
        code: 'DECLINED',
        detail: 'The request was not approved.',
        notDispatched: true,
      });
    });
    expect(main.queryByText('Deleting')).not.toBeInTheDocument();
  });

  it('raises the host’s own window at a second Delete while the question is asked there', async () => {
    const native = pendingDelete();
    const showQuestion = vi.fn(async () => ({ shown: true, another: false }));
    const { feed, push } = createActivityFeed({
      cancel: async () => undefined,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
      showQuestion,
    });
    const { user } = scenario(route('widget', { name: 'alpha' }), [ALPHA, BETA], {
      activity: feed,
    });
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    await act(async () => {
      await submit.mock.calls[0][3]!.ask({
        id: 'q-1',
        title: 'Delete alpha?',
        label: 'Delete',
        destructive: true,
        apart: true,
      });
      push(
        [task('run-1', { source: { pluginID: 'acme' } })].map((one) => ({ ...one, asking: true })),
      );
    });
    expect(showQuestion).not.toHaveBeenCalled();
    await user.click(within(screen.getByRole('main')).getByRole('button', { name: 'Delete' }));
    expect(showQuestion).toHaveBeenCalledExactlyOnceWith('run-1');
    expect(screen.queryByText('Couldn’t delete resources')).not.toBeInTheDocument();
    expect(submit).toHaveBeenCalledOnce();
    await act(async () => {
      native.finish(accepted(openedDelete()));
    });
  });

  it('says nothing is running again while the question is asked a second time, and leaves the page as it was on a No', async () => {
    const native = pendingDelete();
    const { user } = scenario(route('widget', { name: 'alpha' }));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    const main = within(screen.getByRole('main'));
    const answer = async (id: string, press: string) => {
      let said: Promise<boolean> | undefined;
      await act(async () => {
        said = submit.mock.calls[0][3]!.ask({
          id,
          title: 'Delete alpha?',
          label: 'Delete',
          destructive: true,
        });
      });
      const question = await screen.findByRole('dialog', { name: 'Delete alpha?' });
      return {
        question,
        said: async () => said,
        press: async () => user.click(within(question).getByRole('button', { name: press })),
      };
    };

    await (await answer('q-1', 'Delete')).press();
    expect(main.getByText('Deleting')).toBeVisible();

    const again = await answer('q-2', 'Cancel');
    expect(screen.queryByText('Deleting')).not.toBeInTheDocument();
    await again.press();
    expect(await again.said()).toBe(false);
    expect(screen.queryByText('Deleting')).not.toBeInTheDocument();

    await act(async () => {
      native.fail({
        type: 'omniview:action/declined',
        title: 'Declined',
        status: 499,
        code: 'DECLINED',
        detail: 'The request was not approved.',
        notDispatched: true,
      });
    });
    expect(screen.queryByText('Deleting')).not.toBeInTheDocument();
    expect(main.getByRole('button', { name: 'Delete' })).toBeEnabled();
  });

  // Whatever ran out of time on the way, a delete that was not sent was not answered in time: one sentence says it.
  const timedOut = {
    type: 'omniview:resource/timeout',
    title: 'Timed out',
    status: 408,
    code: 'TIMEOUT',
    detail: 'The operation exceeded its deadline.',
    notDispatched: true,
  } as const;

  it('says that nothing was sent where the delete ran out of time before it was sent', async () => {
    refuseNext(Object.assign(new Error('timed out'), timedOut));
    const { user } = scenario(route('widgets'), [ALPHA, BETA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    expect(await screen.findByText('No answer. Nothing was sent.')).toBeVisible();
    expect(screen.queryByText(timedOut.detail)).not.toBeInTheDocument();
  });

  it('says the same of an object of a batch that ran out of time', async () => {
    // oxlint-disable-next-line typescript/promise-function-async -- The binding promise retains its own cancel method.
    submit.mockImplementationOnce((_plugin, request) =>
      CancellablePromise.resolve({
        record,
        outcomes: request.targets.map((target): DeleteBatchResult['outcomes'][number] => ({
          target,
          status: 'skipped',
          error: timedOut,
        })),
      }),
    );
    const { user } = scenario(route('widgets'), [ALPHA, BETA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    expect(await screen.findByText('alpha: No answer. Nothing was sent.')).toBeVisible();
  });

  it('says the reason that a server gave for a refusal', async () => {
    // oxlint-disable-next-line typescript/promise-function-async -- The binding promise retains its own cancel method.
    submit.mockImplementationOnce((_plugin, request) =>
      CancellablePromise.resolve({
        record,
        outcomes: request.targets.map((target): DeleteBatchResult['outcomes'][number] => ({
          target,
          status: 'failed',
          error: {
            type: 'omniview:resource/forbidden',
            title: 'Forbidden',
            status: 403,
            code: 'FORBIDDEN',
            detail: 'Widgets are protected by a policy.',
          },
        })),
      }),
    );
    const { user } = scenario(route('widgets'), [ALPHA, BETA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    expect(await screen.findByText('alpha: Widgets are protected by a policy.')).toBeVisible();
    // Nothing was deleted, and the title says that.
    expect(screen.getByText('Couldn’t delete resources')).toBeVisible();
  });

  it('cuts a reason that is too long before a word', async () => {
    const detail = `Widgets ${'are held '.repeat(14)}by a policy.`;
    // oxlint-disable-next-line typescript/promise-function-async -- The binding promise retains its own cancel method.
    submit.mockImplementationOnce((_plugin, request) =>
      CancellablePromise.resolve({
        record,
        outcomes: request.targets.map((target): DeleteBatchResult['outcomes'][number] => ({
          target,
          status: 'failed',
          error: {
            type: 'omniview:resource/forbidden',
            title: 'Forbidden',
            status: 403,
            code: 'FORBIDDEN',
            detail,
          },
        })),
      }),
    );
    const { user } = scenario(route('widgets'), [ALPHA, BETA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    expect(await screen.findByText(/^alpha: Widgets .*(?:are|held)…$/)).toBeVisible();
  });

  it('keeps a selection made while a delete runs, through the list being read again at its end', async () => {
    const native = pendingDelete();
    const filtering = resourceState<ListFilterSource<Widget>['filtering']>(READABLE_FILTERING);
    const { user } = scenario(route('widgets'), [ALPHA, BETA, GAMMA], {
      filters: { useFiltering: filtering.useValue },
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());
    await user.click(selected('alpha'));
    await user.click(selected('beta'));
    const reference = rowTarget('alpha', 'first-alpha').reference;
    await act(async () => {
      native.finish({
        record,
        outcomes: [{ target: { reference }, status: 'accepted', reference }],
      });
    });
    act(() => {
      filtering.set({
        contextKey: 'pending',
        access: 'unavailable',
        received: 'none',
        enumeration: 'unknown',
      });
    });
    act(() => {
      filtering.set(READABLE_FILTERING);
    });
    expect(await screen.findByRole('checkbox', { name: 'Select beta' })).toBeChecked();
    expect(screen.getByText('1 selected')).toBeVisible();
  });

  it('keeps a row selected that another reading lists under another row key', async () => {
    const { user, rows } = scenario(route('widgets'), [ALPHA, BETA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    act(() => {
      rows.set([{ ...ALPHA, key: 'a-again' }, BETA]);
    });
    expect(selected('alpha')).toBeChecked();
    expect(screen.getByText('1 selected')).toBeVisible();
    await user.click(bulk());
    expect(openedDelete().targets.map((target) => target.reference.incarnation)).toEqual([
      'first-alpha',
    ]);
  });

  it('keeps the question while the window is hidden', async () => {
    const native = pendingDelete();
    const { user } = scenario(route('widget', { name: 'alpha' }));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    try {
      await act(async () => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
      expect(withdraw).not.toHaveBeenCalled();
    } finally {
      hidden.mockRestore();
    }

    await act(async () => {
      native.finish(accepted(openedDelete()));
    });
    expect(within(screen.getByRole('main')).getByText('Deletion requested')).toBeVisible();
  });

  it('says why when the person answers for a resource that was replaced', async () => {
    const detail =
      'This resource was replaced by another one with the same name. It was not deleted.';
    refuseNext(
      Object.assign(new Error(detail), {
        type: 'omniview:resource/reset-required',
        title: 'Resource replaced',
        status: 409,
        code: 'RESET_REQUIRED',
        detail,
        notDispatched: true,
        requestId: 'ask-7',
      }),
    );
    const { user } = scenario(route('widget', { name: 'alpha' }));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    expect(await screen.findByText(`alpha: ${detail}`)).toBeVisible();
    expect(screen.queryByText(/ask-7/)).not.toBeInTheDocument();
  });

  it('names each object of a batch that was not deleted, and each reason once', async () => {
    const replaced =
      'This resource was replaced by another one with the same name. It was not deleted.';
    const gone = 'This resource is gone. It was not deleted.';
    // oxlint-disable-next-line typescript/promise-function-async -- The binding promise retains its own cancel method.
    submit.mockImplementationOnce((_plugin, request) =>
      CancellablePromise.resolve({
        record,
        outcomes: request.targets.map((target, index): DeleteBatchResult['outcomes'][number] => ({
          target,
          status: 'skipped',
          error:
            index === 0
              ? {
                  type: 'omniview:resource/reset-required',
                  title: 'Resource replaced',
                  status: 409,
                  code: 'RESET_REQUIRED',
                  detail: replaced,
                  notDispatched: true,
                }
              : {
                  type: 'omniview:resource/not-found',
                  title: 'Resource gone',
                  status: 404,
                  code: 'NOT_FOUND',
                  detail: gone,
                  notDispatched: true,
                },
        })),
      }),
    );
    const { user } = scenario(route('widgets'), [ALPHA, BETA, GAMMA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    await user.click(bulk());
    expect(await screen.findByText('alpha: replaced. beta, gamma: gone.')).toBeVisible();
  });

  it('takes no title of a plugin for a word of its own', async () => {
    // oxlint-disable-next-line typescript/promise-function-async -- The binding promise retains its own cancel method.
    submit.mockImplementationOnce((_plugin, request) =>
      CancellablePromise.resolve({
        record,
        outcomes: request.targets.map((target): DeleteBatchResult['outcomes'][number] => ({
          target,
          status: 'failed',
          error: {
            type: 'omniview:resource/conflict',
            title: 'constructor',
            status: 409,
            code: 'CONFLICT',
            detail: 'The provider refused it.',
            notDispatched: true,
          },
        })),
      }),
    );
    const { user } = scenario(route('widgets'), [ALPHA, BETA, GAMMA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    await user.click(bulk());
    expect(await screen.findByText('alpha, beta, gamma: The provider refused it.')).toBeVisible();
  });

  it('keeps the selection and reports uncertainty when the native result is lost', async () => {
    refuseNext(new Error('lost native reply'));
    const { user, refresh } = scenario();
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());

    expect(await screen.findByText('Deletion outcome unverified')).toBeVisible();
    expect(selected('alpha')).toBeChecked();
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
    expect(refresh).toHaveBeenCalledOnce();
    expect(submit).toHaveBeenCalledOnce();
  });

  it('blocks selection after an independent list request is accepted', async () => {
    const { user, deleteFromList } = scenario(route('widgets'), [ALPHA, BETA]);
    const checkbox = await screen.findByRole('checkbox', { name: 'Select alpha' });
    await user.click(checkbox);
    await act(async () => deleteFromList(rowTarget('alpha', 'first-alpha')));

    expect(checkbox).toBeChecked();
    expect(bulk()).toHaveAccessibleDescription(
      'Deletion has already been requested for a selected resource.',
    );
    await user.click(bulk());
    expect(submit).toHaveBeenCalledOnce();
  });

  it('does not take a new object at a reused row key for the one that was selected', async () => {
    const { user, rows } = scenario(route('widgets'), [ALPHA, BETA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(selected('beta'));
    act(() => {
      rows.set([{ ...ALPHA, incarnation: 'replacement' }, BETA]);
    });
    expect(selected('alpha')).not.toBeChecked();
    expect(screen.getByText('1 selected')).toBeVisible();

    await user.click(selected('alpha'));
    await user.click(bulk());
    expect(openedDelete().targets.map((target) => target.reference.incarnation)).toEqual([
      'replacement',
      'first-beta',
    ]);
  });

  it('selects a row whose record has no incarnation by its key, and still refuses to delete it', async () => {
    const { user, rows } = scenario(route('widgets'), [{ ...ALPHA, incarnation: undefined }, BETA]);
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    // With no incarnation, nothing tells a new object under the same key from the row it replaces: the selection follows it.
    act(() => {
      rows.set([{ ...ALPHA, incarnation: undefined, revision: '8' }, BETA]);
    });
    expect(selected('alpha')).toBeChecked();
    await user.click(bulk());
    expect(submit).not.toHaveBeenCalled();
  });

  it('refuses delete when a retained display object retargets', async () => {
    let incarnation = ALPHA.incarnation;
    const { user } = scenario(route('widgets'), [ALPHA, BETA], {
      recordOf: (row) => detailObservation(row, rowTarget(row.name, incarnation, row.revision)),
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    incarnation = 'replacement';
    await user.click(bulk());
    expect(submit).not.toHaveBeenCalled();
  });

  it('explains why an unversioned target cannot be deleted from its row menu', async () => {
    installPopover();
    const { user } = scenario(route('widgets'), [{ ...ALPHA, revision: '' }, BETA]);
    fireEvent.contextMenu(await screen.findByRole('row', { name: /alpha/ }), {
      button: 2,
      clientX: 40,
      clientY: 60,
    });
    const remove = screen.getByRole('menuitem', { name: 'Delete' });
    expect(remove).toHaveAttribute('aria-disabled', 'true');
    expect(remove.getAttribute('aria-description')).toContain(
      'Refresh the resource to verify its identity and revision',
    );
    await user.click(remove);
    expect(submit).not.toHaveBeenCalled();
  });

  it.each([
    ['disappeared', [BETA]],
    ['became unavailable', [{ ...ALPHA, unavailable: true }, BETA]],
    ['was replaced', [{ ...ALPHA, incarnation: 'replacement' }, BETA]],
    ['changed its version', [{ ...ALPHA, revision: '8' }, BETA]],
  ] as const)('keeps the question while a selected resource %s', async (_, latest) => {
    const native = pendingDelete();
    const { user, rows } = scenario();
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(selected('beta'));
    await user.click(bulk());
    await act(async () => {
      rows.set(latest);
    });

    expect(withdraw).not.toHaveBeenCalled();
    await act(async () => {
      native.finish(accepted(openedDelete()));
    });
    expect(screen.getByText('Deletion requested')).toBeVisible();
    expect(submit).toHaveBeenCalledOnce();
  });

  it('does not take a version that moved before the press for another object', async () => {
    const { user, rows } = scenario();
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await act(async () => {
      rows.set([{ ...ALPHA, revision: '8' }, BETA]);
    });
    await user.click(bulk());
    expect(openedDelete().targets).toEqual([
      { reference: rowTarget(ALPHA.name, ALPHA.incarnation).reference },
    ]);
  });

  it('says why it closes the question when the readable scope changes', async () => {
    pendingDelete();
    const filtering = resourceState<ListFilterSource<Widget>['filtering']>(READABLE_FILTERING);
    const { user } = scenario(route('widgets'), [ALPHA, BETA], {
      filters: { useFiltering: filtering.useValue },
    });
    await user.click(await screen.findByRole('checkbox', { name: 'Select alpha' }));
    await user.click(bulk());

    await act(async () => {
      filtering.set({ ...READABLE_FILTERING, contextKey: 'widgets/elsewhere' });
    });
    expect(withdraw).toHaveBeenCalledOnce();
    expect(screen.getByText(MOVED)).toBeVisible();
    expect(submit).toHaveBeenCalledOnce();
  });

  it('bounds header selection before resolving delete targets', async () => {
    const rows = Array.from({ length: 51 }, (_, index): Row => ({
      key: String(index),
      name: `item-${index}`,
      incarnation: `first-${index}`,
    }));
    const canDelete = vi.fn((_row: Row) => true);
    const { user } = scenario(route('widgets'), rows, { canDelete });
    await user.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
    expect(canDelete).not.toHaveBeenCalled();
    expect(bulk()).toHaveAccessibleDescription('Select at most 50 resources to delete.');

    await user.click(selected('item-0'));
    await user.click(bulk());
    expect(openedDelete().targets).toHaveLength(50);
    expect(openedDelete().targets.at(-1)?.reference.address.id).toBe('item-50');
  });

  it.each([
    { ...ALPHA, unavailable: true },
    { ...ALPHA, incarnation: undefined },
    { ...ALPHA, revision: '' },
  ])('refuses a detail delete with missing exact evidence (%j)', async (row) => {
    const { user, detail } = scenario(route('widget', { name: 'alpha' }));
    act(() => {
      detail.set(row);
    });
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    expect(screen.getByText('Couldn’t delete resources')).toBeVisible();
    expect(submit).not.toHaveBeenCalled();
  });

  it('refuses a caller-supplied detail revision when the page supplies only identity', async () => {
    const { user } = scenario(route('widget', { name: 'alpha' }), undefined, {
      readDetailRecord: false,
      requestedDetailRevision: '8',
    });
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    expect(
      screen.getByText(
        'Refresh the resource to verify its identity and revision before deleting it.',
      ),
    ).toBeVisible();
    expect(submit).not.toHaveBeenCalled();
  });

  it('deletes a finished snapshot its reader shows', async () => {
    const { user } = scenario(route('widget', { name: 'alpha' }), undefined, {
      readDetailRecord: false,
      readDetailTarget: (target) => target,
    });
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    expect(within(screen.getByRole('main')).getByText('Deletion requested')).toBeVisible();
  });

  it('rechecks record before opening consent even when deleteTarget still reports a revision', async () => {
    let readable = true;
    const { user } = scenario(route('widget', { name: 'alpha' }), undefined, {
      readDetailRecord: (shown) => (readable ? shown : undefined),
      readDetailTarget: (target) => target,
    });
    const button = await screen.findByRole('button', { name: 'Delete' });
    readable = false;
    await user.click(button);
    expect(screen.getByText('Couldn’t delete resources')).toBeVisible();
    expect(submit).not.toHaveBeenCalled();
  });

  it.each(['refresh', 'revision change', 'absence', 'replacement'] as const)(
    'keeps the detail page’s question after %s',
    async (change) => {
      const native = pendingDelete();
      const { user, detail, refreshing } = scenario(route('widget', { name: 'alpha' }));
      await user.click(await screen.findByRole('button', { name: 'Delete' }));

      await act(async () => {
        if (change === 'refresh') {
          refreshing.set(true);
        } else if (change === 'absence') {
          detail.set(undefined);
        } else {
          detail.set(
            change === 'replacement'
              ? { ...ALPHA, incarnation: 'replacement' }
              : { ...ALPHA, revision: '8' },
          );
        }
      });
      expect(withdraw).not.toHaveBeenCalled();
      expect(submit).toHaveBeenCalledOnce();
      await act(async () => {
        native.finish(accepted(openedDelete()));
      });
    },
  );

  it('keeps the detail open after acceptance, and goes back to the list once the source reports absence', async () => {
    const { user, detail, open } = scenario(route('widgets'));
    expect(await screen.findByRole('heading', { name: 'Widgets' })).toBeVisible();
    open(route('widget', { name: 'alpha' }));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    const main = within(screen.getByRole('main'));
    expect(main.getByText('Deletion requested')).toBeVisible();
    expect(main.getByText('Observed first-alpha')).toBeVisible();
    expect(main.getByText('Needs repair')).toBeVisible();

    act(() => {
      detail.set({ ...ALPHA, terminating: true });
    });
    expect(main.getByText('Resource is terminating')).toBeVisible();
    expect(main.getByText('Needs repair')).toBeVisible();
    expect(main.queryByText('Deletion requested')).not.toBeInTheDocument();

    act(() => {
      detail.set(undefined);
    });
    expect(await screen.findByRole('heading', { name: 'Widgets' })).toBeVisible();
    expect(screen.queryByText('Resource no longer exists')).not.toBeInTheDocument();
    // What was asked is still said where the person now is.
    expect(screen.getAllByText('Deletion requested').length).toBeGreaterThan(0);
  });

  it('moves nobody who left the page before the object was gone', async () => {
    const { user, detail, tabs } = scenario(route('widget', { name: 'alpha' }), undefined, {
      captureTabs: true,
    });
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    const first = tabs().getSnapshot().active!;
    act(() => {
      tabs().open(
        { route: { plugin: 'acme', contribution: 'gadgets', params: { connection: 'north' } } },
        { how: 'new' },
      );
    });
    expect(await screen.findByRole('heading', { name: 'Gadgets' })).toBeVisible();
    act(() => {
      detail.set(undefined);
    });
    expect(screen.getByRole('heading', { name: 'Gadgets' })).toBeVisible();
    act(() => {
      tabs().activate(first);
    });
    expect(await screen.findByText('Resource no longer exists')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Return to Widgets' }));
    expect(screen.getByRole('heading', { name: 'Widgets' })).toBeVisible();
  });

  it('does not apply an acceptance receipt to a replacement on the same detail route', async () => {
    const { user, detail } = scenario(route('widget', { name: 'alpha' }));
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    const main = within(screen.getByRole('main'));
    expect(main.getByText('Deletion requested')).toBeVisible();
    await user.click(main.getByRole('button', { name: 'Delete' }));
    expect(submit).toHaveBeenCalledOnce();

    act(() => {
      detail.set({ ...ALPHA, incarnation: 'replacement' });
    });
    expect(main.queryByText('Deletion requested')).not.toBeInTheDocument();
    await user.click(main.getByRole('button', { name: 'Delete' }));
    expect(submit).toHaveBeenLastCalledWith(
      'acme',
      {
        route: { connection: 'north' },
        targets: [{ reference: rowTarget('alpha', 'replacement').reference }],
      },
      expect.any(String),
      expect.anything(),
    );
  });

  it('receives a committed receipt after the owning tab leaves without redirecting the new page', async () => {
    const native = pendingDelete(true);
    const detailRoute = route('widget', { name: 'alpha' });
    const { user, open } = scenario(detailRoute);
    await user.click(await screen.findByRole('button', { name: 'Delete' }));
    open(route('gadgets'));
    expect(await screen.findByRole('heading', { name: 'Gadgets' })).toBeVisible();
    expectCooperativeWithdrawal(native.cancel);
    await act(async () => {
      native.finish(accepted(openedDelete()));
    });

    expect(screen.getByRole('heading', { name: 'Gadgets' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Return to Widgets' })).not.toBeInTheDocument();
    open(detailRoute);
    expect(await within(screen.getByRole('main')).findByText('Deletion requested')).toBeVisible();
    expect(submit).toHaveBeenCalledOnce();
  });

  it.each(['navigation', 'reload', 'unmount'] as const)(
    'withdraws native approval on %s',
    async (departure) => {
      const native = pendingDelete();
      const { user, open, reload, unmount } = scenario(
        route('widget', { name: 'alpha' }),
        undefined,
        { captureTabs: true },
      );
      await user.click(await screen.findByRole('button', { name: 'Delete' }));

      await act(async () => {
        if (departure === 'navigation') {
          open(route('gadgets'));
        } else if (departure === 'reload') {
          reload();
        } else {
          unmount();
        }
      });
      expectCooperativeWithdrawal(native.cancel);
      if (departure !== 'unmount') {
        expect(await screen.findByText(MOVED)).toBeVisible();
      }

      if (departure === 'navigation') {
        expect(await screen.findByRole('heading', { name: 'Gadgets' })).toBeVisible();
        expect(screen.queryByRole('button', { name: 'Return to Widgets' })).not.toBeInTheDocument();
      }

      expect(submit).toHaveBeenCalledOnce();
    },
  );
});
