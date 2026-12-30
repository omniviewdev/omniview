import { panelSwitch } from '../../../../shell/panel/testing';
import { MenuHost } from '@omniviewdev/kit';
import type {
  ActionDescriptor,
  HostRecord,
  ResourceReference,
  TypeActionTarget,
} from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import * as Wails from '@wailsio/runtime';
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest';
import { GetActions } from '../../../../../packages/omniviewdev-runtime/src/action/host';
import { createPanelStore, type PaletteScope } from '../../../../shell';
import { installDialog, teardown } from '../../../../shell/palette/testing';
import { createActivityFeed, type ActivityRecordLike } from '../../../../shell/panel/activity';
import { task, units } from '../../../../shell/panel/operations/testing';
import { admitOrThrow } from '../../../contract/admit';
import { acme, answering, widgetPage, type Widget } from '../../../testing';
import type { ConnectionsApi } from '../../connections/api';
import { pluginSource, unusedVerbs } from '../../home/homeTesting';
import { PluginHost } from '../../PluginHost';
import { fakeProblemsService } from '../../problems/testing';
// The tools' bodies are lazy chunks: loaded here, so that no test waits on the clock for their transform.
import '../../../../shell/panel/operations/OperationsBody';
import '../../problems/ProblemsTool';
import type { Row } from '../../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import { createActionStore } from '../store';
import type { ActionItemV1, ActionTargetV1 } from '../types';
import { projectBulk } from './bulk';
import { customDocument, memoryBindings, memoryHost } from '../../../../shell/chords/testing';
import { provideKeymapBindings } from '../../../../shell/chords/windowBindings';
import { actionChordKey, projectChords } from './chords';
import { projectExtensionAction } from './extension';
import { projectOperationRetry } from './operations';
import { projectPalette } from './palette';
import { problemProposal, projectProblemFixes } from './problems';

const native = vi.hoisted(() => ({
  service: 'github.com/omniviewdev/omniview/backend/pkg/actions.Service.',
  catalogs: new Map<string, string>(),
}));
vi.mock('@wailsio/runtime', async (original) => {
  const runtime = await original<typeof Wails>();
  return {
    ...runtime,
    Call: {
      ...runtime.Call,
      // oxlint-disable-next-line typescript/promise-function-async -- Keep the cancellable Wails return value.
      ByName: vi.fn((method: string, ...args: unknown[]) =>
        method === `${native.service}ListPinned`
          ? runtime.CancellablePromise.resolve(native.catalogs.get(JSON.stringify(args)) ?? '[]')
          : runtime.Call.ByName(method, ...args),
      ),
      // oxlint-disable-next-line conventions/naming-convention -- Match the Wails binding entry point.
      ByID: vi.fn(runtime.Call.ByID),
      Call: vi.fn(runtime.Call.Call),
    },
  };
});

const pluginID = 'acme';
const route = { connection: 'north' };
const pluginRoute = { connection: '' };
const type: TypeActionTarget = {
  provider: 'acme',
  authority: 'workshop',
  type: 'acme/widget',
  scope: [],
};
const typeTarget = { pluginID, route, typeTarget: type };
const pluginTarget = { pluginID, route: pluginRoute };
const reference = (id: string): ResourceReference => ({
  address: { ...type, scope: [], id },
  incarnation: `birth:${id}`,
});
const instance: ActionTargetV1 = { pluginID, route, reference: reference('relay') };
const restart: ActionDescriptor = {
  id: 'restart',
  label: 'Restart widget',
  description: '',
  icon: 'rotate-cw',
  scope: 'instance',
  effect: 'write',
  streaming: false,
  bulk: true,
  presentation: { palette: true },
};
const inspect: ActionDescriptor = {
  ...restart,
  id: 'inspect',
  label: 'Inspect widget',
  effect: 'read',
  bulk: false,
};
const rebuild: ActionDescriptor = {
  id: 'rebuild-index',
  label: 'Rebuild widget index',
  description: '',
  icon: 'rotate-cw',
  scope: 'type',
  effect: 'write',
  streaming: false,
  keybinding: 'Alt+Shift+F9',
};
const clearCache: ActionDescriptor = {
  id: 'clear-cache',
  label: 'Clear widget cache',
  description: '',
  icon: 'rotate-cw',
  scope: 'plugin',
  effect: 'write',
  streaming: false,
};
const rebuildDigest = 'a'.repeat(64);

