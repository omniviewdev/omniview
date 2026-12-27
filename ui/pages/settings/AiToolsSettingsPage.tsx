import React from 'react';
import { LuChevronDown } from 'react-icons/lu';

import { Button, Card, Chip, Select, Switch, Text, TextField } from '@omniviewdev/base-ui';
import { useConfirmationModal, useNotifications } from '@omniviewdev/runtime';

import Icon from '@/components/icons/Icon';
import {
  GLOBAL_SCOPE,
  useMcpRelay,
  type McpClientSetup,
  type McpConnectionPolicyView,
  type McpScope,
  type McpToolView,
} from '@/hooks/mcp/useMcpRelay';
import styles from './AiToolsSettingsPage.module.css';
import { SettingsFormRegistration } from '@/hooks/settings/useSettingsForm';
import formStyles from './SettingsPage.module.css';

const GLOBAL_SCOPE_KEY = 'global';
const INHERIT_PRESET = '__inherit__';

type SelectOption = { value: string; label: string };

type PolicySelectProps = {
  ariaLabel: string;
  value: string;
  options: SelectOption[];
  onChange: (value: string) => void;
  disabled?: boolean;
};

const PolicySelect: React.FC<PolicySelectProps> = ({ ariaLabel, value, options, onChange, disabled }) => (
  <Select.Root
    size='sm'
    value={value}
    items={options}
    disabled={disabled}
    onValueChange={(next) => {
      if (next !== null) {
        onChange(next);
      }
    }}
  >
    <Select.Trigger aria-label={ariaLabel} className={styles.Field}>
      <Select.Value />
      <Select.Icon>
        <LuChevronDown aria-hidden />
      </Select.Icon>
    </Select.Trigger>
    <Select.Portal>
      <Select.Positioner sideOffset={4}>
        <Select.Popup>
          <Select.List>
            {options.map(option => (
              <Select.Item key={option.value} value={option.value}>
                <Select.ItemText>{option.label}</Select.ItemText>
              </Select.Item>
            ))}
          </Select.List>
        </Select.Popup>
      </Select.Positioner>
    </Select.Portal>
  </Select.Root>
);

// A connection that a plugin borrows is its own scope, apart from the plugin's own connection of the same id: the owner is part of the key.
const scopeKey = (scope: McpScope) =>
  scope.pluginID === '' ? GLOBAL_SCOPE_KEY : `${scope.pluginID}\u0000${scope.ownerID}\u0000${scope.connectionID}`;

const scopeFromKey = (key: string): McpScope => {
  if (key === GLOBAL_SCOPE_KEY) {
    return GLOBAL_SCOPE;
  }

  const [pluginID, ownerID, connectionID] = key.split('\u0000');
  return { pluginID, ownerID, connectionID };
};

// The page never holds the bearer token: previews show a placeholder and Copy
// asks the host to put the real text on the clipboard.
const TOKEN_MASK = '••••••••••••';

const claudeCommand = (endpoint: string) =>
  `claude mcp add --transport http omniview ${endpoint} --header "Authorization: Bearer <token>"`;

const jsonSnippet = (endpoint: string) =>
  JSON.stringify(
    { mcpServers: { omniview: { type: 'http', url: endpoint, headers: { Authorization: 'Bearer <token>' } } } },
    null,
    2,
  );


