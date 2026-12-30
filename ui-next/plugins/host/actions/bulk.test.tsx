import { MenuHost } from '@omniviewdev/kit';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type {
  ActionDescriptor,
  ActionRequest,
  HostRecord,
  TypeActionTarget,
} from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useSyncExternalStore } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../../../shell/palette/testing';
import {
  createActivityFeed,
  type ActivityRecordLike,
  type TaskState,
} from '../../../shell/panel/activity';
import { admitOrThrow } from '../../contract/admit';
import { acme, answering, widgetPage, type Widget } from '../../testing';
import type { ConnectionsApi } from '../connections/api';
import { pluginSource, unusedVerbs } from '../home/homeTesting';
import { PluginHost } from '../PluginHost';

const native = vi.hoisted(() => ({
  GetActions: vi.fn(),
  runBulkAction: vi.fn(),
  startResourceAction: vi.fn(),
  watchHostActionReadiness:
    vi.fn<(_plugin: string, _route: unknown, invalidate: () => void) => () => void>(),
  withHostActionConnectionReady:
    vi.fn<
      (_plugin: string, _route: unknown, dispatch: () => Promise<unknown>) => Promise<unknown>
    >(),
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  ...native,
}));
const generation = vi.hoisted(() => vi.fn<() => number | undefined>());
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness',
  async (original) => ({
    ...(await original<Record<string, unknown>>()),
    getConnectionReadinessGeneration: generation,
    captureConnectionReadiness: () => {
      const captured = generation();
      return captured === undefined
        ? undefined
        : { generation: captured, current: () => generation() === captured };
    },
    watchActionConnectionReadiness: (plugin: string, connection: string, invalidate: () => void) =>
      native.watchHostActionReadiness(plugin, { connection }, invalidate),
  }),
);

const typeTarget: TypeActionTarget = {
  provider: 'acme',
  authority: 'workshop',
  type: 'deployment',
  scope: [{ dimension: 'bay', match: 'oneOf', values: ['2'] }],
};
const restart: ActionDescriptor = {
  id: 'restart',
  label: 'Restart',
  description: '',
  icon: 'rotate-cw',
  scope: 'instance',
  effect: 'write',
  streaming: false,
  bulk: true,
  confirmation: { title: 'Restart deployments?', label: 'Restart deployments' },
  availability: {
    representation: 'current',
    when: [{ field: ['restartable'], op: 'equals', value: { kind: 'bool', value: true } }],
    reason: 'Some deployments cannot be restarted.',
  },
};
const withParameters: ActionDescriptor = {
  ...restart,
  paramsSchema: {
    type: 'object',
    properties: { reason: { type: 'string' } },
    required: ['reason'],
  },
};

type Row = Widget & { readonly observed: HostRecord };
function row(
  name: string,
  { id = name, revision = '7', bay = '2', restartable = true, incarnation = `birth:${name}` } = {},
): Row {
  return {
    key: name,
    name,
    observed: {
      key: `record:${name}`,
      addressKey: `address:${id}`,
      targetId: 'collection',
      route: { connection: 'north' },
      record: {
        reference: {
          address: {
            provider: 'acme',
            authority: 'workshop',
            type: 'deployment',
            scope: [{ dimension: 'bay', value: bay }],
            id,
          },
          incarnation,
        },
        sourceRevision: revision,
        representation: { id: 'current', revision: '1' },
        coverage: { kind: 'complete', paths: [] },
        body: { restartable: restartable },
      },
    },
  };
}

const deployments = [row('api'), row('worker'), row('scheduler')];
const noShells = Object.freeze([]);

function parent(state: TaskState, id = 'operation'): ActivityRecordLike {
  return {
    id,
    kind: 'task',
    severity: state === 'failed' ? 'error' : 'info',
    createdAt: '2026-12-12T00:00:00Z',
    source: { pluginID: 'acme', connectionID: 'north' },
    actor: { kind: 'you' },
    presentation: {
      title: 'Restart',
      ...(state === 'failed' ? { message: '2 succeeded, 1 failed' } : {}),
    },
    task: { state, cancellation: 'unsupported' },
    visibility: { read: false },
  };
}

