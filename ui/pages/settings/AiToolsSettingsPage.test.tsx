import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { ConfirmationModalContext } from '@omniviewdev/runtime';
import type * as WailsRuntime from '@wailsio/runtime';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as Runtime from '@omniviewdev/runtime';
import { SettingsFormRegistration, type SettingsNavigationForm } from '@/hooks/settings/useSettingsForm';

vi.mock('@omniviewdev/runtime', async importOriginal => ({
  ...await importOriginal<typeof Runtime>(),
  useNotifications: () => ({ notify: vi.fn() }),
}));
const mocks = vi.hoisted(() => ({
  getStatus: vi.fn(),
  getConfig: vi.fn(),
  listTools: vi.fn(),
  listPresets: vi.fn(),
  listConnectionPolicies: vi.fn(),
  setToolOverride: vi.fn(),
  setConnectionAccess: vi.fn(),
  removeConnectionRule: vi.fn(),
  applyPreset: vi.fn(),
  setEnabled: vi.fn(),
  setGraphReads: vi.fn(),
  confirmShow: vi.fn(),
  setPort: vi.fn(),
  saveUserPreset: vi.fn(),
  copyClientSetup: vi.fn(),
  clearQuarantine: vi.fn(),
  writeText: vi.fn(),
  listeners: new Map<string, (event: { data: unknown }) => void>(),
}));

vi.mock('@/hooks/mcp/hostRelayClient', () => ({
  McpRelayClient: {
    GetStatus: mocks.getStatus,
    GetConfig: mocks.getConfig,
    ListTools: mocks.listTools,
    ListPresets: mocks.listPresets,
    ListConnectionPolicies: mocks.listConnectionPolicies,
    SetToolOverride: mocks.setToolOverride,
    SetConnectionAccess: mocks.setConnectionAccess,
    RemoveConnectionRule: mocks.removeConnectionRule,
    ApplyPreset: mocks.applyPreset,
    SetEnabled: mocks.setEnabled,
    SetGraphReads: mocks.setGraphReads,
    SetPort: mocks.setPort,
    RotateToken: vi.fn(),
    ClearQuarantine: mocks.clearQuarantine,
    SetBlockConnectionsByDefault: vi.fn(),
    SetPluginEnabled: vi.fn(),
    SaveUserPreset: mocks.saveUserPreset,
    DeleteUserPreset: vi.fn(),
    CopyClientSetup: mocks.copyClientSetup,
  },
}));

vi.mock('@wailsio/runtime', async (importOriginal) => {
  const original = await importOriginal<typeof WailsRuntime>();
  return {
    ...original,
    Events: { ...original.Events, On: (name: string, handler: (event: { data: unknown }) => void) => {
      mocks.listeners.set(name, handler);
      return () => mocks.listeners.delete(name);
    } },
  };
});

import AiToolsSettingsPage from './AiToolsSettingsPage';

const tool = (overrides: Record<string, unknown>) => ({
  mcpName: 'kubernetes_list_namespaces',
  pluginID: 'kubernetes',
  pluginName: 'Kubernetes',
  name: 'list_namespaces',
  title: '',
  description: 'List namespaces',
  scope: 'connection',
  status: 'ok',
  ready: true,
  listed: true,
  connectionID: 'prod',
  builtIn: false,
  readOnly: true,
  destructive: false,
  enabled: true,
  enabledSource: 'preset',
  confirm: false,
  confirmSource: 'default',
  overrideEnabled: null,
  overrideConfirm: null,
  ...overrides,
});

const connections = [
  {
    pluginID: 'kubernetes',
    pluginName: 'Kubernetes',
    ownerID: '',
    ownerName: '',
    connectionID: 'prod',
    connectionName: 'Production',
    access: '',
    effectiveAccess: true,
    preset: '',
    effectivePreset: 'read-only',
    inheritedFrom: [],
    inheritedReason: '',
    inheritedBlockedBy: [],
    inheritedUnmatched: [],
    blockAlsoBlocks: [],
    blockSavedFor: [],
    noneSavedFor: [],
    blockedFrom: '',
    noneFrom: '',
    reasonsTold: true,
    blockedFromClaimed: false,
    noneFromClaimed: false,
    gone: false,
  },
  {
    pluginID: 'gadgets',
    pluginName: 'Gadgets',
    ownerID: 'kubernetes',
    ownerName: 'Kubernetes',
    connectionID: 'prod',
    connectionName: 'Production',
    access: '',
    effectiveAccess: false,
    preset: '',
    effectivePreset: 'read-only',
    inheritedFrom: [],
    inheritedReason: '',
    inheritedBlockedBy: [],
    inheritedUnmatched: [],
    blockAlsoBlocks: [],
    blockSavedFor: [],
    noneSavedFor: [],
    blockedFrom: '',
    noneFrom: '',
    gone: false,
  },
];

function renderPage(registerForm: (form: SettingsNavigationForm | null) => void = () => undefined) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <ConfirmationModalContext.Provider value={{ show: mocks.confirmShow }}>
        <SettingsFormRegistration.Provider value={registerForm}>
          <AiToolsSettingsPage />
        </SettingsFormRegistration.Provider>
      </ConfirmationModalContext.Provider>
    </QueryClientProvider>,
  );
}