const AiToolsSettingsPage: React.FC = () => {
  const [scope, setScope] = React.useState<McpScope>(GLOBAL_SCOPE);
  const relay = useMcpRelay(scope);
  const { show: confirm } = useConfirmationModal();
  const { notify } = useNotifications();
  const [portDraft, setPortDraft] = React.useState<string | null>(null);
  const [presetName, setPresetName] = React.useState('');
  const [toolSearch, setToolSearch] = React.useState('');
  const registerForm = React.useContext(SettingsFormRegistration);
  const [draftError, setDraftError] = React.useState('');
  const [savingDraft, setSavingDraft] = React.useState(false);
  const hasDrafts = portDraft !== null || presetName.trim() !== '';
  const discardDrafts = () => {
    setPortDraft(null);
    setPresetName('');
    setDraftError('');
  };

  const saveDrafts = async () => {
    setSavingDraft(true);
    let portSaved = false;
    try {
      if (portDraft !== null) {
        await relay.setPort.mutateAsync(Number(portDraft));
        setPortDraft(null);
        portSaved = true;
      }

      if (presetName.trim()) {
        await relay.saveUserPreset.mutateAsync(presetName.trim());
        setPresetName('');
      }

      setDraftError('');
      return true;
    } catch {
      setDraftError(portSaved
        ? 'Port saved. Preset could not be saved. Retry saving the preset or discard its unsaved name.'
        : 'Could not save AI Tools changes. Unsaved changes remain. Retry or discard them.');
      return false;
    } finally {
      setSavingDraft(false);
    }
  };

  React.useLayoutEffect(() => {
    registerForm?.({
      saving: savingDraft,
      hasDrafts,
      discard: discardDrafts,
      save: saveDrafts,
    });
  });
  React.useLayoutEffect(() => () => registerForm?.(null), [registerForm]);

  const status = relay.status.data;
  const config = relay.config.isError ? undefined : relay.config.data;
  const presets = relay.presets.data ?? [];
  const connections = relay.connections.data ?? [];
  const tools = relay.tools.data;
  const isGlobal = scope.pluginID === '';
  const selectedConnection = connections.find(
    (c) => c.pluginID === scope.pluginID && c.ownerID === scope.ownerID && c.connectionID === scope.connectionID,
  );

  const copy = (label: string, kind: McpClientSetup) => {
    void relay.copyClientSetup(kind).then(
      () => {
        void notify({ title: `${label} copied`, severity: 'success' });
      },
      () => {
        void notify({ title: `Failed to copy ${label.toLowerCase()}`, severity: 'error' });
      },
    );
  };

  const applyPreset = (name: string) => {
    confirm({
      title: 'Apply preset',
      body: 'Applying a preset clears per-tool enable overrides for this scope. Confirm overrides stay.' +
        (isGlobal && presets.some(p => p.builtIn && p.name === name)
          ? ' This turns off graph reads.'
          : config?.graphReads ? ' Graph reads follow resource read access.' : ''),
      confirmLabel: 'Apply',
      onConfirm: async () => relay.applyPreset.mutateAsync({ scope, name }),
    });
  };

  const presetOptions: SelectOption[] = presets.map((p) => ({
    value: p.name,
    label: p.builtIn ? `${p.name} (${p.toolCount} tools)` : `${p.name} (${p.toolCount} tools, saved)`,
  }));

  // A rule whose connection is gone is no scope to set anything on: it is listed apart, to be removed.
  const goneRules = connections.filter((c) => c.gone);
  const goneStillRestricts = goneRules.some((rule) =>
    connections.some((c) => c.pluginID === rule.pluginID && c.inheritedFrom.includes(rule.connectionName)));
  // What the person, or a rule of theirs, keeps agents out of: said on the page as it opens, with why and the way back.
  const blockedConnections = connections.filter(
    (c) => !c.gone && c.ownerID === '' && !c.effectiveAccess && (c.access === 'blocked' || c.inheritedBlockedBy.length > 0),
  );
  // Two connections of one name are told apart by their ids.
  const titleOf = (c: McpConnectionPolicyView) => {
    const name = `${c.pluginName} · ${c.connectionName}`;
    const twin = connections.some((other) => other !== c && !other.gone && other.ownerID === c.ownerID &&
      other.pluginID === c.pluginID && other.connectionName === c.connectionName);
    return twin ? `${name} (${c.connectionID})` : name;
  };

  const scopeOptions: SelectOption[] = [
    { value: GLOBAL_SCOPE_KEY, label: 'Global default' },
    ...connections.filter((c) => !c.gone).map((c) => ({
      value: scopeKey({ pluginID: c.pluginID, ownerID: c.ownerID, connectionID: c.connectionID }),
      // A lent connection that the person has not allowed says so: no default opens it, so an allowance given before the
      // update must be given again.
      label: c.ownerID === ''
        ? `${titleOf(c)}${c.effectiveAccess ? '' : ' · blocked'}`
        : `${titleOf(c)} (lent by ${c.ownerName})${c.access === '' ? ' · not allowed yet' : ''}`,
    })),
  ];
  const allow = (c: McpConnectionPolicyView) => {
    relay.setConnectionAccess.mutate({ pluginID: c.pluginID, ownerID: c.ownerID, connectionID: c.connectionID, access: 'allowed' });
  };

  // The page is disabled while it reads what a choice changed, and a browser drops the focus of a disabled control. The focus
  // goes back to where it was, or to the list of scopes when the control went with the choice.
  const settling = !config || relay.config.isFetching || savingDraft || relay.connections.isFetching;
  const fields = React.useRef<HTMLFieldSetElement>(null);
  const held = React.useRef<HTMLElement | null>(null);
  const wasSettling = React.useRef(false);
  React.useEffect(() => {
    if (settling) {
      wasSettling.current = true;
      return;
    }

    if (!wasSettling.current) {
      return;
    }

    wasSettling.current = false;
    if (held.current && (document.activeElement === null || document.activeElement === document.body)) {
      const target = held.current.isConnected ? held.current : fields.current?.querySelector<HTMLElement>('[aria-label="Policy scope"]');
      target?.focus();
    }
  });

  const grouped = React.useMemo(() => {
    const groups = new Map<string, { pluginName: string; tools: McpToolView[] }>();
    const search = toolSearch.trim().toLowerCase();
    for (const tool of tools ?? []) {
      if (search && ![tool.mcpName, tool.name, tool.title, tool.description, tool.pluginName, tool.pluginID, tool.connectionID]
        .some(value => value?.toLowerCase().includes(search))) {
        continue;
      }

      const group = groups.get(tool.pluginID) ?? { pluginName: tool.pluginName, tools: [] };
      group.tools.push(tool);
      groups.set(tool.pluginID, group);
    }

    return [...groups.entries()];
  }, [tools, toolSearch]);

  return (
    <div className={styles.Root}>
      <div className={styles.Header}>
        <Icon name='LuBot' size={20} />
        <div className={styles.HeaderText}>
          <Text weight='semibold' size='lg'>AI Tools</Text>
          <Text size='xs'>Expose plugin tools to AI assistants over MCP and control what they may do</Text>
        </div>
      </div>

      <div className={styles.Body}>
        {draftError && <p role='alert'>{draftError}</p>}
        {([
          ['Configuration', relay.config],
          ['Server status', relay.status],
          ['Connection inventory', relay.connections],
          ['Tools', relay.tools],
          ['Presets', relay.presets],
        ] as const).map(([label, query]) => query.isError && (
          <div role='alert' key={label}>
            {label} could not be loaded.
            <Button size='sm' onClick={async () => {
              await query.refetch();
            }}>Retry {label.toLowerCase()}</Button>
          </div>
        ))}
        <fieldset
          ref={fields}
          disabled={!config || relay.config.isFetching || savingDraft}
          style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}
          onFocus={(event) => {
            // A popup of a control is drawn outside the page: it is not what the focus returns to.
            if (event.currentTarget.contains(event.target)) {
              held.current = event.target;
            }
          }}
        >
          {/* First on the page: a window of the default size shows it without scrolling. */}
          <div aria-live='polite'>
            {isGlobal && blockedConnections.length > 0 && (
              <Card className={styles.Card}>
                <BlockedConnections connections={blockedConnections} titleOf={titleOf} onAllow={allow} />
              </Card>
            )}
          </div>

          <Card className={styles.Card}>
            <div className={styles.CardTitle}>
              <Text size='md' weight='semibold'>Server</Text>
              <Switch
                checked={config?.enabled ?? false}
                disabled={!config}
                onCheckedChange={(checked) => {
                  relay.setEnabled.mutate(checked); 
                }}
              >
                Enabled
              </Switch>
            </div>
            <div className={styles.Status} role='status'>
              {relay.status.isError ? (
                <Chip variant='soft' color='danger' size='sm'>Status unavailable</Chip>
              ) : relay.status.isLoading ? (
                <Text size='sm'>Loading server status…</Text>
              ) : status?.error ? (
                <Chip variant='soft' color='danger' size='sm'>Error: {status.error}</Chip>
              ) : status?.running ? (
                <Chip variant='soft' color='success' size='sm'>Running at {status.endpoint}</Chip>
              ) : (
                <Chip variant='soft' color='neutral' size='sm'>Stopped</Chip>
              )}
            </div>
            <div className={styles.Row}>
              <TextField.Root size='sm' className={styles.PortField}>
                <TextField.Label>Port</TextField.Label>
                <TextField.Control
                  type='number'
                  value={portDraft ?? String(config?.port ?? '')}
                  onChange={(e) => {
                    setPortDraft(e.target.value); 
                  }}
                />
              </TextField.Root>
              <Button
                size='sm'
                variant='outline'
                disabled={portDraft === null || portDraft === String(config?.port ?? '')}
                onClick={() => {
                  const port = Number(portDraft);
                  relay.setPort.mutate(port, { onSuccess: () => {
                    setPortDraft(null); 
                  } });
                }}
              >
                Apply port
              </Button>
            </div>
            <div className={styles.Row}>
              <Text size='sm'>Token:</Text>
              <Text size='sm' className={styles.ToolName}>{TOKEN_MASK}</Text>
              <Button size='sm' variant='ghost' disabled={!config} onClick={() => {
                copy('Token', 'token'); 
              }}>
                Copy token
              </Button>
              <Button
                size='sm'
                variant='outline'
                color='danger'
                onClick={() => {
                  confirm({
                    title: 'Rotate token',
                    body: 'Every client must be reconfigured with the new token.',
                    confirmLabel: 'Rotate',
                    onConfirm: async () => relay.rotateToken.mutateAsync(),
                  }); 
                }
                }
              >
                Rotate token
              </Button>
            </div>
            {config && (
              <div className={styles.Snippet}>
                <Text size='sm' weight='semibold'>Client setup</Text>
                <div className={styles.Row}>
                  <Text size='xs' className={styles.Muted}>Claude Code</Text>
                  <Button size='sm' variant='ghost' onClick={() => {
                    copy('Claude command', 'claude'); 
                  }}>
                    Copy command
                  </Button>
                </div>
                <pre className={styles.SnippetCode}>{claudeCommand(config.endpoint)}</pre>
                <div className={styles.Row}>
                  <Text size='xs' className={styles.Muted}>JSON (mcpServers)</Text>
                  <Button size='sm' variant='ghost' onClick={() => {
                    copy('JSON config', 'json'); 
                  }}>
                    Copy JSON
                  </Button>
                </div>
                <pre className={styles.SnippetCode}>{jsonSnippet(config.endpoint)}</pre>
              </div>
            )}
          </Card>

          <Card className={styles.Card}>
            <div className={styles.CardTitle}>
              <Text size='md' weight='semibold'>Policy scope</Text>
              <Switch
                checked={config?.blockConnectionsByDefault ?? false}
                disabled={!config}
                onCheckedChange={(checked) => {
                  relay.setBlockConnectionsByDefault.mutate(checked); 
                }}
              >
                Block connections by default
              </Switch>
            </div>
            <div className={styles.Row}>
              <PolicySelect
                ariaLabel='Policy scope'
                value={scopeKey(scope)}
                options={scopeOptions}
                onChange={(key) => {
                  setScope(scopeFromKey(key)); 
                }}
              />
              {selectedConnection && (
                <ConnectionControls
                  connection={selectedConnection}
                  presetOptions={presetOptions}
                  onAccessChange={(access) => {
                    relay.setConnectionAccess.mutate({
                      pluginID: selectedConnection.pluginID,
                      ownerID: selectedConnection.ownerID,
                      connectionID: selectedConnection.connectionID,
                      access,
                    }); 
                  }
                  }
                  onPresetChange={(name) => {
                    applyPreset(name === INHERIT_PRESET ? '' : name); 
                  }}
                  blockByDefault={config?.blockConnectionsByDefault ?? false}
                  globalPreset={config?.globalPreset ?? ''}
                />
              )}
            </div>
            <div aria-live='polite' className={styles.Notes}>
              {selectedConnection && (
                <SavedRuleNotes
                  connection={selectedConnection}
                  onAllowAgain={() => {
                    allow(selectedConnection);
                  }}
                />
              )}
            </div>
            {goneRules.length > 0 && (
              <GoneRules
                rules={goneRules}
                restricting={goneStillRestricts}
                onRemove={(rule) => {
                  relay.removeConnectionRule.mutate({ pluginID: rule.pluginID, ownerID: rule.ownerID, connectionID: rule.connectionID });
                }}
              />
            )}
            {isGlobal ? (
              <>
                <Switch
                  checked={config?.graphReads ?? false}
                  disabled={!config || relay.setGraphReads.isPending}
                  onCheckedChange={(checked) => {
                    relay.setGraphReads.mutate(checked);
                  }}
                >
                  Graph reads
                </Switch>
                <Text size='sm'>Agents can read resources, relationships, recorded facts and counts, changes, trimmed action runs and the rows of read-only statements on connections they may read.</Text>
              </>
            ) : (
              <Text size='sm'>
                Graph reads: follows access. Requires the global Graph reads switch, an allowed connection, a preset other than none and resource read access.
              </Text>
            )}
          </Card>

          {isGlobal && config?.refusedIdsUnknown && (
            <Card className={styles.Card}>
              <Text size='sm'>
                Tool choices saved before this version of Omniview are not applied: it cannot read its list of plugin ids that are no longer allowed.
              </Text>
            </Card>
          )}

          {isGlobal && config && config.quarantined.length > 0 && (
            <Card className={styles.Card}>
              <div className={styles.Row}>
                <Text size='sm'>
                  {config.quarantined.length === 1
                    ? '1 saved tool choice belongs to a plugin id that is no longer allowed and is not applied.'
                    : `${config.quarantined.length} saved tool choices belong to a plugin id that is no longer allowed and are not applied.`}
                </Text>
                <Button
                  size='sm'
                  variant='ghost'
                  disabled={relay.clearQuarantine.isPending || relay.config.isFetching}
                  onClick={() => {
                    relay.clearQuarantine.mutate();
                  }}
                >
                  Remove
                </Button>
              </div>
            </Card>
          )}

          {isGlobal && (
            <Card className={styles.Card}>
              <Text size='md' weight='semibold'>Presets</Text>
              <Text size='sm'>
                All enables all standard tools. Read-only enables host-classified reads. None disables all tools.
                {' '}Built-in presets turn off graph reads when applied globally.
              </Text>
              <div className={styles.Row}>
                <PolicySelect
                  ariaLabel='Global preset'
                  value={config?.globalPreset ?? 'read-only'}
                  options={presetOptions}
                  onChange={applyPreset}
                />
                <TextField.Root size='sm' className={styles.Field}>
                  <TextField.Label>Save current selection as preset</TextField.Label>
                  <TextField.Control
                    value={presetName}
                    placeholder='Preset name'
                    onChange={(e) => {
                      setPresetName(e.target.value); 
                    }}
                  />
                </TextField.Root>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={presetName.trim() === ''}
                  onClick={() => {
                    relay.saveUserPreset.mutate(presetName.trim(), { onSuccess: () => {
                      setPresetName(''); 
                    } }); 
                  }
                  }
                >
                  Save preset
                </Button>
              </div>
              {presets.filter((p) => !p.builtIn).length > 0 && (
                <div className={styles.Row}>
                  {presets.filter((p) => !p.builtIn).map((p) => (
                    <Chip key={p.name} variant='outline' color='neutral' size='sm'>
                      {p.name}
                      <button
                        type='button'
                        className={styles.ResetLink}
                        aria-label={`Delete preset ${p.name}`}
                        onClick={() => {
                          relay.deleteUserPreset.mutate(p.name); 
                        }}
                      >
                        delete
                      </button>
                    </Chip>
                  ))}
                </div>
              )}
            </Card>
          )}

          <Card className={styles.Card}>
            <Text size='md' weight='semibold'>
              {isGlobal ? 'Tools' : `Tools on ${selectedConnection?.connectionName ?? scope.connectionID}`}
            </Text>
            <Text size='xs'>Tool annotations are provider hints, not permissions. Host policy and native authorization still apply.</Text>
            <Text size='xs'>Tool policy cannot bypass required action approval. If the native approval window cannot open, the call is denied.</Text>
            <TextField.Root size='sm' className={styles.Field}>
              <TextField.Label>Search tools</TextField.Label>
              <TextField.Control
                type='search'
                value={toolSearch}
                placeholder='Search tools'
                onChange={(event) => {
                  setToolSearch(event.target.value);
                }}
              />
            </TextField.Root>
            {relay.tools.isLoading && <Text size='sm' role='status'>Loading tools…</Text>}
            {!relay.tools.isLoading && !relay.tools.isError && grouped.length === 0 && (
              <Text size='sm' className={styles.Muted}>
                {tools?.length ? 'No tools match your search.' : 'No plugin exposes tools yet.'}
              </Text>
            )}
            {isGlobal && <CatalogToolRows on={config?.enabled ?? false} search={toolSearch} />}
            {grouped.map(([pluginID, group]) => (
              <PluginToolGroup
                key={pluginID}
                pluginID={pluginID}
                pluginName={group.pluginName}
                tools={group.tools}
                scope={scope}
                lender={selectedConnection?.ownerName ?? ''}
                onPluginEnabled={(enabled) => {
                  relay.setPluginEnabled.mutate({ pluginID, enabled }); 
                }}
                onOverride={(rowScope, mcpName, override) => {
                  relay.setToolOverride.mutate({ scope: rowScope, mcpName, override });
                }}
              />
            ))}
          </Card>
        </fieldset>
      </div>
      <div className={formStyles.ActionBar}>
        <span role='status'>{hasDrafts ? 'Unsaved changes' : 'All changes saved'}</span>
        <div className={formStyles.Actions}>
          {hasDrafts && <>
            <Button color='neutral' variant='ghost' onClick={discardDrafts} disabled={savingDraft}>Discard</Button>
            <Button color='brand' variant='soft' onClick={saveDrafts} disabled={savingDraft || !config || relay.config.isFetching} aria-label='Save Changes' aria-busy={savingDraft}>
              {savingDraft ? 'Checking and saving…' : 'Save Changes'}
            </Button>
          </>}
        </div>
      </div>
    </div>
  );
};