function scenario(rows: readonly Row[], descriptor = restart) {
  native.GetActions.mockResolvedValue([
    descriptor,
    { ...descriptor, id: 'alpha', label: 'Single only', bulk: false },
  ]);
  const listeners = new Set<() => void>();
  let view = { rows, refreshing: false };
  const subscribe = (listener: () => void) => {
    listeners.add(listener);
    return () => listeners.delete(listener);
  };

  const snapshot = () => view;
  const recordOf = vi.fn((item: Widget): HostRecord | undefined => (item as Row).observed);

  const widgets = widgetPage('Deployments', function useDeployments(context) {
    const state = useSyncExternalStore(subscribe, snapshot);
    const list = answering(state.rows, 'Deployments')(context);
    return {
      ...list,
      source: { ...list.source, refreshing: state.refreshing },
      typeTarget,
      record: recordOf,
    };
  });
  const entry = {
    id: 'acme',
    name: 'Acme',
    phase: 'ready' as const,
    generation: 'fixture',
    contribution: admitOrThrow({
      contributionV1: acme({
        pages: {
          ...acme().pages,
          widgets: {
            ...widgets,
            definition: { ...widgets.definition, rowLabel: (row: Widget) => row.name },
          },
        },
      }),
    }),
  };
  const connections: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: [{ connection: { id: 'north', name: 'North lab' }, readiness: 'CONNECTED' }],
    }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const activity = createActivityFeed({
    cancel: async () => undefined,
    markRead: async () => undefined,
    clear: async () => undefined,
    restore: async () => undefined,
  });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MenuHost>
        <PluginHost
          plugins={pluginSource([entry])}
          inventory="ready"
          link={{ plugin: 'acme', page: 'widgets', connection: 'north', params: {} }}
          connections={connections}
          activity={activity.feed}
          terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }}
          onRetry={() => undefined}
          onRetryInventory={() => undefined}
        />
      </MenuHost>
    </QueryClientProvider>,
  );
  return {
    recordOf,
    updateActivity(...records: ActivityRecordLike[]) {
      act(() => {
        activity.push(records);
      });
    },
    update(next: Partial<typeof view>) {
      act(() => {
        view = { ...view, ...next };
        for (const listener of listeners) {
          listener();
        }
      });
    },
  };
}

function simulateReadyConnection() {
  const watching = new Set<() => void>();
  generation.mockReturnValue(1);
  native.watchHostActionReadiness.mockImplementation((_plugin, _route, invalidate) => {
    watching.add(invalidate);
    return () => {
      watching.delete(invalidate);
    };
  });

  return {
    expireIdle() {
      if (watching.size === 0) {
        generation.mockReturnValue(undefined);
      }
    },
    replace() {
      generation.mockReturnValue(2);
      for (const invalidate of watching) {
        invalidate();
      }
    },
  };
}

function selected() {
  return screen.getByRole('checkbox', { name: 'Select all loaded rows' });
}

async function selectAll() {
  fireEvent.click(await screen.findByRole('checkbox', { name: 'Select all loaded rows' }));
}

/** The batch command is aria-busy while the host confirms and admits it; no dialog stands in for that. */
async function admitted() {
  await waitFor(() => {
    expect(native.runBulkAction).toHaveBeenCalled();
    expect(screen.getByRole('button', { name: /^Restart…?$/ })).not.toHaveAttribute('aria-busy');
  });
  expect(screen.queryByRole('dialog', { name: 'Running action' })).toBeNull();
}

function run() {
  fireEvent.click(screen.getByRole('button', { name: /^Restart…?$/ }));
}

async function fillForm() {
  const dialog = await screen.findByRole('dialog', { name: /^Restart/ });
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Reason' }), {
    target: { value: 'Rotate certificates' },
  });
  return within(dialog).getByRole('button', { name: 'Restart' });
}