const unknownRefusalsLine =
  'Tool choices saved before this version of Omniview are not applied: it cannot read its list of plugin ids that are no longer allowed.';

describe('AiToolsSettingsPage', () => {
  beforeEach(() => {
    mocks.listeners.clear();
    mocks.getStatus.mockReset().mockResolvedValue({ enabled: true, running: true, endpoint: 'http://127.0.0.1:9590/mcp', error: '' });
    mocks.getConfig.mockReset().mockResolvedValue({
      enabled: true,
      port: 9590,
      endpoint: 'http://127.0.0.1:9590/mcp',
      blockConnectionsByDefault: false,
      graphReads: false,
      globalPreset: 'read-only',
      userPresets: [],
      quarantined: [],
      refusedIdsUnknown: false,
    });
    mocks.clearQuarantine.mockReset().mockResolvedValue(undefined);
    mocks.listTools.mockReset().mockResolvedValue([
      tool({}),
      tool({ mcpName: 'kubernetes_delete_resource', name: 'delete_resource', description: 'Delete', readOnly: false, destructive: true, enabled: false, confirm: true, confirmSource: 'required' }),
      tool({ mcpName: 'alpha_ping', pluginID: 'alpha', pluginName: 'Alpha', name: 'ping', scope: 'plugin', description: 'Ping', enabled: false }),
    ]);
    mocks.listPresets.mockReset().mockResolvedValue([
      { name: 'all', builtIn: true, toolCount: 3 },
      { name: 'read-only', builtIn: true, toolCount: 1 },
      { name: 'none', builtIn: true, toolCount: 0 },
    ]);
    mocks.listConnectionPolicies.mockReset().mockResolvedValue(connections);
    mocks.setToolOverride.mockReset().mockResolvedValue(undefined);
    mocks.setConnectionAccess.mockReset().mockResolvedValue(undefined);
    mocks.removeConnectionRule.mockReset().mockResolvedValue(undefined);
    mocks.applyPreset.mockReset().mockResolvedValue(undefined);
    mocks.setEnabled.mockReset().mockResolvedValue(undefined);
    mocks.setGraphReads.mockReset().mockResolvedValue(undefined);
    mocks.setPort.mockReset().mockResolvedValue(undefined);
    mocks.saveUserPreset.mockReset().mockResolvedValue(undefined);
    mocks.copyClientSetup.mockReset().mockResolvedValue(undefined);
    mocks.confirmShow.mockReset();
    mocks.writeText.mockReset().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: mocks.writeText }, configurable: true });
  });

  afterEach(cleanup);

  it('lists the five catalog tools as rows that nobody can switch', async () => {
    renderPage();
    const group = await screen.findByRole('group', { name: 'Omniview catalog' });
    const switches = within(group).getAllByRole('switch');
    expect(switches.map((row) => row.getAttribute('aria-label')?.split(' ')[0])).toEqual([
      'omniview_tools_search', 'omniview_tools_describe', 'omniview_tools_call_read', 'omniview_tools_call', 'omniview_connections',
    ]);
    for (const row of switches) {
      expect(row).toHaveAttribute('aria-disabled', 'true');
      fireEvent.click(row);
    }

    expect(mocks.setToolOverride).not.toHaveBeenCalled();
  });

  it('filters tools by readable title, plugin, and connection without changing policy', async () => {
    const hashedName = `resource_${'a'.repeat(64)}`;
    mocks.listTools.mockResolvedValue([
      tool({ mcpName: hashedName, title: 'Pods get', description: 'Get a pod', connectionID: 'production' }),
      tool({ mcpName: 'alpha_ping', pluginID: 'alpha', pluginName: 'Alpha', name: 'ping' }),
    ]);
    renderPage();
    await screen.findByText('Pods get');
    const search = screen.getByRole('searchbox', { name: 'Search tools' });
    expect(screen.getByText(`MCP name: ${hashedName}`)).toBeInTheDocument();
    fireEvent.change(search, { target: { value: 'PODS GET' } });
    expect(screen.getByText('Pods get')).toBeInTheDocument();
    expect(screen.queryByText('alpha_ping')).not.toBeInTheDocument();
    fireEvent.change(search, { target: { value: 'production' } });
    expect(screen.getByText('Pods get')).toBeInTheDocument();
    fireEvent.change(search, { target: { value: 'alpha' } });
    expect(screen.getByText('alpha_ping')).toBeInTheDocument();
    expect(screen.queryByText('Pods get')).not.toBeInTheDocument();
    fireEvent.change(search, { target: { value: 'no match' } });
    expect(screen.getByText('No tools match your search.')).toBeInTheDocument();
    fireEvent.change(search, { target: { value: '' } });
    expect(screen.getByText('Pods get')).toBeInTheDocument();
    expect(screen.getByText('alpha_ping')).toBeInTheDocument();
    expect(mocks.setToolOverride).not.toHaveBeenCalled();
  });

  it('says nothing of saved tool choices when none are quarantined', async () => {
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });
    expect(screen.queryByText(/no longer allowed/)).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Remove' })).not.toBeInTheDocument();
  });

  it('counts the quarantined saved tool choices as inert text and removes them on request', async () => {
    const quarantined = [
      { kind: 'override', tool: 'acme_widgets_list', preset: '', sentence: '<img src=x onerror=alert(1)>' },
      { kind: 'preset-tool', tool: 'acme_widgets_list', preset: 'read-only', sentence: 'Saved for a plugin that can no longer be loaded.' },
    ];
    mocks.getConfig.mockResolvedValue({ ...(await mocks.getConfig()), quarantined });
    mocks.clearQuarantine.mockImplementation(async () => {
      mocks.getConfig.mockResolvedValue({ ...(await mocks.getConfig()), quarantined: [] });
    });
    const { container } = renderPage();

    expect(await screen.findByText('2 saved tool choices belong to a plugin id that is no longer allowed and are not applied.')).toBeVisible();
    expect(container.querySelector('img')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }));

    await waitFor(() => {
      expect(mocks.clearQuarantine).toHaveBeenCalledTimes(1);
    });
    await waitFor(() => {
      expect(screen.queryByText(/no longer allowed/)).not.toBeInTheDocument();
    });
    expect(mocks.setToolOverride).not.toHaveBeenCalled();
    expect(mocks.applyPreset).not.toHaveBeenCalled();
  });

  it('says that older saved tool choices are not applied while the list of refused plugin ids cannot be read', async () => {
    mocks.getConfig.mockResolvedValue({ ...(await mocks.getConfig()), refusedIdsUnknown: true });
    renderPage();
    expect(await screen.findByText(unknownRefusalsLine)).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Remove' })).not.toBeInTheDocument();
  });

  it('says nothing of the list of refused plugin ids while it can be read', async () => {
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });
    expect(screen.queryByText(unknownRefusalsLine)).not.toBeInTheDocument();
  });

  it('words a single quarantined saved tool choice in the singular', async () => {
    mocks.getConfig.mockResolvedValue({ ...(await mocks.getConfig()), quarantined: [{ kind: 'override', tool: 'acme_widgets_list', preset: '', sentence: '' }] });
    renderPage();
    expect(await screen.findByText('1 saved tool choice belongs to a plugin id that is no longer allowed and is not applied.')).toBeVisible();
  });

  it('saves drafts from the footer and discards later edits without writing them', async () => {
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });
    fireEvent.change(screen.getByRole('spinbutton', { name: 'Port' }), { target: { value: '9690' } });
    fireEvent.change(screen.getByRole('textbox', { name: 'Save current selection as preset' }), { target: { value: 'Local' } });
    mocks.setPort.mockImplementation(async (port: number) => {
      mocks.getConfig.mockResolvedValue({ ...(await mocks.getConfig()), port });
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Save Changes' })).not.toBeInTheDocument());
    expect(mocks.setPort).toHaveBeenCalledWith(9690);
    expect(mocks.saveUserPreset).toHaveBeenCalledWith('Local');
    expect(screen.getByRole('spinbutton', { name: 'Port' })).toHaveValue(9690);
    fireEvent.change(screen.getByRole('spinbutton', { name: 'Port' }), { target: { value: '9790' } });
    fireEvent.change(screen.getByRole('textbox', { name: 'Save current selection as preset' }), { target: { value: 'Discard me' } });
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(screen.getByRole('spinbutton', { name: 'Port' })).toHaveValue(9690);
    expect(screen.getByRole('textbox', { name: 'Save current selection as preset' })).toHaveValue('');
    expect(mocks.setPort).toHaveBeenCalledTimes(1);
    expect(mocks.saveUserPreset).toHaveBeenCalledTimes(1);
  });

  it('keeps only the failed preset draft guarded after a durable port save', async () => {
    let form: SettingsNavigationForm | null = null;
    renderPage(value => {
      form = value; 
    });
    await screen.findByRole('group', { name: 'Kubernetes' });
    mocks.setPort.mockImplementation(async (port: number) => {
      mocks.getConfig.mockResolvedValue({ ...(await mocks.getConfig()), port });
    });
    mocks.saveUserPreset.mockRejectedValueOnce(new Error('disk full'));
    fireEvent.change(screen.getByRole('spinbutton', { name: 'Port' }), { target: { value: '9690' } });
    fireEvent.change(screen.getByRole('textbox', { name: 'Save current selection as preset' }), { target: { value: 'Keep me' } });
    let saved: boolean | undefined;
    await act(async () => {
      saved = await form!.save(); 
    });
    expect(saved).toBe(false);
    expect(form!.hasDrafts).toBe(true);
    const partialSaveError = screen.getByText(/port saved/i);
    expect(partialSaveError).toHaveAttribute('role', 'alert');
    expect(partialSaveError).toHaveTextContent(/preset.*could not be saved/i);
    expect(screen.getByRole('spinbutton', { name: 'Port' })).toHaveValue(9690);
    expect(screen.getByRole('button', { name: 'Apply port' })).toBeDisabled();
    expect(screen.getByRole('textbox', { name: 'Save current selection as preset' })).toHaveValue('Keep me');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save Changes' })).toBeEnabled());
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Save Changes' })).not.toBeInTheDocument());
    expect(mocks.setPort).toHaveBeenCalledTimes(1);
    expect(mocks.saveUserPreset).toHaveBeenNthCalledWith(2, 'Keep me');
    expect(form!.hasDrafts).toBe(false);
    expect(screen.queryByText(/port saved/i)).not.toBeInTheDocument();
  });

  it('groups tools and edits global policy in global scope', async () => {
    renderPage();

    const kubernetes = await screen.findByRole('group', { name: 'Kubernetes' });
    expect(within(kubernetes).getByText('kubernetes_list_namespaces')).toBeInTheDocument();
    expect(within(kubernetes).getByText('kubernetes_delete_resource')).toBeInTheDocument();
    const alpha = screen.getByRole('group', { name: 'Alpha' });
    expect(within(alpha).getByText('alpha_ping')).toBeInTheDocument();
    expect(within(kubernetes).getByText('destructive hint')).toBeInTheDocument();

    await act(async () => {
      fireEvent.click(screen.getByRole('switch', { name: 'Enable kubernetes_list_namespaces' }));
    });

    expect(mocks.setToolOverride).toHaveBeenCalledWith(
      { pluginID: '', ownerID: '', connectionID: '' },
      'kubernetes_list_namespaces',
      { enabled: false, confirm: null },
    );
  });

  it('keeps mandatory approval on despite a stale override and lets the user clear that override', async () => {
    const name = 'kubernetes_delete_resource';
    mocks.listTools.mockResolvedValue([tool({
      mcpName: name,
      readOnly: false,
      destructive: true,
      enabled: false,
      overrideEnabled: false,
      confirm: true,
      confirmSource: 'required',
      overrideConfirm: false,
    })]);
    renderPage();

    const confirm = await screen.findByRole('switch', { name: `Confirm ${name}` });
    expect(confirm).toHaveAttribute('aria-checked', 'true');
    expect(confirm).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByText(/tool consent always required/)).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(confirm);
    });
    expect(mocks.setToolOverride).not.toHaveBeenCalled();

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: `Reset confirmation override for ${name}` }));
    });
    expect(mocks.setToolOverride).toHaveBeenCalledExactlyOnceWith(
      { pluginID: '', ownerID: '', connectionID: '' },
      name,
      { enabled: false, confirm: null },
    );
  });

  it('keeps graph reads separate from preset and tool switches', async () => {
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });
    const graph = screen.getByRole('switch', { name: 'Graph reads' });
    expect(graph).not.toBeChecked();
    expect(screen.getByText(/resources, relationships, recorded facts and counts, changes, trimmed action runs and the rows of read-only statements/)).toBeInTheDocument();
    expect(screen.getByText(/Built-in presets turn off graph reads/)).toBeInTheDocument();
    fireEvent.click(graph);
    await waitFor(() => {
      expect(mocks.setGraphReads).toHaveBeenCalledExactlyOnceWith(true);
    });
    expect(mocks.setToolOverride).not.toHaveBeenCalled();
    expect(mocks.applyPreset).not.toHaveBeenCalled();
  });

  it('switches to a connection scope and exposes the access select', async () => {
    mocks.listTools.mockImplementation(async (scope: { connectionID: string }) => scope.connectionID
      ? [tool({ mcpName: 'production_only', connectionID: 'prod', ready: false, listed: false })]
      : [tool({}), tool({ mcpName: 'global_only' })]);
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });
    expect(screen.queryByRole('combobox', { name: 'Connection access' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('combobox', { name: 'Policy scope' }));
    const option = within(screen.getByRole('listbox')).getByRole('option', { name: 'Kubernetes · Production' });
    fireEvent.mouseMove(option);
    await act(async () => {
      fireEvent.click(option);
    });

    expect(await screen.findByRole('combobox', { name: 'Connection access' })).toBeInTheDocument();
    expect(screen.getByText(/Graph reads: follows access/)).toBeInTheDocument();
    expect(screen.queryByRole('switch', { name: 'Graph reads' })).not.toBeInTheDocument();
    expect(mocks.listTools).toHaveBeenCalledWith({ pluginID: 'kubernetes', ownerID: '', connectionID: 'prod' });
    expect(await screen.findByText('production_only')).toBeInTheDocument();
    expect(screen.queryByText('global_only')).not.toBeInTheDocument();
    expect(screen.queryByText('kubernetes_list_namespaces')).not.toBeInTheDocument();
    expect(screen.getByText('Route: prod · not ready · not advertised')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('combobox', { name: 'Connection access' }));
    const blocked = within(screen.getByRole('listbox')).getByRole('option', { name: 'Blocked' });
    fireEvent.mouseMove(blocked);
    await act(async () => {
      fireEvent.click(blocked);
    });
    expect(mocks.setConnectionAccess).toHaveBeenCalledWith('kubernetes', '', 'prod', 'blocked');
  });

  it('keeps the tools of two owners that lend one connection id apart', async () => {
    mocks.listConnectionPolicies.mockResolvedValue([
      ...connections,
      { ...connections[1], ownerID: 'sprockets', ownerName: 'Sprockets' },
    ]);
    mocks.listTools.mockImplementation(async (scope: { ownerID: string; connectionID: string }) => scope.connectionID
      ? [tool({ mcpName: `${scope.ownerID}_only`, pluginID: 'gadgets', pluginName: 'Gadgets', connectionID: 'prod' })]
      : [tool({})]);
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });
    const pick = async (name: string) => {
      fireEvent.click(screen.getByRole('combobox', { name: 'Policy scope' }));
      const option = within(screen.getByRole('listbox')).getByRole('option', { name });
      fireEvent.mouseMove(option);
      await act(async () => {
        fireEvent.click(option);
      });
    };

    await pick('Gadgets · Production (lent by Kubernetes) · not allowed yet');
    expect(await screen.findByText('kubernetes_only')).toBeInTheDocument();
    await pick('Gadgets · Production (lent by Sprockets) · not allowed yet');
    expect(await screen.findByText('sprockets_only')).toBeInTheDocument();
    expect(screen.queryByText('kubernetes_only')).not.toBeInTheDocument();
  });

  it('says that a lent connection is not allowed yet, and for which owner', async () => {
    mocks.listTools.mockImplementation(async (scope: { connectionID: string }) => scope.connectionID
      ? [tool({ mcpName: 'gadgets_borrow', pluginID: 'gadgets', pluginName: 'Gadgets', connectionID: 'prod', enabled: false, enabledSource: 'connection-not-allowed' })]
      : [tool({})]);
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });
    fireEvent.click(screen.getByRole('combobox', { name: 'Policy scope' }));
    const option = within(screen.getByRole('listbox')).getByRole('option', { name: 'Gadgets · Production (lent by Kubernetes) · not allowed yet' });
    fireEvent.mouseMove(option);
    await act(async () => {
      fireEvent.click(option);
    });

    expect(await screen.findByText('not allowed yet: allow this connection for Kubernetes')).toBeInTheDocument();
    expect(screen.queryByText('connection blocked')).not.toBeInTheDocument();
  });

  it('decides a borrowed connection for its owner', async () => {
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });
    fireEvent.click(screen.getByRole('combobox', { name: 'Policy scope' }));
    const option = within(screen.getByRole('listbox')).getByRole('option', { name: 'Gadgets · Production (lent by Kubernetes) · not allowed yet' });
    fireEvent.mouseMove(option);
    await act(async () => {
      fireEvent.click(option);
    });
    expect(mocks.listTools).toHaveBeenCalledWith({ pluginID: 'gadgets', ownerID: 'kubernetes', connectionID: 'prod' });

    fireEvent.click(await screen.findByRole('combobox', { name: 'Connection access' }));
    const allowed = within(screen.getByRole('listbox')).getByRole('option', { name: 'Allowed' });
    fireEvent.mouseMove(allowed);
    await act(async () => {
      fireEvent.click(allowed);
    });
    expect(mocks.setConnectionAccess).toHaveBeenCalledWith('gadgets', 'kubernetes', 'prod', 'allowed');
  });

  it.each([
    ['Copy token', 'token'],
    ['Copy command', 'claude'],
    ['Copy JSON', 'json'],
  ])('%s asks the host to copy the %s setup and writes nothing to the clipboard itself', async (name, kind) => {
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name }));
    });

    expect(mocks.copyClientSetup).toHaveBeenCalledExactlyOnceWith(kind);
    expect(mocks.writeText).not.toHaveBeenCalled();
  });

  it('never holds the token: it shows a mask, previews a placeholder and offers no reveal', async () => {
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });

    expect(screen.getByText('••••••••••••')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Reveal' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Hide' })).not.toBeInTheDocument();
    expect(screen.getByText(
      'claude mcp add --transport http omniview http://127.0.0.1:9590/mcp --header "Authorization: Bearer <token>"',
    )).toBeInTheDocument();
    expect(screen.getAllByText(/Bearer <token>/)).toHaveLength(2);
  });

  it('asks for confirmation before applying a preset', async () => {
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });

    fireEvent.click(screen.getByRole('combobox', { name: 'Global preset' }));
    const all = within(screen.getByRole('listbox')).getByRole('option', { name: 'all (3 tools)' });
    fireEvent.mouseMove(all);
    await act(async () => {
      fireEvent.click(all);
    });

    expect(mocks.confirmShow).toHaveBeenCalledTimes(1);
    expect(mocks.applyPreset).not.toHaveBeenCalled();
    await act(async () => {
      await mocks.confirmShow.mock.calls[0][0].onConfirm();
    });
    expect(mocks.applyPreset).toHaveBeenCalledWith({ pluginID: '', ownerID: '', connectionID: '' }, 'all');
  });

  it('preserves a status event when the initial status read finishes late', async () => {
    const { promise, resolve } = Promise.withResolvers<unknown>();
    mocks.getStatus.mockReturnValue(promise);
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });
    await act(async () => {
      mocks.listeners.get('mcp/status')?.({ data: { running: true, endpoint: 'new-endpoint', error: '' } });
      resolve({ running: false, endpoint: '', error: '' });
    });
    expect(await screen.findByText('Running at new-endpoint')).toBeInTheDocument();
    expect(screen.queryByText('Stopped')).not.toBeInTheDocument();
  });

  it('shows tool failure instead of empty inventory and recovers on retry', async () => {
    mocks.listTools.mockRejectedValueOnce(new Error('offline')).mockResolvedValue([tool({})]);
    renderPage();
    fireEvent.click(await screen.findByRole('button', { name: 'Retry tools' }));
    expect(await screen.findByText('kubernetes_list_namespaces')).toBeInTheDocument();
    expect(screen.queryByText('No plugin exposes tools yet.')).not.toBeInTheDocument();
  });

  it('blocks writes after failed authoritative configuration load', async () => {
    mocks.getConfig.mockRejectedValue(new Error('offline'));
    renderPage();
    await screen.findByRole('button', { name: 'Retry configuration' });
    const enabled = screen.getByRole('switch', { name: 'Enabled' });
    expect(enabled).toHaveAttribute('aria-disabled', 'true');
    const checked = enabled.getAttribute('aria-checked');
    await act(async () => {
      fireEvent.click(enabled);
      fireEvent.keyDown(enabled, { key: ' ' });
      fireEvent.keyUp(enabled, { key: ' ' });
    });
    expect(enabled).toHaveAttribute('aria-checked', checked);
    expect(screen.getByRole('button', { name: 'Rotate token' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Apply port' })).toBeDisabled();
    expect(mocks.setEnabled).not.toHaveBeenCalled();
  });

  it('refreshes visible tools and connection inventory on the same committed event', async () => {
    renderPage();
    await screen.findByRole('group', { name: 'Alpha' });
    mocks.listTools.mockResolvedValue([tool({ mcpName: 'replacement_tool' })]);
    mocks.listConnectionPolicies.mockResolvedValue([{ ...connections[0], connectionName: 'Replacement cluster' }]);
    await act(async () => mocks.listeners.get('mcp/tools_changed')?.({ data: undefined }));
    expect(await screen.findByText('replacement_tool')).toBeInTheDocument();
    expect(screen.queryByText('alpha_ping')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('combobox', { name: 'Policy scope' }));
    expect(await screen.findByRole('option', { name: 'Kubernetes · Replacement cluster' })).toBeInTheDocument();
  });

  it.each([
    ['Server status', 'getStatus'],
    ['Connection inventory', 'listConnectionPolicies'],
    ['Presets', 'listPresets'],
  ] as const)('shows recoverable %s failure instead of silently assuming state', async (label, method) => {
    mocks[method].mockRejectedValueOnce(new Error('offline'));
    if (method === 'getStatus') {
      mocks.getStatus.mockResolvedValue({ enabled: true, running: true, endpoint: 'recovered-endpoint', error: '' });
    } else if (method === 'listConnectionPolicies') {
      mocks.listConnectionPolicies.mockResolvedValue([{ ...connections[0], connectionName: 'Recovered connection' }]);
    } else {
      mocks.listPresets.mockResolvedValue([{ name: 'recovered-preset', builtIn: false, toolCount: 2 }]);
    }

    renderPage();
    const retry = await screen.findByRole('button', { name: `Retry ${label.toLowerCase()}` });
    expect(screen.getByText(`${label} could not be loaded.`)).toBeInTheDocument();
    if (method === 'getStatus') {
      expect(screen.queryByText('Stopped')).not.toBeInTheDocument();
    }

    fireEvent.click(retry);
    if (method === 'getStatus') {
      expect(await screen.findByText('Running at recovered-endpoint')).toBeInTheDocument();
    } else if (method === 'listConnectionPolicies') {
      fireEvent.click(screen.getByRole('combobox', { name: 'Policy scope' }));
      expect(await screen.findByRole('option', { name: 'Kubernetes · Recovered connection' })).toBeInTheDocument();
    } else {
      expect(await screen.findByRole('button', { name: 'Delete preset recovered-preset' })).toBeInTheDocument();
    }

    expect(mocks[method]).toHaveBeenCalledTimes(2);
    await waitFor(() => expect(screen.queryByText(`${label} could not be loaded.`)).not.toBeInTheDocument());
  });

  it('does not disguise an unbound connection tool as a ready plugin route', async () => {
    mocks.listTools.mockResolvedValue([tool({ connectionID: '', ready: false, listed: false })]);
    renderPage();
    expect(await screen.findByText('Route: connection (not bound) · not ready · not advertised')).toBeInTheDocument();
    expect(screen.queryByText('Route: plugin · ready · advertised')).not.toBeInTheDocument();
  });

  // Kubernetes' connection `prod`, as the host describes one that a rule saved under the id `old-name` blocks.
  const inherited = (overrides: Record<string, unknown>) => ({
    ...connections[0],
    inheritedFrom: ['old-name'],
    inheritedReason: 'former',
    inheritedBlockedBy: ['old-name'],
    effectiveAccess: false,
    reasonsTold: true,
    ...overrides,
  });
  const free = { inheritedFrom: [], inheritedReason: '', inheritedBlockedBy: [] };

  const chooseScope = async (name: string) => {
    fireEvent.click(screen.getByRole('combobox', { name: 'Policy scope' }));
    const option = within(screen.getByRole('listbox')).getByRole('option', { name });
    fireEvent.mouseMove(option);
    await act(async () => {
      fireEvent.click(option);
    });
  };

  const openPage = async (rows: unknown[]) => {
    mocks.listConnectionPolicies.mockResolvedValue(rows);
    renderPage();
    await screen.findByRole('group', { name: 'Kubernetes' });
  };

  const openProduction = async (overrides: Record<string, unknown>) => {
    await openPage([inherited(overrides)]);
    await chooseScope(overrides.effectiveAccess === true ? 'Kubernetes · Production' : 'Kubernetes · Production · blocked');
  };

  // Each sentence about saved rules, as a person reads it.
  const notes = () => [...document.querySelectorAll('[data-note]')].map((note) => note.textContent);
  // The ids named in them, each in an element of its own.
  const named = () => [...document.querySelectorAll('[data-note] code')].map((name) => name.textContent);

  it('lists on opening which connections a choice of the person blocks, why, and how to allow them', async () => {
    await openPage([
      inherited({ ...free, access: 'blocked', blockSavedFor: ['prod-context'] }),
      inherited({ ...free, connectionID: 'stg', connectionName: 'Staging', access: 'blocked', blockedFrom: 'staging-context', blockedFromClaimed: true }),
      { ...connections[0], connectionID: 'dev', connectionName: 'Development' },
    ]);

    const blocked = screen.getByRole('region', { name: 'Blocked connections' });
    expect(within(blocked).getByText('Kubernetes · Production')).toBeInTheDocument();
    expect(within(blocked).getByText('Kubernetes · Staging')).toBeInTheDocument();
    expect(within(blocked).queryByText('Kubernetes · Development')).not.toBeInTheDocument();
    expect(notes()).toEqual([
      'You blocked this connection. The block is also saved for prod-context, so Default leaves it blocked.',
      'staging-context was blocked, and this connection had that id before, so it is still blocked. Choose Allow to open it.',
    ]);
    // First on the page, so that a window of the default size shows it without scrolling.
    expect(blocked.compareDocumentPosition(screen.getByText('Server')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(named()).toEqual(['prod-context', 'staging-context']);
    expect(document.querySelector('[data-note]')?.closest('[aria-live="polite"]')).not.toBeNull();

    await act(async () => {
      fireEvent.click(within(blocked).getByRole('button', { name: 'Allow Kubernetes · Staging' }));
    });
    expect(mocks.setConnectionAccess).toHaveBeenCalledWith('kubernetes', '', 'stg', 'allowed');
  });

  it('words an id the connection does not claim so that it holds either way', async () => {
    await openPage([
      inherited({ ...free, access: 'blocked', blockedFrom: 'other', preset: 'none', effectivePreset: 'none', noneFrom: 'other' }),
    ]);
    await chooseScope('Kubernetes · Production · blocked');

    expect(notes()).toEqual([
      'other was blocked, and it shares an earlier id with this connection, so it is still blocked. Choose Allowed to open it.',
      'other was set to None, and it shares an earlier id with this connection, so it is None too. Choose another preset to lift it.',
    ]);
  });

  it('says no more than that a connection is blocked where it was not told why', async () => {
    await openPage([inherited({ ...free, access: 'blocked', reasonsTold: false })]);

    expect(notes()).toEqual(['This connection is blocked.']);
  });

  it('says in the control that the default blocks where the connection is blocked', async () => {
    await openProduction({ ...free });

    expect(screen.getByRole('combobox', { name: 'Connection access' })).toHaveTextContent('Default (blocked)');
  });

  it('marks blocked connections in the scope list, and tells two of one name apart', async () => {
    await openPage([
      inherited({ ...free, connectionID: 'prod-1111', access: 'blocked' }),
      { ...connections[0], connectionID: 'prod-2222' },
    ]);
    fireEvent.click(screen.getByRole('combobox', { name: 'Policy scope' }));
    const listbox = screen.getByRole('listbox');
    expect(within(listbox).getByRole('option', { name: 'Kubernetes · Production (prod-1111) · blocked' })).toBeInTheDocument();
    expect(within(listbox).getByRole('option', { name: 'Kubernetes · Production (prod-2222)' })).toBeInTheDocument();
  });

  it('says which saved rule blocks a connection, and offers no default that would not', async () => {
    await openProduction({});

    expect(screen.getByRole('combobox', { name: 'Connection access' })).toHaveTextContent('Default (blocked by a saved rule)');
    expect(notes()).toEqual([
      'Agents are blocked from this connection by a rule saved for old-name. Every connection that had this id is blocked by it, unless you allowed it.',
      'Choose Allowed to lift it; Default leaves it blocked.',
    ]);
    expect(screen.queryByRole('button', { name: 'Allow again' })).not.toBeInTheDocument();
  });

  it('says that a later block holds against an allowance, and lets the person allow again', async () => {
    await openProduction({ access: 'allowed' });

    expect(notes()).toEqual(['Agents are blocked from this connection by a rule saved for old-name, after you allowed it.']);
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Allow again' }));
    });
    expect(mocks.setConnectionAccess).toHaveBeenCalledWith('kubernetes', '', 'prod', 'allowed');
  });

  it('says of each rule of a mixed list whether it matches a listed connection', async () => {
    await openProduction({ inheritedFrom: ['a', 'b'], inheritedBlockedBy: ['a', 'b'], inheritedUnmatched: ['b'] });

    expect(notes()).toEqual([
      'Agents are blocked from this connection by a rule saved for a. Every connection that had this id is blocked by it, unless you allowed it.',
      'Agents are blocked from this connection by a saved rule that matches no listed connection: b.',
      'Choose Allowed to lift them; Default leaves it blocked.',
    ]);
  });

  it('says of a rule that only restricts that it does, apart from the one that blocks', async () => {
    await openProduction({ inheritedFrom: ['a', 'b'], inheritedBlockedBy: ['a'] });

    expect(notes()).toEqual([
      'Agents are blocked from this connection by a rule saved for a. Every connection that had this id is blocked by it, unless you allowed it.',
      'Choose Allowed to lift it; Default leaves it blocked.',
      'Rules saved for b also restrict what agents may do on this connection.',
    ]);
  });

  it('says of an open connection only what blocking it would also block, also after an allowance', async () => {
    await openProduction({ ...free, access: 'allowed', effectiveAccess: true, blockAlsoBlocks: ['dev'] });

    expect(notes()).toEqual(['If you block this connection, its earlier id dev is blocked too.']);
    expect(named()).toEqual(['dev']);
  });

  it('says in one sentence that an earlier None still holds', async () => {
    await openProduction({
      inheritedFrom: ['old-name'], inheritedBlockedBy: [], preset: 'none', effectivePreset: 'none', effectiveAccess: true, noneFrom: 'old-name',
      noneFromClaimed: true,
    });

    expect(notes()).toEqual(['old-name was set to None, and this connection had that id before, so it is None too. Choose another preset to lift it.']);
    expect(screen.getByRole('combobox', { name: 'Connection preset' })).not.toHaveTextContent('by a saved rule');
  });

  it('says of a None the person chose where else it is saved', async () => {
    await openProduction({ ...free, preset: 'none', effectivePreset: 'none', effectiveAccess: true, noneSavedFor: ['dev'] });

    expect(notes()).toEqual(['The preset None is also saved for dev.']);
  });

  it('lists the rules of connections that are gone apart from the scopes, and removes one on request', async () => {
    const rows = [
      ...connections,
      { ...inherited({ ...free, connectionID: 'old-name', connectionName: 'old-name', access: 'blocked' }), gone: true },
      { ...inherited({ ...free, connectionID: 'older', connectionName: 'older', access: 'blocked', blockedFrom: 'old-name' }), gone: true },
    ];
    await openPage(rows);
    expect(screen.getByText('Rules of connections that are no longer listed.')).toBeInTheDocument();
    expect(document.querySelector('[data-gone="old-name"]')?.textContent).toBe('Kubernetes · old-name: blockedRemove');
    expect(document.querySelector('[data-gone="older"]')?.textContent).toBe('Kubernetes · older: blocked (saved by the app because of old-name)Remove');
    expect([...document.querySelectorAll('[data-gone="older"] code')].map((name) => name.textContent)).toEqual(['older', 'old-name']);
    fireEvent.click(screen.getByRole('combobox', { name: 'Policy scope' }));
    expect(within(screen.getByRole('listbox')).queryByRole('option', { name: /old-name/ })).not.toBeInTheDocument();
    fireEvent.keyDown(screen.getByRole('listbox'), { key: 'Escape' });

    mocks.listConnectionPolicies.mockResolvedValue(connections);
    const remove = screen.getByRole('button', { name: 'Remove the rule of Kubernetes · old-name' });
    remove.focus();
    await act(async () => {
      fireEvent.click(remove);
    });
    expect(mocks.removeConnectionRule).toHaveBeenCalledWith({ pluginID: 'kubernetes', ownerID: '', connectionID: 'old-name' });
    // The button is gone with its rule: the focus goes to the list of scopes, not to the page's body.
    await waitFor(() => {
      expect(screen.getByRole('combobox', { name: 'Policy scope' })).toHaveFocus();
    });
  });

  it('says that rules of gone connections restrict others only where one does', async () => {
    await openPage([
      inherited({}),
      { ...inherited({ ...free, connectionID: 'old-name', connectionName: 'old-name', access: 'blocked' }), gone: true },
    ]);
    expect(screen.getByText('Rules of connections that are no longer listed. They can still restrict other connections.')).toBeInTheDocument();
  });

  it('keeps the focus on the control of a choice while the page reads the answer', async () => {
    await openProduction({});
    const access = screen.getByRole('combobox', { name: 'Connection access' });
    const config = await mocks.getConfig();
    const read = Promise.withResolvers<unknown>();
    mocks.getConfig.mockReturnValue(read.promise);

    access.focus();
    fireEvent.click(access);
    const allowed = within(screen.getByRole('listbox')).getByRole('option', { name: 'Allowed' });
    fireEvent.mouseMove(allowed);
    await act(async () => {
      fireEvent.click(allowed);
    });
    await waitFor(() => {
      expect(access.closest('fieldset')).toBeDisabled();
    });
    // A browser drops the focus of a control that becomes disabled; the test environment does not.
    (document.activeElement as HTMLElement).blur();
    await act(async () => {
      read.resolve(config);
    });

    await waitFor(() => {
      expect(access).toHaveFocus();
    });
  });
});