type ConnectionControlsProps = {
  connection: McpConnectionPolicyView;
  presetOptions: SelectOption[];
  blockByDefault: boolean;
  globalPreset: string;
  onAccessChange: (access: string) => void;
  onPresetChange: (name: string) => void;
};

const defaultAccessLabel = (connection: McpConnectionPolicyView, blockByDefault: boolean) => {
  if (connection.inheritedBlockedBy.length > 0) {
    return 'Default (blocked by a saved rule)';
  }

  if (connection.access === '' && !connection.effectiveAccess && !blockByDefault) {
    return 'Default (blocked)';
  }

  return `Inherit default (${blockByDefault ? 'blocked' : 'allowed'})`;
};

const ConnectionControls: React.FC<ConnectionControlsProps> = ({
  connection,
  presetOptions,
  blockByDefault,
  globalPreset,
  onAccessChange,
  onPresetChange,
}) => (
  <>
    <PolicySelect
      ariaLabel='Connection access'
      value={connection.access}
      options={[
        // A borrowed connection is reached only on an explicit allowance under its owner: it has no default to inherit.
        connection.ownerID === ''
          ? { value: '', label: defaultAccessLabel(connection, blockByDefault) }
          : { value: '', label: 'Not allowed yet' },
        { value: 'allowed', label: 'Allowed' },
        { value: 'blocked', label: 'Blocked' },
      ]}
      onChange={onAccessChange}
    />
    <PolicySelect
      ariaLabel='Connection preset'
      value={connection.preset === '' ? INHERIT_PRESET : connection.preset}
      options={[
        {
          value: INHERIT_PRESET,
          label: connection.effectivePreset === 'none' && globalPreset !== 'none' && connection.inheritedFrom.length > 0
            ? 'Inherit (none, by a saved rule)'
            : 'Inherit global',
        },
        ...presetOptions,
      ]}
      onChange={onPresetChange}
    />
  </>
);

