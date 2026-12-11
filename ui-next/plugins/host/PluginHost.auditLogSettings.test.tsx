import { MenuHost } from '@omniviewdev/kit';
import type * as runtime from '@omniviewdev/runtime';
import type { ResourceReference, ResourceType } from '@omniviewdev/runtime/ui/v1';
import type * as ui from '@omniviewdev/runtime/ui/v1';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import type { CustomPageV1, DetailPageV1 } from '../contract/v1';
import { acme } from '../testing';
import type { AuditLogConfiguration, AuditLogState } from './auditLogConfiguration';
import type { ConnectionsApi } from './connections/api';
import { pluginSource, unusedVerbs } from './homeTesting';
import { PluginHost } from './PluginHost';
import { ResourceEvidenceContext, type EvidenceWindow } from './resourceEvidence';
import type { HostRoute } from './route';

const native = vi.hoisted(() => ({ types: [] as readonly ResourceType[], scopes: vi.fn<(dimension: string) => readonly string[]>() }));
vi.mock('@omniviewdev/runtime/ui/v1', async (original) => ({
  ...await original<typeof ui>(),
  useConnectionReadiness: () => ({ phase: 'connected' }),
  useResourceTypes: ({ enabled }: { enabled?: boolean }) => ({ resourceTypes: { data: enabled ? native.types : undefined, isError: false } }),
}));
vi.mock('@omniviewdev/runtime', async (original) => ({
  ...await original<typeof runtime>(),
  useScopeValues: ({ dimension, enabled }: { dimension: string; enabled: boolean }) => ({ values: { data: enabled ? native.scopes(dimension) : undefined, isError: false, isPending: false } }),
}));

const dimension = { name: 'bay', allowEmpty: false };
const catalog: readonly ResourceType[] = [
  { type: 'widget', displayName: 'Widget', identityDimensions: [dimension], queryDimensions: [dimension], representations: [], capabilities: [{ operation: 'get', scope: [{ dimension: 'bay', match: 'oneOf', values: ['two'] }] }] },
  { type: 'rack', displayName: 'Rack', identityDimensions: [], queryDimensions: [], representations: [], capabilities: [{ operation: 'enumerate', scope: [] }] },
  { type: 'restricted', displayName: 'Restricted', identityDimensions: [], queryDimensions: [dimension], representations: [], capabilities: [{ operation: 'get', scope: [{ dimension: 'bay', match: 'oneOf', values: ['two'] }] }] },
  { type: 'admin', displayName: 'Admin', identityDimensions: [], queryDimensions: [], representations: [], capabilities: [{ operation: 'action', scope: [] }] },
];
const off: AuditLogState = { state: 'off', sources: [{ id: 'audit', label: 'Workshop audit logs', connectors: [{ id: 'events', label: 'Log file', kind: 'file' }, { id: 'api', label: 'API reader', kind: 'reader' }] }] };
const reference: ResourceReference = { address: { provider: 'acme', authority: 'verified-workshop', type: 'widget', scope: [{ dimension: 'bay', value: 'two' }], id: 'wheel' }, incarnation: 'first' };
const detailRoute: HostRoute = { plugin: 'acme', page: 'widget', connection: 'north', params: { name: 'wheel' } };
const settingsRoute = (id: string): HostRoute => ({ plugin: 'acme', page: 'connection-settings', connection: undefined, params: { id } });
const settings: CustomPageV1 = { kind: 'custom', scope: 'plugin', title: 'Connection settings', icon: 'settings', subject: 'id', Body: ({ context }) => <>{context.settings?.auditLogs}</> };
const detail: DetailPageV1 = {
  kind: 'detail', definition: { kind: 'Widget', tile: { icon: 'box' }, identity: { name: 'name' }, tabs: [{ id: 'overview', label: 'Overview' }] },
  usePage: () => ({ resourceReference: reference, source: { state: { kind: 'ready' }, refreshing: false, refresh: async () => undefined, view: { tabs: { overview: { kind: 'overview', sections: [] } } } } }),
};
const connections: ConnectionsApi = {
  ...unusedVerbs,
  states: async () => ({ acme: [
    { connection: { id: 'north', name: 'North workshop' }, readiness: 'CONNECTED' },
    { connection: { id: 'south', name: 'South workshop' }, readiness: 'CONNECTED' },
  ] }),
  start: async () => ({ status: 'CONNECTED' }), onStatus: () => () => undefined, onSync: () => () => undefined,
};
const noShells: readonly never[] = [];