function serveCatalog(
  target: ActionTargetV1,
  kind: string,
  descriptors: readonly ActionDescriptor[],
) {
  native.catalogs.set(
    JSON.stringify([target.pluginID, target.route, kind]),
    JSON.stringify(
      descriptors.map((descriptor, index) => ({
        descriptor,
        digest: descriptor.id === rebuild.id ? rebuildDigest : index.toString(16).padStart(64, '0'),
      })),
    ),
  );
}

const actionCalls = () =>
  vi.mocked(Wails.Call.ByName).mock.calls.filter(([method]) => method.startsWith(native.service));
const wailsCallCounts = () => ({
  byName: vi.mocked(Wails.Call.ByName).mock.calls.length,
  byID: vi.mocked(Wails.Call.ByID).mock.calls.length,
  byOptions: vi.mocked(Wails.Call.Call).mock.calls.length,
});

const failed: ActivityRecordLike = {
  ...task('failed-rebuild', {
    title: rebuild.label,
    state: 'failed',
    source: { pluginID, connectionID: route.connection },
  }),
  actor: { kind: 'you' },
  retryEligible: true,
  retryRootId: 'failed-rebuild',
  attempt: 1,
  typeTarget: type,
  action: {
    id: rebuild.id,
    label: rebuild.label,
    scope: rebuild.scope,
    effect: rebuild.effect,
    digest: rebuildDigest,
  },
};
const firing: ActivityRecordLike = {
  id: 'relay-alert',
  kind: 'alert',
  severity: 'warning',
  createdAt: failed.createdAt,
  visibility: { read: false },
  source: {
    pluginID,
    connectionID: route.connection,
    resource: { ...instance, reference: reference('relay') },
  },
  alert: { key: 'relay', occurrences: 1, state: 'firing' },
  presentation: {
    title: 'Relay needs attention',
    actions: [
      {
        kind: 'resource-action',
        intent: { pluginID, request: { route, reference: reference('relay'), action: restart.id } },
      },
    ],
  },
};

beforeAll(installDialog);
afterAll(teardown);
beforeEach(() => {
  native.catalogs.clear();
  vi.mocked(Wails.Call.ByName).mockClear();
  vi.mocked(Wails.Call.ByID).mockClear();
  vi.mocked(Wails.Call.Call).mockClear();
});
afterEach(() => {
  cleanup();
  provideKeymapBindings(window, undefined);
  vi.restoreAllMocks();
});

const commands: PaletteScope = { kind: 'commands', plugin: null, chips: [], scope: null };

function measure<T>(scenario: string, project: () => T, check: (result: T) => void) {
  const warmup = 20;
  for (let i = 0; i < warmup; ++i) {
    project();
  }

  const samplesMs = Array.from({ length: 100 }, () => {
    const start = performance.now();
    const result = project();
    const elapsed = performance.now() - start;
    check(result);
    return elapsed;
  });
  const ranked = samplesMs.slice().sort((a, b) => a - b);
  const p95Ms = ranked[Math.ceil(ranked.length * 0.95) - 1];
  console.log(`ACTION_BASELINE ${JSON.stringify({ scenario, warmup, p95Ms, samplesMs })}`);
}