// What a plugin names is drawn apart from the sentence around it, so that it cannot read as part of what Omniview says.
const Named: React.FC<{ name: string }> = ({ name }) => <code className={styles.Named}>{name}</code>;

const Names: React.FC<{ ids: string[] }> = ({ ids }) => (
  <>
    {ids.map((id, index) => (
      <React.Fragment key={id}>
        {index > 0 && ', '}
        <Named name={id} />
      </React.Fragment>
    ))}
  </>
);

// An id that the connection does not claim itself may be another connection's: the two then only share an earlier one.
const relationTo = (claimed: boolean) => (claimed ? 'this connection had that id before' : 'it shares an earlier id with this connection');

/**
 * Why agents are kept out of a connection, a sentence to a line, and what the person can do about it. `choose` is the word on
 * the control that does it.
 */
const blockNotes = (connection: McpConnectionPolicyView, choose: 'Allow' | 'Allowed'): React.ReactNode[] => {
  const { access, blockedFrom, blockSavedFor, inheritedBlockedBy, inheritedUnmatched } = connection;
  if (access === 'blocked' && !connection.reasonsTold) {
    return ['This connection is blocked.'];
  }

  const notes: React.ReactNode[] = [];
  const byApp = access === 'blocked' && blockedFrom !== '';
  if (byApp) {
    notes.push(<><Named name={blockedFrom} /> was blocked, and {relationTo(connection.blockedFromClaimed)}, so it is still blocked. Choose {choose} to open it.</>);
  } else if (access === 'blocked') {
    notes.push(blockSavedFor.length === 0
      ? 'You blocked this connection.'
      : <>You blocked this connection. The block is also saved for <Names ids={blockSavedFor} />, so Default leaves it blocked.</>);
  }

  const rules = inheritedBlockedBy.filter((id) => !byApp || id !== blockedFrom);
  const former = rules.filter((id) => !inheritedUnmatched.includes(id));
  const unmatched = rules.filter((id) => inheritedUnmatched.includes(id));
  if (former.length > 0) {
    const one = former.length === 1;
    const reach = access === 'allowed'
      ? ', after you allowed it.'
      : `. Every connection that had ${one ? 'this id is blocked by it' : 'these ids is blocked by them'}, unless you allowed it.`;
    notes.push(<>Agents are blocked from this connection by {one ? 'a rule' : 'rules'} saved for <Names ids={former} />{reach}</>);
  }

  if (unmatched.length > 0) {
    const which = unmatched.length === 1 ? 'a saved rule that matches' : 'saved rules that match';
    notes.push(<>Agents are blocked from this connection by {which} no listed connection: <Names ids={unmatched} />.</>);
  }

  if (rules.length > 0 && access === '') {
    notes.push(`Choose ${choose} to lift ${rules.length === 1 ? 'it' : 'them'}; Default leaves it blocked.`);
  }

  return notes;
};