function mount(route: HostRoute, saved: Record<string, AuditLogState> = {}) {
  const configured = new Map(Object.entries(saved));
  const listeners = new Set<() => void>();
  const state = vi.fn<AuditLogConfiguration['state']>(async (_plugin, connection) => configured.get(connection) ?? off);
  const connect = vi.fn<AuditLogConfiguration['connect']>(async request => {
    const result = { ...off, state: 'connected', revision: 'r1', activeSourceID: request.sourceID, activeLabel: 'Workshop audit logs', activeTypes: [request.resourceType], activeScopes: request.scope === '' ? [] : [request.scope] };
    configured.set(request.connectionID, result);
    return result;
  });
  const disconnect = vi.fn<AuditLogConfiguration['disconnect']>(async (_plugin, connection) => {
    configured.delete(connection);
    return off;
  });
  const read = vi.fn<EvidenceWindow['read']>();
  const client: EvidenceWindow = { auditLogs: {
    state, connect, disconnect,
    follow: (_plugin, listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener); 
      };
    },
  }, read, close: vi.fn(), watch: () => () => undefined };
  const contribution = acme({ pages: { ...acme().pages, 'connection-settings': settings, widget: detail } });
  const plugins = pluginSource([{ phase: 'ready', id: 'acme', name: 'Acme', contribution, generation: 'workshop' }]);
  const query = new QueryClient();
  const draw = (link: HostRoute) => (
    <QueryClientProvider client={query}><MenuHost><ResourceEvidenceContext.Provider value={client}>
      <PluginHost plugins={plugins} inventory="ready" link={link} connections={connections} onRetry={vi.fn()} onRetryInventory={vi.fn()}
        terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }} />
    </ResourceEvidenceContext.Provider></MenuHost></QueryClientProvider>
  );
  const view = render(draw(route));
  return {
    connect, disconnect, read, user: userEvent.setup(),
    open: (next: HostRoute) => {
      view.rerender(draw(next)); 
    },
    changed: (connection: string, update: AuditLogState) => {
      configured.set(connection, update);
      act(() => {
        for (const listener of listeners) {
          listener();
        } 
      });
    },
  };
}

const launch = async () => screen.findByRole('button', { name: 'Connect…' });
const sheet = () => within(screen.getByRole('dialog', { name: 'Connect audit logs' }));
const choose = () => sheet().getByRole('button', { name: 'Choose file & connect…' });

beforeEach(() => {
  installDialog();
  installPopover();
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
  native.types = catalog;
  native.scopes.mockReturnValue(['one', 'two', '']);
});
afterEach(() => {
  teardown();
  vi.restoreAllMocks();
  native.scopes.mockReset();
});

it('connects and disconnects only on request, using selectable catalog scope for the settings connection', async () => {
  const { user, connect, disconnect, read } = mount(settingsRoute('north'));
  expect(await screen.findByText('Off')).toBeVisible();
  await user.click(await launch());
  expect(sheet().queryByRole('textbox')).not.toBeInTheDocument();
  expect(choose()).toHaveAttribute('aria-disabled', 'true');
  await user.click(sheet().getByRole('button', { name: /^Log file/ }));
  const type = sheet().getByRole('combobox', { name: 'Resource type' });
  expect(within(type).queryByRole('option', { name: 'Admin' })).not.toBeInTheDocument();
  expect(within(type).queryByRole('option', { name: 'Restricted' })).not.toBeInTheDocument();
  await user.selectOptions(type, within(type).getByRole('option', { name: 'Widget' }));
  const scope = sheet().getByRole('combobox', { name: 'Bay' });
  expect(within(scope).queryByRole('option', { name: 'one' })).not.toBeInTheDocument();
  expect(choose()).toHaveAttribute('aria-disabled', 'true');
  await user.selectOptions(scope, within(scope).getByRole('option', { name: 'two' }));
  expect(connect).not.toHaveBeenCalled();
  await user.click(choose());
  const manage = await screen.findByRole('button', { name: 'Manage…' });
  expect(screen.getByText('Widget · two')).toBeVisible();
  expect(connect.mock.calls.map(([request]) => request)).toEqual([{ pluginID: 'acme', connectionID: 'north', sourceID: 'audit', connectorID: 'events', expectedRevision: '', resourceType: 'widget', scope: 'two' }]);
  expect(read).not.toHaveBeenCalled();
  await user.click(manage);
  const management = within(screen.getByRole('dialog', { name: 'Manage audit logs' }));
  await user.click(management.getByRole('button', { name: 'Disconnect' }));
  expect(await launch()).toBeVisible();
  expect(disconnect.mock.calls.map(call => call.slice(0, 4))).toEqual([['acme', 'north', 'audit', 'r1']]);
});