it.runIf(process.env.OMNIVIEW_ACTION_BASELINE === '1')(
  'action baseline: non-menu projections from retained action catalogs',
  async () => {
    const alternatives = Array.from({ length: 28 }, (_, index): ActionDescriptor => ({
      ...restart,
      id: `maintain-${index}`,
      label: `Maintain widget ${index}`,
      bulk: index % 2 === 0,
    }));
    serveCatalog(typeTarget, type.type, [restart, inspect, ...alternatives, rebuild]);
    serveCatalog(pluginTarget, '', [
      ...alternatives.map((descriptor): ActionDescriptor => ({
        ...clearCache,
        id: descriptor.id,
        label: descriptor.label,
      })),
      clearCache,
    ]);
    const store = createActionStore(GetActions);
    store.retain(typeTarget);
    store.retain(pluginTarget);
    try {
      await vi.waitFor(() => {
        expect(store.instanceDescriptors(typeTarget)).toHaveLength(30);
        expect(store.items(pluginTarget)).toHaveLength(29);
      });
      expect(actionCalls()).toEqual([
        [`${native.service}ListPinned`, pluginID, route, type.type],
        [`${native.service}ListPinned`, pluginID, pluginRoute, ''],
      ]);
      const calls = wailsCallCounts();
      const foreground = [...store.items(instance), ...store.items(typeTarget)];
      const receipts = new WeakMap(foreground.map((item, index) => [item, index + 1] as const));
      const bindings = foreground
        .slice(0, 12)
        .map((item, index) => ({
          ...actionChordKey(item),
          chord: `Alt+Shift+${String.fromCharCode(65 + index)}`,
          revision: `accepted-${String(index)}`,
        }));
      const proposal = problemProposal(firing);
      if (proposal === undefined) {
        throw new Error('The alert offers no fix for the observed widget.');
      }

      // Measure the projection, not fixture construction or assertions. None has a new time budget.
      measure(
        'warm-palette-projection',
        () => projectPalette(foreground, commands, receipts),
        (rows) => {
          expect(rows).toHaveLength(31);
          expect(rows[0]).toMatchObject({ title: restart.label, context: 'Focused resource' });
          expect(rows.at(-1)).toMatchObject({ title: rebuild.label, context: 'Resource type' });
        },
      );
      measure(
        'warm-bulk-projection',
        () => {
          const rows = [];
          for (const descriptor of store.instanceDescriptors(typeTarget)) {
            const command = projectBulk(descriptor);
            if (command !== undefined) {
              rows.push(command);
            }
          }

          return rows;
        },
        (rows) => {
          expect(rows).toHaveLength(15);
          expect(rows[0]).toMatchObject({ label: restart.label, limit: { max: 50 } });
          expect(rows.at(-1)?.label).toBe('Maintain widget 26');
        },
      );
      measure(
        'warm-problems-projection',
        () => projectProblemFixes(proposal, store.items(proposal.target)),
        (rows) => {
          expect(rows.map((row) => row.descriptor.label)).toEqual([restart.label]);
          expect(rows[0].ref.target.reference).toEqual(instance.reference);
        },
      );
      measure(
        'warm-retry-projection',
        () => projectOperationRetry(foreground, failed),
        (match) => {
          expect(match?.ref).toEqual({ action: rebuild.id, target: typeTarget });
        },
      );
      measure(
        'warm-chords-projection',
        () => projectChords(foreground, bindings, 'other'),
        (projected) => {
          expect(projected).toHaveLength(12);
          expect(projected[0]).toMatchObject({
            item: { descriptor: { label: restart.label } },
            chord: 'Alt+Shift+A',
          });
          expect(projected.at(-1)).toMatchObject({
            item: { descriptor: { label: 'Maintain widget 9' } },
            chord: 'Alt+Shift+L',
          });
        },
      );
      measure(
        'warm-extension-projection',
        () => projectExtensionAction(store.items(pluginTarget), pluginID, clearCache.id),
        (match) => {
          expect(match?.ref).toEqual({ action: clearCache.id, target: pluginTarget });
        },
      );
      expect(wailsCallCounts()).toEqual(calls);
    } finally {
      store.dispose();
    }
  },
);