/** What saved rules restrict without keeping agents out, and what a block made now would also block. */
const restrictionNotes = (connection: McpConnectionPolicyView): React.ReactNode[] => {
  const { preset, noneFrom, noneSavedFor, inheritedFrom, inheritedBlockedBy, blockAlsoBlocks } = connection;
  const notes: React.ReactNode[] = [];
  if (preset === 'none' && noneFrom !== '') {
    notes.push(<><Named name={noneFrom} /> was set to None, and {relationTo(connection.noneFromClaimed)}, so it is None too. Choose another preset to lift it.</>);
  } else if (preset === 'none' && noneSavedFor.length > 0) {
    notes.push(<>The preset None is also saved for <Names ids={noneSavedFor} />.</>);
  }

  const restricting = inheritedFrom.filter((id) => !inheritedBlockedBy.includes(id) && id !== noneFrom);
  if (restricting.length > 0) {
    notes.push(<>Rules saved for <Names ids={restricting} /> also restrict what agents may do on this connection.</>);
  }

  // Said of a connection that agents reach only: of a blocked one it would read as one more block.
  if (connection.effectiveAccess && blockAlsoBlocks.length > 0) {
    const one = blockAlsoBlocks.length === 1;
    notes.push(<>If you block this connection, its earlier {one ? 'id' : 'ids'} <Names ids={blockAlsoBlocks} /> {one ? 'is' : 'are'} blocked too.</>);
  }

  return notes;
};