beforeAll(installDialog);
beforeEach(() => {
  native.GetActions.mockReset();
  native.startResourceAction.mockReset();
  generation.mockReset();
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(4000);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1000);
  native.runBulkAction.mockReset().mockResolvedValue(parent('running'));
  native.watchHostActionReadiness.mockReset().mockImplementation(() => () => undefined);
  native.withHostActionConnectionReady
    .mockReset()
    .mockImplementation(async (_plugin, _route, dispatch) => dispatch());
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('list bulk actions', () => {
  it('restarts three named deployments with one shared form and sends the exact selection in one request', async () => {
    const approval = Promise.withResolvers<ActivityRecordLike>();
    native.runBulkAction.mockReturnValue(approval.promise);
    const { recordOf, update, updateActivity } = scenario(deployments, withParameters);
    await screen.findByRole('checkbox', { name: 'Select api' });
    expect(recordOf).not.toHaveBeenCalled();
    expect(native.GetActions.mock.calls.filter(([, , type]) => type === typeTarget.type)).toEqual([
      ['acme', { connection: 'north' }, typeTarget.type],
    ]);
    const discoveryCalls = native.GetActions.mock.calls.length;
    await selectAll();
    expect(screen.getByRole('button', { name: /^Restart…?$/ })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Single only' })).toBeNull();
    // Selecting reads each pinned row's record once, for the identity the row is selected by; offering the action reads none.
    expect(recordOf).toHaveBeenCalledTimes(deployments.length);
    expect(native.GetActions).toHaveBeenCalledTimes(discoveryCalls);
    run();
    fireEvent.click(await fillForm());

    await waitFor(() => {
      expect(native.runBulkAction).toHaveBeenCalledOnce();
    });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByRole('button', { name: /^Restart…?$/ })).toHaveAttribute(
      'aria-busy',
      'true',
    );
    expect(selected()).toBeChecked();
    expect(native.runBulkAction).toHaveBeenCalledOnce();
    const requests = native.runBulkAction.mock.calls[0][1].requests as ActionRequest[];
    expect(requests.map((request) => request.reference?.address.id)).toEqual([
      'api',
      'worker',
      'scheduler',
    ]);
    expect(requests.map((request) => request.input)).toEqual(
      Array(3).fill({
        kind: 'map',
        value: { reason: { kind: 'string', value: 'Rotate certificates' } },
      }),
    );
    expect(native.startResourceAction).not.toHaveBeenCalled();

    await act(async () => {
      approval.resolve(parent('running'));
    });
    expect(screen.getByRole('button', { name: /^Restart…?$/ })).not.toHaveAttribute('aria-busy');
    expect(selected()).toBeChecked();
    update({ rows: [row('api', { revision: '8' }), ...deployments.slice(1)] });
    updateActivity(parent('succeeded'));
    expect(selected()).not.toBeChecked();
    expect(screen.queryByText('3 selected')).toBeNull();
  });

  it.each([
    { evidence: 'same incarnation', incarnation: 'with', clears: true },
    { evidence: 'different incarnation', incarnation: 'with', clears: false },
    { evidence: 'other connection', incarnation: 'with', clears: false },
    { evidence: 'missing record', incarnation: 'with', clears: true },
    { evidence: 'missing record', incarnation: 'without', clears: false },
  ] as const)(
    'only clears after a rollout if terminal identity is provable: $evidence, record $incarnation an incarnation',
    async ({ evidence, incarnation, clears }) => {
      // A record without an incarnation selects the row by its key only: it proves no identity once the record is gone.
      const rows =
        incarnation === 'with'
          ? deployments
          : deployments.map(({ name }) => row(name, { incarnation: '' }));
      const { recordOf, update, updateActivity } = scenario(rows);
      await selectAll();
      run();
      await admitted();

      updateActivity(parent('running'));
      recordOf.mockReturnValue(undefined);
      await act(async () => {
        update({ rows: [...rows] });
      });
      expect(selected()).toBeChecked();

      if (evidence !== 'missing record') {
        const updated = row('api', { revision: '8' });
        // A terminal record of another incarnation is another resource: it does not complete the batch, and its row leaves the selection.
        const observed =
          evidence === 'different incarnation'
            ? row('api', { revision: '8', incarnation: 'replaced' }).observed
            : evidence === 'other connection'
              ? { ...updated.observed, route: { connection: 'other' } }
              : updated.observed;
        recordOf.mockImplementation((item) =>
          item.key === updated.key ? observed : (item as Row).observed,
        );
        update({ rows: [updated, ...rows.slice(1)] });
      }

      updateActivity(parent('succeeded'));
      if (clears) {
        expect(selected()).not.toBeChecked();
      } else if (evidence === 'different incarnation') {
        // The rows that were not replaced stay selected and nothing is cleared: the replaced one is no longer part of the selection.
        expect(selected()).toBePartiallyChecked();
        expect(screen.getByRole('checkbox', { name: 'Select api' })).not.toBeChecked();
        expect(screen.getByRole('checkbox', { name: 'Select worker' })).toBeChecked();
        expect(screen.getByRole('checkbox', { name: 'Select scheduler' })).toBeChecked();
      } else {
        expect(selected()).toBeChecked();
      }
    },
  );

  it('does not let a replacement row that has no record stand for the row it replaced', async () => {
    const { recordOf, update, updateActivity } = scenario(deployments);
    await selectAll();
    run();
    await admitted();

    updateActivity(parent('running'));
    // The accepted write retired the displayed records, and the source then gave the first row as a new object: nothing proves that it is what was selected.
    recordOf.mockReturnValue(undefined);
    await act(async () => {
      update({ rows: [row('api', { revision: '8' }), ...deployments.slice(1)] });
    });
    updateActivity(parent('succeeded'));
    expect(selected()).toBePartiallyChecked();
    expect(screen.getByRole('checkbox', { name: 'Select api' })).not.toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Select worker' })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Select scheduler' })).toBeChecked();
  });

  it.each([1, 50])(
    'runs %i selected resources as one accepted batch with cold connection readiness',
    async (count) => {
      native.withHostActionConnectionReady.mockImplementationOnce(
        async (_plugin, _route, dispatch) => {
          generation.mockReturnValue(1);
          return dispatch();
        },
      );
      const { updateActivity } = scenario(
        Array.from({ length: count }, (_, index) => row(`item-${index}`)),
      );
      await selectAll();
      run();
      await admitted();
      expect(screen.getByText(`${count} selected`)).toBeVisible();
      updateActivity(parent('succeeded'));
      expect(screen.queryByText(`${count} selected`)).toBeNull();
      expect(native.runBulkAction).toHaveBeenCalledOnce();
      const requests = native.runBulkAction.mock.calls[0][1].requests as ActionRequest[];
      expect(requests.map((request) => request.reference?.address.id)).toEqual(
        Array.from({ length: count }, (_, index) => `item-${index}`),
      );
    },
  );

  it('explains the limit on 51 selections without resolving targets, splitting or clearing the selection', async () => {
    const rows = Array.from({ length: 51 }, (_, index) => row(`item-${index}`));
    const { recordOf } = scenario(rows);
    await selectAll();
    // Selecting read each row's record once, for its identity; activating the refused action reads none.
    expect(recordOf).toHaveBeenCalledTimes(rows.length);
    expect(screen.getByRole('button', { name: /^Restart…?$/ })).toHaveAccessibleDescription(
      'Select at most 50 resources for this action.',
    );
    run();
    expect(screen.getByText('51 selected')).toBeVisible();
    expect(recordOf).toHaveBeenCalledTimes(rows.length);
    expect(native.runBulkAction).not.toHaveBeenCalled();
  });

  it.each([
    [
      'duplicate addresses with distinct row keys and incarnations',
      row('copy of api', { id: 'api' }),
      'Select each resource only once.',
    ],
    [
      'an unavailable member',
      row('copy of api', { restartable: false }),
      'acme says: “Some deployments cannot be restarted.”',
    ],
    [
      'a member from another scope',
      row('copy of api', { bay: 'other' }),
      'Some selected resources are unavailable for this action.',
    ],
  ])(
    'keeps the selection and reports %s instead of sending a partial batch',
    async (_label, second, reason) => {
      scenario([deployments[0], second]);
      await selectAll();
      run();
      expect(await screen.findByText(reason)).toBeVisible();
      expect(screen.getByText('2 selected')).toBeVisible();
      expect(native.runBulkAction).not.toHaveBeenCalled();
    },
  );

  it.each(['refreshing', 'new revision', 'filter', 'lookup gap'] as const)(
    'retires a pending batch when the displayed list changes: %s',
    async (change) => {
      const { recordOf, update } = scenario(deployments, withParameters);
      await selectAll();
      run();
      const proceed = await fillForm();
      if (change === 'refreshing') {
        update({ refreshing: true });
      } else if (change === 'new revision') {
        update({ rows: [row('api', { revision: '8' }), ...deployments.slice(1)] });
      } else if (change === 'lookup gap') {
        recordOf.mockReturnValue(undefined);
        update({ rows: [...deployments] });
      } else {
        const search = screen.getByRole('searchbox', { name: 'Search Deployments' });
        fireEvent.change(search, { target: { value: 'worker' } });
        fireEvent.keyDown(search, { key: 'Enter' });
      }

      fireEvent.click(proceed);
      await screen.findByRole('alert');
      expect(screen.getByRole('dialog', { name: /^Restart: \d+ resources$/ })).toBeVisible();
      expect(native.runBulkAction).not.toHaveBeenCalled();
    },
  );

  it.each(['its form is open', 'the batch is on its way'] as const)(
    'keeps a batch while the window is out of sight and %s',
    async (at) => {
      const approval = Promise.withResolvers<never>();
      const cancel = vi.fn();
      native.runBulkAction.mockReturnValue(Object.assign(approval.promise, { cancel }));
      scenario(deployments, at === 'its form is open' ? withParameters : restart);
      await selectAll();
      run();
      const proceed = at === 'its form is open' ? await fillForm() : undefined;
      if (proceed === undefined) {
        await waitFor(() => {
          expect(native.runBulkAction).toHaveBeenCalledOnce();
        });
      }

      const cover = async (hidden: boolean) => {
        await act(async () => {
          Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
          document.dispatchEvent(new Event('visibilitychange'));
        });
      };

      try {
        await cover(true);
        await cover(false);
      } finally {
        Reflect.deleteProperty(document, 'hidden');
      }

      if (proceed !== undefined) {
        expect(proceed).toBeInTheDocument();
        fireEvent.click(proceed);
        await waitFor(() => {
          expect(native.runBulkAction).toHaveBeenCalledOnce();
        });
      }

      expect(cancel).not.toHaveBeenCalled();
      expect(screen.queryByRole('alert')).toBeNull();
    },
  );

  it('cancels an outstanding native prompt when membership changes', async () => {
    const approval = Promise.withResolvers<never>();
    const cancel = vi.fn(() => {
      approval.reject(new Error('Prompt cancelled'));
    });
    native.runBulkAction.mockReturnValue(Object.assign(approval.promise, { cancel }));
    scenario(deployments);
    await selectAll();
    run();
    await waitFor(() => {
      expect(native.runBulkAction).toHaveBeenCalledOnce();
    });
    expect(screen.getByRole('button', { name: /^Restart…?$/ })).toHaveAttribute(
      'aria-busy',
      'true',
    );

    fireEvent.click(screen.getByRole('checkbox', { name: 'Select worker' }));

    await screen.findByRole('alert');
    expect(screen.getByRole('dialog', { name: /^Restart: \d+ resources$/ })).toBeVisible();
    expect(cancel).toHaveBeenCalledOnce();
    expect(screen.getByText('2 selected')).toBeVisible();
  });

  it('offers a command that declares the provider arm before and after a selection, and leaves the provider to the batch check of the host', async () => {
    const armed: ActionDescriptor = {
      ...restart,
      availability: { ...restart.availability!, provider: { operations: ['deployments:restart'] } },
    };
    scenario(deployments, armed);
    // Targets are unknown before a selection: the command is there, not disabled for want of an answer.
    expect(await screen.findByRole('checkbox', { name: 'Select api' })).toBeVisible();
    await selectAll();
    expect(screen.getByRole('button', { name: /^Restart…?$/ })).not.toHaveAccessibleDescription(
      /unavailable|checked/i,
    );
    run();
    await admitted();
    // No menu asked the provider: the hub asks about every child before it asks the person.
    expect(native.runBulkAction).toHaveBeenCalledOnce();
    expect(screen.queryByText(/unavailable for this action/i)).toBeNull();
  });

  it('keeps the selection when native consent is declined', async () => {
    native.runBulkAction.mockRejectedValue({
      code: 'CANCELLED',
      title: 'Cancelled',
      status: 499,
      detail: 'Declined',
    });
    scenario(deployments);
    await selectAll();
    run();

    await screen.findByRole('alert');
    expect(screen.getByRole('dialog', { name: /^Restart: \d+ resources$/ })).toBeVisible();
    expect(selected()).toBeChecked();
    expect(screen.getByText('3 selected')).toBeVisible();
  });

  it('keeps the selection when an admitted parent reports partial completion in Activity', async () => {
    const { updateActivity } = scenario(deployments);
    await selectAll();
    run();
    await admitted();

    updateActivity(parent('failed'));
    expect(screen.getByText('3 selected')).toBeVisible();
    expect(selected()).toBeChecked();
  });

  it('keeps the common parameter draft across an idle readiness expiry', async () => {
    const connection = simulateReadyConnection();
    const { updateActivity } = scenario(deployments, withParameters);
    await selectAll();
    run();
    const proceed = await fillForm();

    connection.expireIdle();
    expect(screen.getByRole('textbox', { name: 'Reason' })).toHaveValue('Rotate certificates');
    fireEvent.click(proceed);

    await waitFor(() => {
      expect(native.runBulkAction).toHaveBeenCalledOnce();
    });
    await admitted();
    expect(screen.queryByRole('dialog', { name: / failed$/ })).toBeNull();
    updateActivity(parent('succeeded'));
    await waitFor(() => {
      expect(selected()).not.toBeChecked();
    });
  });

  it.each(['idle expiry', 'readiness lost', 'readiness lost after a cold start'] as const)(
    'fences a slow admitted batch through %s',
    async (change) => {
      const connection = simulateReadyConnection();
      if (change === 'readiness lost after a cold start') {
        generation.mockReturnValue(undefined);
        native.withHostActionConnectionReady.mockImplementationOnce(
          async (_plugin, _route, dispatch) => {
            generation.mockReturnValue(1);
            return dispatch();
          },
        );
      }

      const { updateActivity } = scenario(deployments);
      await selectAll();
      run();
      await admitted();

      if (change === 'idle expiry') {
        connection.expireIdle();
      } else {
        act(() => {
          connection.replace();
        });
      }

      updateActivity(parent('succeeded'));

      if (change === 'idle expiry') {
        expect(selected()).not.toBeChecked();
      } else {
        expect(selected()).toBeChecked();
      }
    },
  );

  it('does not clear reselected rows on old success or keep the runner busy until completion', async () => {
    native.runBulkAction
      .mockResolvedValueOnce(parent('running', 'first'))
      .mockResolvedValueOnce(parent('running', 'second'));
    const { updateActivity } = scenario(deployments);
    await selectAll();
    run();
    await admitted();

    fireEvent.click(selected());
    fireEvent.click(selected());
    run();
    await admitted();

    updateActivity(parent('succeeded', 'first'));
    expect(screen.getByText('3 selected')).toBeVisible();
    updateActivity(parent('succeeded', 'first'), parent('succeeded', 'second'));
    expect(selected()).not.toBeChecked();
  });
});