it('prefills only the observed detail scope without listing other values or starting a read', async () => {
  const { user, connect, read } = mount(detailRoute);
  await user.click(await screen.findByRole('tab', { name: 'Evidence' }));
  const setup = await launch();
  setup.focus();
  await user.keyboard('{Enter}');
  expect(sheet().getByText('Widget')).toBeVisible();
  expect(sheet().getByText('two')).toBeVisible();
  expect(sheet().queryByRole('combobox')).not.toBeInTheDocument();
  await user.click(sheet().getByRole('button', { name: /^API reader/ }));
  connect.mockResolvedValueOnce({ state: 'desktopRequired' });
  await user.click(choose());
  expect(await sheet().findByRole('alert')).toHaveTextContent('Choose a file in the desktop app');
  await user.click(choose());
  expect(await screen.findByRole('button', { name: 'Manage…' })).toBeVisible();
  expect(connect.mock.calls.map(([request]) => request)).toEqual(Array.from({ length: 2 }, () => ({ pluginID: 'acme', connectionID: 'north', sourceID: 'audit', connectorID: 'api', expectedRevision: '', resourceType: 'widget', scope: 'two', reference })));
  expect(native.scopes).not.toHaveBeenCalled();
  expect(read).not.toHaveBeenCalled();
});

it('does not carry a pending chooser or a previous scope across connection settings routes', async () => {
  const { user, connect, open } = mount(settingsRoute('north'), { north: { ...off, revision: 'disabled-3' } });
  const result = Promise.withResolvers<AuditLogState>();
  connect.mockReturnValueOnce(result.promise);
  await user.click(await launch());
  await user.click(sheet().getByRole('button', { name: /^Log file/ }));
  const type = sheet().getByRole('combobox', { name: 'Resource type' });
  await user.selectOptions(type, within(type).getByRole('option', { name: 'Rack' }));
  expect(sheet().getByText('Connection-wide for this type only')).toBeVisible();
  await user.click(choose());
  expect(connect.mock.calls[0][0]).toMatchObject({ connectionID: 'north', expectedRevision: 'disabled-3', resourceType: 'rack', scope: '' });
  open(settingsRoute('south'));
  expect(await launch()).toBeVisible();
  expect(connect.mock.calls[0][1].aborted).toBe(true);
  await act(async () => {
    result.resolve({ ...off, state: 'connected', activeLabel: 'North audit logs' }); 
  });
  expect(screen.queryByText('North audit logs')).not.toBeInTheDocument();
  await user.click(await launch());
  expect(sheet().getByRole('combobox', { name: 'Resource type' })).toHaveValue('');
  expect(choose()).toHaveAttribute('aria-disabled', 'true');
});

it.each(['unavailable', 'changed', 'saved'])('can disconnect a saved source when its status is %s', async state => {
  const { user, disconnect, connect } = mount(settingsRoute('north'), { north: { ...off, state, activeSourceID: 'audit', revision: 'saved-revision' } });
  expect(await screen.findByText(state === 'saved' ? 'Saved · inactive' : 'Setup needs attention')).toBeVisible();
  await user.click(screen.getByRole('button', { name: 'Manage…' }));
  await user.click(within(screen.getByRole('dialog', { name: 'Manage audit logs' })).getByRole('button', { name: 'Disconnect' }));
  expect(await launch()).toBeVisible();
  expect(disconnect.mock.calls.map(call => call.slice(0, 4))).toEqual([['acme', 'north', 'audit', 'saved-revision']]);
  expect(connect).not.toHaveBeenCalled();
});

it('does not turn a stale management sheet into permission to disconnect the replacement source', async () => {
  const active = { ...off, state: 'connected', activeSourceID: 'audit', activeLabel: 'Original source', revision: 'original' };
  const { user, disconnect, changed } = mount(settingsRoute('north'), { north: active });
  await user.click(await screen.findByRole('button', { name: 'Manage…' }));
  const management = within(screen.getByRole('dialog', { name: 'Manage audit logs' }));
  changed('north', { ...active, activeLabel: 'Replacement source', revision: 'replacement' });
  expect(await management.findByRole('status')).toHaveTextContent('Audit log settings changed. Reopen setup.');
  await user.click(management.getByRole('button', { name: 'Disconnect' }));
  expect(disconnect).not.toHaveBeenCalled();
  await user.click(management.getByRole('button', { name: 'Cancel' }));
  await user.click(screen.getByRole('button', { name: 'Manage…' }));
  await user.click(within(screen.getByRole('dialog', { name: 'Manage audit logs' })).getByRole('button', { name: 'Disconnect' }));
  expect(await launch()).toBeVisible();
  expect(disconnect.mock.calls.map(call => call.slice(0, 4))).toEqual([['acme', 'north', 'audit', 'replacement']]);
});