const Notes: React.FC<{ notes: React.ReactNode[] }> = ({ notes }) => (
  <>
    {notes.map((note, index) => (
      // The sentences of one connection keep their order and hold no state.
      <p key={index} data-note className={styles.Note}>{note}</p>
    ))}
  </>
);

/**
 * What the saved rules of other ids do to a connection, as the host worked it out. No choice made here loosens a rule
 * saved under an earlier id, and the text says so.
 */
const SavedRuleNotes: React.FC<{ connection: McpConnectionPolicyView; onAllowAgain: () => void }> = ({ connection, onAllowAgain }) => (
  <>
    <Notes notes={[...blockNotes(connection, 'Allowed'), ...restrictionNotes(connection)]} />
    {connection.inheritedBlockedBy.length > 0 && connection.access === 'allowed' && (
      <Button color='neutral' variant='soft' size='sm' onClick={onAllowAgain}>Allow again</Button>
    )}
  </>
);

type BlockedConnectionsProps = {
  connections: McpConnectionPolicyView[];
  titleOf: (connection: McpConnectionPolicyView) => string;
  onAllow: (connection: McpConnectionPolicyView) => void;
};

const BlockedConnections: React.FC<BlockedConnectionsProps> = ({ connections, titleOf, onAllow }) => (
  <section aria-label='Blocked connections' className={styles.Notes}>
    <Text size='sm' weight='semibold'>Blocked connections</Text>
    {connections.map((connection) => {
      const title = titleOf(connection);
      return (
        <div key={`${connection.pluginID}\u0000${connection.connectionID}`}>
          <div className={styles.Row}>
            <Text size='sm'>{title}</Text>
            <Button
              color='neutral'
              variant='soft'
              size='sm'
              aria-label={`Allow ${title}`}
              onClick={() => {
                onAllow(connection);
              }}
            >
              Allow
            </Button>
          </div>
          <Notes notes={blockNotes(connection, 'Allow')} />
        </div>
      );
    })}
  </section>
);

