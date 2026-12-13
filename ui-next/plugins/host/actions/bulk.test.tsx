import { MenuHost } from '@omniviewdev/kit';
import type { ActionDescriptor, ActionRequest, HostRecord, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useSyncExternalStore } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../../../shell/palette/testing';
import { createActivityFeed, type ActivityRecordLike, type TaskState } from '../../../shell/panel/activity';
import { admitOrThrow } from '../../contract/admit';
import { acme, answering, widgetPage, type Widget } from '../../testing';
import type { ConnectionsApi } from '../connections/api';
import { pluginSource, unusedVerbs } from '../homeTesting';
import { PluginHost } from '../PluginHost';
import { nativeWitness } from '../resourceDelete';

const native = vi.hoisted(() => ({
  GetActions: vi.fn(),
  runBulkAction: vi.fn(),
  startResourceAction: vi.fn(),
  watchHostActionReadiness: vi.fn<(_plugin: string, _route: unknown, invalidate: () => void) => () => void>(),
  withHostActionConnectionReady: vi.fn<(_plugin: string, _route: unknown, dispatch: () => Promise<unknown>) => Promise<unknown>>(),
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async original => ({ ...await original<Record<string, unknown>>(), ...native }));
const generation = vi.hoisted(() => vi.fn<() => number | undefined>());
vi.mock('../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness', async original => ({
  ...await original<Record<string, unknown>>(),
  getConnectionReadinessGeneration: generation,
  captureConnectionReadiness: () => {
    const captured = generation();
    return captured === undefined ? undefined : { generation: captured, current: () => generation() === captured };
  },
  watchActionConnectionReadiness: (plugin: string, connection: string, invalidate: () => void) =>
    native.watchHostActionReadiness(plugin, { connection }, invalidate),
}));

const typeTarget: TypeActionTarget = {
  provider: 'acme', authority: 'workshop', type: 'deployment', scope: [{ dimension: 'bay', match: 'oneOf', values: ['2'] }],
};
const restart: ActionDescriptor = {
  id: 'restart', label: 'Restart', description: '', icon: 'rotate-cw', scope: 'instance',
  effect: 'write', streaming: false, bulk: true,
  confirmation: { title: 'Restart deployments?', label: 'Restart deployments' },
  availability: {
    representation: 'current', when: [{ field: ['restartable'], op: 'equals', value: { kind: 'bool', value: true } }],
    reason: 'Some deployments cannot be restarted.',
  },
};
const withParameters: ActionDescriptor = {
  ...restart, paramsSchema: { type: 'object', properties: { reason: { type: 'string' } }, required: ['reason'] },
};

type Row = Widget & { readonly observed: HostRecord };
function row(name: string, { id = name, revision = '7', bay = '2', restartable = true, incarnation = `birth:${name}` } = {}): Row {
  return {
    key: name, name, observed: {
      key: `record:${name}`, addressKey: `address:${id}`, targetId: 'collection', route: { connection: 'north' },
      record: {
        reference: {
          address: { provider: 'acme', authority: 'workshop', type: 'deployment', scope: [{ dimension: 'bay', value: bay }], id },
          incarnation,
        },
        sourceRevision: revision, representation: { id: 'current', revision: '1' }, coverage: { kind: 'complete', paths: [] },
        body: { kind: 'map', value: { restartable: { kind: 'bool', value: restartable } } },
      },
    },
  };
}

const deployments = [row('api'), row('worker'), row('scheduler')];
const noShells = Object.freeze([]);

function parent(state: TaskState, id = 'operation'): ActivityRecordLike {
  return {
    id, kind: 'task', severity: state === 'failed' ? 'error' : 'info',
    createdAt: '2026-12-12T00:00:00Z', source: { pluginID: 'acme', connectionID: 'north' },
    actor: { kind: 'you' }, presentation: {
      title: 'Restart', ...(state === 'failed' ? { message: '2 succeeded, 1 failed' } : {}),
    },
    task: { state, cancellation: 'unsupported' }, visibility: { read: false },
  };
}

function scenario(rows: readonly Row[], descriptor = restart, witness: 'native' | 'opaque' | 'absent' = 'native') {
  native.GetActions.mockResolvedValue([descriptor, { ...descriptor, id: 'alpha', label: 'Single only', bulk: false }]);
  const listeners = new Set<() => void>();
  let view = { rows, refreshing: false };
  const subscribe = (listener: () => void) => {
    listeners.add(listener);
    return () => listeners.delete(listener);
  };

  const snapshot = () => view;
  const recordOf = vi.fn((item: Widget): HostRecord | undefined => (item as Row).observed);
  const selectionIdentity = witness === 'absent' ? undefined : (item: Widget) => {
    const { reference } = (item as Row).observed.record;
    return witness === 'native' ? reference : nativeWitness(reference) ?? item.key;
  };

  const widgets = widgetPage('Deployments', function useDeployments(context) {
    const state = useSyncExternalStore(subscribe, snapshot);
    const list = answering(state.rows, 'Deployments')(context);
    return {
      ...list, source: { ...list.source, refreshing: state.refreshing },
      actionTypeTarget: typeTarget, actionRecord: recordOf,
      selectionIdentity,
    };
  });
  const entry = {
    id: 'acme', name: 'Acme', phase: 'ready' as const, generation: 'fixture',
    contribution: admitOrThrow({ contributionV1: acme({ pages: {
      ...acme().pages,
      widgets: { ...widgets, definition: { ...widgets.definition, rowLabel: (row: Widget) => row.name } },
    } }) }),
  };
  const connections: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [{ connection: { id: 'north', name: 'North lab' }, readiness: 'CONNECTED' }] }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const activity = createActivityFeed({ cancel: async () => undefined, markRead: async () => undefined });
  render(<MenuHost><PluginHost plugins={pluginSource([entry])} inventory="ready"
    link={{ plugin: 'acme', page: 'widgets', connection: 'north', params: {} }} connections={connections}
    activity={activity.feed} terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }}
    onRetry={() => undefined} onRetryInventory={() => undefined} /></MenuHost>);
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