async function openWindow() {
  const rows: Widget[] = [
    { key: 'relay', name: 'Relay' },
    { key: 'switch', name: 'Switch' },
  ];
  serveCatalog(typeTarget, type.type, [restart, inspect, rebuild]);
  const recordOf = vi.fn((row: Widget): HostRecord => ({
    key: row.key,
    addressKey: row.key,
    targetId: 'collection',
    route,
    record: {
      reference: reference(row.key),
      sourceRevision: '1',
      representation: { id: 'summary', revision: '1' },
      coverage: { kind: 'complete', paths: [] },
      body: {},
    },
  }));
  const dataReads = vi.fn(answering(rows));
  const cell = vi.fn((row: Widget) => row.name);
  const widgets = widgetPage('Widgets', function useWidgets(context) {
    return { ...dataReads(context), typeTarget: type, record: recordOf };
  });
  const contribution = acme({
    pages: {
      ...acme().pages,
      widgets: {
        ...widgets,
        definition: {
          ...widgets.definition,
          columns: [
            { id: 'name', header: 'Name', fit: 'flex', width: 160, text: (row) => row.name, cell },
          ],
        },
      },
    },
  });
  const plugins = pluginSource([
    {
      id: pluginID,
      name: 'Acme',
      phase: 'ready',
      generation: 'fixture',
      contribution: admitOrThrow({ contributionV1: contribution }),
    },
  ]);
  const states = vi.fn<ConnectionsApi['states']>(async () => ({
    acme: [{ connection: { id: route.connection, name: 'North' }, readiness: 'CONNECTED' }],
  }));
  const start = vi.fn<ConnectionsApi['start']>(async () => ({ status: 'CONNECTED' }));
  const connections: ConnectionsApi = {
    ...unusedVerbs,
    states,
    start,
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const activity = createActivityFeed({
    cancel: async () => undefined,
    markRead: async () => undefined,
    clear: async () => undefined,
    restore: async () => undefined,
  });
  // The host's row of the firing alert: its fix is what the window offers for it.
  const problems = fakeProblemsService();
  problems.holds([
    {
      id: 'relay-alert',
      source: 'alerts',
      key: `alert:${firing.id}`,
      severity: 'warning',
      label: firing.presentation.title,
      title: firing.presentation.title,
      state: 'open',
      targetName: 'North',
      firstSeen: '',
      lastSeen: '',
      count: 1,
      subject: { kind: 'connection', plugin: pluginID, connection: route.connection },
    },
  ]);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1117);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(600);
  render(
    <MenuHost>
      <PluginHost
        plugins={plugins}
        inventory="ready"
        problemsService={problems.api}
        link={{ plugin: pluginID, page: 'widgets', connection: route.connection, params: {} }}
        connections={connections}
        panel={createPanelStore()}
        activity={activity.feed}
        onRetry={() => undefined}
        onRetryInventory={() => undefined}
      />
    </MenuHost>,
  );
  const selectAll = await screen.findByRole('checkbox', { name: 'Select all loaded rows' });
  await act(async () => undefined);
  const typeLoads = actionCalls().filter(
    ([method, , , kind]) => method === `${native.service}ListPinned` && kind === type.type,
  );
  expect(typeLoads).toEqual([[`${native.service}ListPinned`, pluginID, route, type.type]]);
  expect(cell).toHaveBeenCalled();
  return {
    selectAll,
    recordOf,
    listWork: () => ({ reads: dataReads.mock.calls.length, cells: cell.mock.calls.length }),
    traffic: () => ({
      ...wailsCallCounts(),
      connectionReads: states.mock.calls.length,
      connectionStarts: start.mock.calls.length,
    }),
    report(current: number) {
      const progress = task('synchronizing', {
        title: 'Synchronizing widgets',
        progress: units(String(current), '3', 'widgets'),
      });
      act(() => {
        activity.push([firing, failed, progress]);
      });
    },
  };
}