type GoneRulesProps = {
  rules: McpConnectionPolicyView[];
  /** Whether one of them still restricts a listed connection. */
  restricting: boolean;
  onRemove: (rule: McpConnectionPolicyView) => void;
};

const GoneRules: React.FC<GoneRulesProps> = ({ rules, restricting, onRemove }) => (
  <>
    <Text size='sm'>{`Rules of connections that are no longer listed.${restricting ? ' They can still restrict other connections.' : ''}`}</Text>
    {rules.map((rule) => {
      const name = `${rule.pluginName} · ${rule.connectionName}`;
      const title = <>{rule.pluginName} · <Named name={rule.connectionName} /></>;
      const saved = rule.access || (rule.preset ? `preset ${rule.preset}` : 'tool settings');
      const from = rule.blockedFrom || rule.noneFrom;
      return (
        <div key={`${rule.pluginID}\u0000${rule.connectionID}`} data-gone={rule.connectionID} className={styles.Row}>
          <Text size='sm'>
            {title}: {saved}
            {from !== '' && <> (saved by the app because of <Named name={from} />)</>}
          </Text>
          <Button
            color='neutral'
            variant='ghost'
            size='sm'
            aria-label={`Remove the rule of ${name}`}
            onClick={() => {
              onRemove(rule); 
            }}
          >
            Remove
          </Button>
        </div>
      );
    })}
  </>
);

type PluginToolGroupProps = {
  pluginID: string;
  pluginName: string;
  tools: McpToolView[];
  scope: McpScope;
  /** The name of the plugin that lends the scope's connection; empty for a connection of the plugin's own. */
  lender: string;
  onPluginEnabled: (enabled: boolean) => void;
  onOverride: (scope: McpScope, mcpName: string, override: { enabled: boolean | null; confirm: boolean | null }) => void;
};

// The tools of the agents' catalog are no rows of the policy, so nobody switches one: they are on while AI Tools is, and
// each call is judged by the policy of the tool that it runs.
const CATALOG_TOOLS = [
  'omniview_tools_search', 'omniview_tools_describe', 'omniview_tools_call_read', 'omniview_tools_call', 'omniview_connections',
];

const CatalogToolRows: React.FC<{ on: boolean; search: string }> = ({ on, search }) => {
  const wanted = search.trim().toLowerCase();
  const shown = CATALOG_TOOLS.filter((name) => name.includes(wanted));
  if (shown.length === 0) {
    return null;
  }

  return (
    <div className={styles.PluginGroup} role='group' aria-label='Omniview catalog'>
      <div className={styles.PluginHeader}>
        <Text size='sm' weight='semibold'>Omniview catalog</Text>
        <Text size='xs' className={styles.Muted}>On with AI Tools</Text>
      </div>
      {shown.map((name) => (
        <div key={name} className={styles.ToolRow}>
          <Text size='sm' className={styles.ToolName}>{name}</Text>
          <Switch size='sm' checked={on} disabled aria-label={`${name} is on with AI Tools`} />
        </div>
      ))}
    </div>
  );
};

const PluginToolGroup: React.FC<PluginToolGroupProps> = ({
  pluginID,
  pluginName,
  tools,
  scope,
  lender,
  onPluginEnabled,
  onOverride,
}) => {
  const pluginDisabled = tools.some((t) => t.enabledSource === 'plugin-disabled');
  return (
    <div className={styles.PluginGroup} role='group' aria-label={pluginName}>
      <div className={styles.PluginHeader}>
        <Text size='sm' weight='semibold'>{pluginName}</Text>
        {scope.pluginID === '' && (
          <div className={styles.Status}>
            <Text size='xs' className={styles.Muted}>Plugin tools</Text>
            <Switch
              size='sm'
              checked={!pluginDisabled}
              onCheckedChange={onPluginEnabled}
              aria-label={`Enable ${pluginName} tools`}
            />
          </div>
        )}
      </div>
      {tools.map((tool) => (
        <ToolRow
          key={`${tool.pluginID}\u0000${tool.connectionID}\u0000${tool.mcpName}`}
          tool={tool}
          pluginID={pluginID}
          lender={lender}
          onOverride={(mcpName, override) => {
            onOverride(scope, mcpName, override);
          }}
        />
      ))}
    </div>
  );
};