function run() {
  fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
}

async function fillForm() {
  const dialog = await screen.findByRole('dialog', { name: 'Restart' });
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'reason' }), { target: { value: 'Rotate certificates' } });
  return within(dialog).getByRole('button', { name: 'Continue' });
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
  native.withHostActionConnectionReady.mockReset().mockImplementation(async (_plugin, _route, dispatch) => dispatch());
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
    expect(screen.getByRole('button', { name: 'Restart' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Single only' })).toBeNull();
    expect(recordOf).not.toHaveBeenCalled();
    expect(native.GetActions).toHaveBeenCalledTimes(discoveryCalls);
    run();
    fireEvent.click(await fillForm());

    const waiting = await screen.findByRole('dialog', { name: 'Running action' });
    expect(within(waiting).queryByRole('button', { name: 'Restart deployments' })).toBeNull();
    expect(selected()).toBeChecked();
    expect(native.runBulkAction).toHaveBeenCalledOnce();
    const requests = native.runBulkAction.mock.calls[0][1].requests as ActionRequest[];
    expect(requests.map(request => request.reference?.address.id)).toEqual(['api', 'worker', 'scheduler']);
    expect(requests.map(request => request.input)).toEqual(Array(3).fill({ kind: 'map', value: { reason: { kind: 'string', value: 'Rotate certificates' } } }));
    expect(native.startResourceAction).not.toHaveBeenCalled();

    await act(async () => {
      approval.resolve(parent('running'));
    });
    expect(screen.queryByRole('dialog', { name: 'Running action' })).toBeNull();
    expect(selected()).toBeChecked();
    update({ rows: [row('api', { revision: '8' }), ...deployments.slice(1)] });
    updateActivity(parent('succeeded'));
    expect(selected()).not.toBeChecked();
    expect(screen.queryByText('3 selected')).toBeNull();
  });

  it.each([
    { evidence: 'same incarnation', witness: 'native', clears: true },
    { evidence: 'different incarnation', witness: 'native', clears: false },
    { evidence: 'other connection', witness: 'native', clears: false },
    { evidence: 'missing record', witness: 'native', clears: true },
    { evidence: 'missing record', witness: 'opaque', clears: false },
    { evidence: 'missing record', witness: 'absent', clears: false },
  ] as const)(
    'only clears after a rollout if terminal identity is provable: $evidence, $witness witness',
    async ({ evidence, witness, clears }) => {
      const { recordOf, update, updateActivity } = scenario(deployments, restart, witness);
      await selectAll();
      run();
      await waitFor(() => {
        expect(screen.queryByRole('dialog', { name: 'Running action' })).toBeNull();
      });

      updateActivity(parent('running'));
      recordOf.mockReturnValue(undefined);
      await act(async () => {
        update({ rows: [...deployments] });
      });
      expect(selected()).toBeChecked();

      if (evidence !== 'missing record') {
        const updated = row('api', { revision: '8' });
        // A matching selection witness cannot override a conflicting terminal record.
        const observed = evidence === 'different incarnation' ? row('api', { revision: '8', incarnation: 'replaced' }).observed
          : evidence === 'other connection' ? { ...updated.observed, route: { connection: 'other' } } : updated.observed;
        recordOf.mockImplementation(item => item.key === updated.key ? observed : (item as Row).observed);
        update({ rows: [updated, ...deployments.slice(1)] });
      }

      updateActivity(parent('succeeded'));
      if (clears) {
        expect(selected()).not.toBeChecked();
      } else {
        expect(selected()).toBeChecked();
      }
    },
  );

  it.each([1, 50])('runs %i selected resources as one accepted batch with cold connection readiness', async count => {
    native.withHostActionConnectionReady.mockImplementationOnce(async (_plugin, _route, dispatch) => {
      generation.mockReturnValue(1);
      return dispatch();
    });
    const { updateActivity } = scenario(Array.from({ length: count }, (_, index) => row(`item-${index}`)));
    await selectAll();
    run();
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: 'Running action' })).toBeNull();
    });
    expect(screen.getByText(`${count} selected`)).toBeVisible();
    updateActivity(parent('succeeded'));
    expect(screen.queryByText(`${count} selected`)).toBeNull();
    expect(native.runBulkAction).toHaveBeenCalledOnce();
    const requests = native.runBulkAction.mock.calls[0][1].requests as ActionRequest[];
    expect(requests.map(request => request.reference?.address.id)).toEqual(Array.from({ length: count }, (_, index) => `item-${index}`));
  });

  it('explains the limit on 51 selections without resolving targets, splitting or clearing the selection', async () => {
    const { recordOf } = scenario(Array.from({ length: 51 }, (_, index) => row(`item-${index}`)));
    await selectAll();
    expect(screen.getByRole('button', { name: 'Restart' })).toHaveAccessibleDescription('Select at most 50 resources for this action.');
    run();
    expect(screen.getByText('51 selected')).toBeVisible();
    expect(recordOf).not.toHaveBeenCalled();
    expect(native.runBulkAction).not.toHaveBeenCalled();
  });

  it.each([
    ['duplicate addresses with distinct row keys and incarnations', row('copy of api', { id: 'api' }), 'Select each resource only once.'],
    ['an unavailable member', row('copy of api', { restartable: false }), 'Some deployments cannot be restarted.'],
    ['a member from another scope', row('copy of api', { bay: 'other' }), 'Some selected resources are unavailable for this action.'],
  ])('keeps the selection and reports %s instead of sending a partial batch', async (_label, second, reason) => {
    scenario([deployments[0], second]);
    await selectAll();
    run();
    expect(await screen.findByText(reason)).toBeVisible();
    expect(screen.getByText('2 selected')).toBeVisible();
    expect(native.runBulkAction).not.toHaveBeenCalled();
  });

  it.each(['refreshing', 'new revision', 'filter', 'lookup gap'] as const)('retires a pending batch when the displayed list changes: %s', async change => {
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
    expect(await screen.findByRole('dialog', { name: 'Action failed' })).toBeVisible();
    expect(native.runBulkAction).not.toHaveBeenCalled();
  });

  it('cancels an outstanding native prompt when membership changes', async () => {
    const approval = Promise.withResolvers<never>();
    const cancel = vi.fn(() => {
      approval.reject(new Error('Prompt cancelled'));
    });
    native.runBulkAction.mockReturnValue(Object.assign(approval.promise, { cancel }));
    scenario(deployments);
    await selectAll();
    run();
    await screen.findByRole('dialog', { name: 'Running action' });

    fireEvent.click(screen.getByRole('checkbox', { name: 'Select worker' }));

    expect(await screen.findByRole('dialog', { name: 'Action failed' })).toBeVisible();
    expect(cancel).toHaveBeenCalledOnce();
    expect(screen.getByText('2 selected')).toBeVisible();
  });

  it('keeps the selection when native consent is declined', async () => {
    native.runBulkAction.mockRejectedValue({ code: 'CANCELLED', title: 'Cancelled', status: 499, detail: 'Declined' });
    scenario(deployments);
    await selectAll();
    run();

    expect(await screen.findByRole('dialog', { name: 'Action failed' })).toBeVisible();
    expect(selected()).toBeChecked();
    expect(screen.getByText('3 selected')).toBeVisible();
  });

  it('keeps the selection when an admitted parent reports partial completion in Activity', async () => {
    const { updateActivity } = scenario(deployments);
    await selectAll();
    run();
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: 'Running action' })).toBeNull();
    });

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
    expect(screen.getByRole('textbox', { name: 'reason' })).toHaveValue('Rotate certificates');
    fireEvent.click(proceed);

    await waitFor(() => {
      expect(native.runBulkAction).toHaveBeenCalledOnce();
      expect(screen.queryByRole('dialog', { name: 'Running action' })).toBeNull();
    });
    expect(screen.queryByRole('dialog', { name: 'Action failed' })).toBeNull();
    updateActivity(parent('succeeded'));
    await waitFor(() => {
      expect(selected()).not.toBeChecked();
    });
  });

  it.each(['idle expiry', 'readiness lost', 'readiness lost after a cold start'] as const)('fences a slow admitted batch through %s', async change => {
    const connection = simulateReadyConnection();
    if (change === 'readiness lost after a cold start') {
      generation.mockReturnValue(undefined);
      native.withHostActionConnectionReady.mockImplementationOnce(async (_plugin, _route, dispatch) => {
        generation.mockReturnValue(1);
        return dispatch();
      });
    }

    const { updateActivity } = scenario(deployments);
    await selectAll();
    run();
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: 'Running action' })).toBeNull();
    });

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
  });

  it('does not clear reselected rows on old success or keep the runner busy until completion', async () => {
    native.runBulkAction.mockResolvedValueOnce(parent('running', 'first')).mockResolvedValueOnce(parent('running', 'second'));
    const { updateActivity } = scenario(deployments);
    await selectAll();
    run();
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: 'Running action' })).toBeNull();
    });

    fireEvent.click(selected());
    fireEvent.click(selected());
    run();
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: 'Running action' })).toBeNull();
    });

    updateActivity(parent('succeeded', 'first'));
    expect(screen.getByText('3 selected')).toBeVisible();
    updateActivity(parent('succeeded', 'first'), parent('succeeded', 'second'));
    expect(selected()).not.toBeChecked();
  });
});