it('keeps selected bulk controls, a firing alert fix and Retry warm during visible task progress', async () => {
  // A keymap host that answers: with none, the failed read of the settings is asked again on a timer, which a slow run counts as traffic of the progress.
  const keymap = await memoryBindings();
  provideKeymapBindings(window, keymap.bindings);
  const workspace = await openWindow();
  const started = workspace.traffic();
  const keymapReads = keymap.host.reads();
  fireEvent.click(workspace.selectAll);
  expect(workspace.selectAll).toBeChecked();
  const bulk = screen.getByRole('button', { name: restart.label });
  expect(bulk).toBeEnabled();
  expect(screen.queryByRole('button', { name: inspect.label })).toBeNull();
  // Selecting reads each pinned row's record once, for the identity the row is selected by.
  expect(workspace.recordOf).toHaveBeenCalledTimes(2);

  workspace.report(0);
  expect(workspace.traffic()).toEqual(started);
  // The panel asks the host for the shells as it opens, once, and that is all that it asks.
  fireEvent.click(panelSwitch());
  const calls = workspace.traffic();
  expect(calls).toEqual({ ...started, byID: started.byID + 1 });
  // A tool's body is lazy: opened inside `act`, it is there when `act` returns. Outside, React holds the reveal for 300 ms and a query of the whole window is asked again and again meanwhile.
  await act(async () => {
    fireEvent.click(screen.getByRole('tab', { name: /^Problems/ }));
  });
  const problemPanel = screen.getByRole('region', { name: 'Problems' });
  const fix = await within(problemPanel).findByRole('button', { name: restart.label });
  expect(fix).toBeEnabled();
  expect(fix).not.toHaveAttribute('aria-disabled', 'true');
  const beforeProblemProgress = workspace.listWork();
  workspace.report(1);
  expect(within(problemPanel).getByRole('button', { name: restart.label })).toBe(fix);
  expect(workspace.listWork()).toEqual(beforeProblemProgress);

  await act(async () => {
    fireEvent.click(screen.getByRole('tab', { name: /^Activity/ }));
  });
  const retry = screen.getByRole('button', { name: `Retry ${rebuild.label}` });
  expect(retry).toBeEnabled();
  expect(retry).not.toHaveAttribute('aria-disabled', 'true');
  const progress = screen.getByRole('progressbar', { name: 'Synchronizing widgets' });
  expect(progress).toHaveAttribute('aria-valuetext', '1 of 3 widgets');
  const beforeOperationProgress = workspace.listWork();
  for (const current of [2, 3]) {
    workspace.report(current);
    expect(progress).toHaveAttribute('aria-valuetext', `${current} of 3 widgets`);
    expect(screen.getByRole('button', { name: `Retry ${rebuild.label}` })).toBe(retry);
  }

  await act(async () => undefined);

  expect(workspace.listWork()).toEqual(beforeOperationProgress);
  expect(screen.getByRole('button', { name: restart.label })).toBe(bulk);
  expect(workspace.selectAll).toBeChecked();
  // Task progress reads no record again.
  expect(workspace.recordOf).toHaveBeenCalledTimes(2);
  expect(workspace.traffic()).toEqual(calls);
  expect(keymap.host.reads()).toBe(keymapReads);
});

it('filters warm palette actions without rendering the list or dispatching the binding from its search box', async () => {
  const accepted = await memoryBindings({
    host: memoryHost(
      customDocument({
        kind: 'action',
        pluginID,
        action: rebuild.id,
        scope: 'type',
        resourceType: type.type,
        chord: 'Alt+Shift+F8',
        revision: 'accepted',
      }),
    ),
  });
  provideKeymapBindings(window, accepted.bindings);
  const workspace = await openWindow();
  const calls = workspace.traffic();
  const rendered = workspace.listWork();
  fireEvent.click(screen.getByRole('button', { name: /^Search$/ }));
  const palette = screen.getByRole('dialog', { name: 'Search' });
  fireEvent.click(within(palette).getByRole('tab', { name: 'Commands' }));
  const query = within(palette).getByRole('combobox', { name: 'Search in Acme › North' });
  fireEvent.change(query, { target: { value: rebuild.label } });
  const options = within(palette);
  const title = /^Action: Rebuild widget index,/;
  expect(options.getByRole('option', { name: title })).toHaveTextContent('F8');
  query.focus();
  fireEvent.keyDown(query, { code: 'F8', key: 'F8', altKey: true, shiftKey: true });
  fireEvent.change(query, { target: { value: 'no matching widget command' } });
  expect(options.queryByRole('option', { name: title })).toBeNull();
  fireEvent.change(query, { target: { value: rebuild.label } });
  expect(options.getByRole('option', { name: title })).toBeVisible();
  await act(async () => undefined);
  expect(workspace.listWork()).toEqual(rendered);
  expect(workspace.traffic()).toEqual(calls);
});