type ToolRowProps = {
  tool: McpToolView;
  pluginID: string;
  lender: string;
  onOverride: (mcpName: string, override: { enabled: boolean | null; confirm: boolean | null }) => void;
};

const ToolRow: React.FC<ToolRowProps> = ({ tool, lender, onOverride }) => {
  const controlsDisabled = tool.status !== 'ok';
  const mandatoryConsent = tool.confirmSource === 'required';
  const showResourceTitle = /^resource_[a-f0-9]{64}$/.test(tool.mcpName) && tool.title;
  const statusLabel: Record<string, string> = {
    conflict: 'name conflict',
    'invalid-name': 'invalid name',
    'invalid-schema': 'invalid schema',
  };
  return (
    <div className={styles.ToolRow}>
      <div className={styles.ToolInfo}>
        <Text size='sm' className={styles.ToolName}>{showResourceTitle || tool.mcpName}</Text>
        {showResourceTitle && <Text size='xs' className={styles.Muted}>MCP name: {tool.mcpName}</Text>}
        {tool.description && <Text size='xs' className={styles.Muted}>{tool.description}</Text>}
        <Text size='xs'>Policy: {tool.enabled ? 'enabled' : 'disabled'} ({tool.enabledSource}); tool consent {mandatoryConsent ? 'always required' : `${tool.confirm ? 'required' : 'not required'} (${tool.confirmSource})`}</Text>
        <Text size='xs'>Route: {tool.connectionID || (tool.scope === 'connection' ? 'connection (not bound)' : 'plugin')} · {tool.ready ? 'ready' : 'not ready'} · {tool.listed ? 'advertised' : 'not advertised'}</Text>
        <div className={styles.Chips}>
          {tool.status !== 'ok' && (
            <Chip variant='soft' color='danger' size='xs'>{statusLabel[tool.status] ?? tool.status}</Chip>
          )}
          {tool.readOnly && <Chip variant='soft' color='success' size='xs'>read-only hint</Chip>}
          {tool.destructive && <Chip variant='soft' color='danger' size='xs'>destructive hint</Chip>}
          {tool.scope === 'connection' && <Chip variant='outline' color='neutral' size='xs'>connection</Chip>}
          {tool.builtIn && <Chip variant='outline' color='neutral' size='xs'>built-in</Chip>}
        </div>
      </div>
      <div className={styles.ToolControl}>
        <div className={styles.Status}>
          <Text size='xs' className={styles.Muted}>Enabled</Text>
          <Switch
            size='sm'
            checked={tool.enabled}
            disabled={controlsDisabled || tool.enabledSource === 'plugin-disabled' || tool.enabledSource === 'connection-blocked' || tool.enabledSource === 'connection-not-allowed' || tool.enabledSource === 'graph-reads-off'}
            aria-label={`Enable ${tool.mcpName}`}
            onCheckedChange={(checked) => {
              onOverride(tool.mcpName, { enabled: checked, confirm: tool.overrideConfirm ?? null });
            }}
          />
        </div>
        {tool.overrideEnabled !== null && tool.overrideEnabled !== undefined && (
          <button
            type='button'
            className={styles.ResetLink}
            onClick={() => {
              onOverride(tool.mcpName, { enabled: null, confirm: tool.overrideConfirm ?? null }); 
            }}
          >
            overridden · reset
          </button>
        )}
        {tool.enabledSource === 'connection-blocked' && (
          <Text size='xs' className={styles.Muted}>connection blocked</Text>
        )}
        {tool.enabledSource === 'connection-not-allowed' && (
          <Text size='xs' className={styles.Muted}>{`not allowed yet: allow this connection for ${lender}`}</Text>
        )}
        {tool.enabledSource === 'plugin-disabled' && (
          <Text size='xs' className={styles.Muted}>plugin disabled</Text>
        )}
      </div>
      <div className={styles.ToolControl}>
        <div className={styles.Status}>
          <Text size='xs' className={styles.Muted}>Confirm</Text>
          <Switch
            size='sm'
            checked={tool.confirm}
            disabled={controlsDisabled || tool.builtIn || mandatoryConsent}
            aria-label={`Confirm ${tool.mcpName}`}
            onCheckedChange={(checked) => {
              onOverride(tool.mcpName, { enabled: tool.overrideEnabled ?? null, confirm: checked });
            }}
          />
        </div>
        {tool.overrideConfirm !== null && tool.overrideConfirm !== undefined && (
          <button
            type='button'
            className={styles.ResetLink}
            aria-label={`Reset confirmation override for ${tool.mcpName}`}
            onClick={() => {
              onOverride(tool.mcpName, { enabled: tool.overrideEnabled ?? null, confirm: null }); 
            }}
          >
            overridden · reset
          </button>
        )}
        {tool.confirmSource === 'global-override' && (
          <Text size='xs' className={styles.Muted}>global override</Text>
        )}
      </div>
    </div>
  );
};

export default AiToolsSettingsPage;
