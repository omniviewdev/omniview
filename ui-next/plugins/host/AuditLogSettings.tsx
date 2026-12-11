import { Button, Chip, Field, FormActions, Icon, IconButton, KindTile, Line, Notice, SectionCard, Select, Sheet, Stack, Text } from '@omniviewdev/kit';
import { useScopeValues } from '@omniviewdev/runtime';
import { useConnectionReadiness, useResourceTypes, type ResourceReference, type ResourceType } from '@omniviewdev/runtime/ui/v1';
import { useQuery } from '@tanstack/react-query';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { AuditLogConfiguration, AuditLogConnector, AuditLogState } from './auditLogConfiguration';
import styles from './AuditLogSettings.module.css';
import type { PlaceTerms } from './detailScope';

const INPUTS = {
  reader: { icon: 'key-round', tone: 'blue', hint: 'Separate read-only credential file' },
  file: { icon: 'scroll-text', tone: 'teal', hint: 'Existing audit log on disk' },
} as const;
const NO_TYPES: readonly ResourceType[] = [];
const CONNECTION_WIDE = 'Connection-wide';

type SourceChoice = { readonly sourceID: string; readonly sourceLabel: string; readonly connector: AuditLogConnector; readonly look: (typeof INPUTS)[keyof typeof INPUTS] };
type AuditScope = { readonly resourceType: string; readonly scope: string };
type AuditLocation = {
  readonly pluginID: string;
  readonly connectionID: string;
  readonly generation: string | undefined;
  readonly place: () => PlaceTerms | undefined;
  readonly observed?: { readonly reference: ResourceReference; readonly kind: string } | undefined;
};

function connectorChoices(sources: AuditLogState['sources']): readonly SourceChoice[] {
  return sources?.flatMap(source => source.connectors.flatMap(connector => {
    const kind = connector.kind;
    return kind === 'reader' || kind === 'file' ? [{ sourceID: source.id, sourceLabel: source.label, connector, look: INPUTS[kind] }] : [];
  })) ?? [];
}

// An empty scope represents a type with no identity dimension, never all values of a dimension.
function observedScope({ address }: ResourceReference): AuditScope | undefined {
  if (address.scope.length > 1 || address.scope[0]?.value === '') {
    return undefined;
  }

  return { resourceType: address.type, scope: address.scope[0]?.value ?? '' };
}

function canRead(type: ResourceType, value?: string): boolean {
  const dimension = type.identityDimensions[0]?.name;
  return type.capabilities.some(capability =>
    (capability.operation === 'get' || capability.operation === 'enumerate') &&
    capability.scope.every(constraint => constraint.match === 'any' || (
      dimension === constraint.dimension && (value === undefined ? constraint.values.some(id => id !== '') : constraint.values.includes(value))
    )),
  );
}

function typeOptions(catalog: readonly ResourceType[]) {
  const supported = catalog.filter(type => type.displayName !== '' && type.identityDimensions.length <= 1 && canRead(type));
  const counts = new Map<string, number>();
  for (const { displayName } of supported) {
    counts.set(displayName, (counts.get(displayName) ?? 0) + 1);
  }

  return supported.map(type => ({
    type,
    value: type.type,
    label: counts.get(type.displayName) === 1 ? type.displayName : `${type.displayName} (${type.type})`,
  })).sort((a, b) => a.label.localeCompare(b.label));
}

function failureText(state: string): string {
  switch (state) {
    case 'desktopRequired': return 'Choose a file in the desktop app.';
    case 'unavailable': return 'Could not update the source. Check the file and connection.';
    case 'denied': return 'The source or selected scope was not accepted.';
    case 'invalid': return 'The selected file or scope does not match this connection.';
    case 'busy': return 'Another audit log change is in progress.';
    case 'changed': return 'The connection or source changed. Open setup again.';
    case 'unsupported': return 'This source no longer supports audit log setup.';
    default: return 'Audit log settings could not be changed.';
  }
}

function currentScope(state: AuditLogState, catalog: readonly ResourceType[], observed: AuditLocation['observed']): string | undefined {
  const typeIDs = state.activeTypes;
  if (!typeIDs?.length) {
    return undefined;
  }

  const typeName = typeIDs.length === 1
    ? (observed?.reference.address.type === typeIDs[0] ? observed.kind : catalog.find(type => type.type === typeIDs[0])?.displayName) ?? '1 resource type'
    : `${String(typeIDs.length)} resource types`;
  return `${typeName} · ${state.activeScopes?.length ? state.activeScopes.join(', ') : CONNECTION_WIDE}`;
}

type SheetProps = {
  readonly client: AuditLogConfiguration;
  readonly location: AuditLocation;
  readonly state: AuditLogState;
  readonly choices: readonly SourceChoice[];
  readonly catalog: readonly ResourceType[] | undefined;
  readonly catalogFailed: boolean;
  readonly connected: boolean;
  readonly stale: boolean;
  readonly onClose: () => void;
  readonly onApplied: () => void;
  readonly onRefresh: () => void;
};

function ConfigureAuditLogs({ client, location, state, choices, catalog, catalogFailed, connected, stale, onClose, onApplied, onRefresh }: SheetProps) {
  const { pluginID, connectionID, observed, place } = location;
  const route = useMemo(() => ({ connection: connectionID }), [connectionID]);
  const [choice, setChoice] = useState<SourceChoice>();
  const [typeID, setType] = useState('');
  const [value, setScope] = useState('');
  const [busy, setBusy] = useState<'connect' | 'disconnect'>();
  const [failure, setFailure] = useState<string>();
  const pending = useRef<AbortController>(undefined);
  useLayoutEffect(() => () => {
    pending.current?.abort();
    pending.current = undefined;
  }, []);

  const option = choices.find(entry => entry.sourceID === choice?.sourceID && entry.connector.id === choice.connector.id);
  const types = useMemo(() => typeOptions(catalog ?? NO_TYPES), [catalog]);
  const type = types.find(entry => entry.type.type === typeID)?.type;
  const dimension: string | undefined = type?.identityDimensions[0]?.name;
  const label = dimension === undefined ? 'Scope' : dimension.charAt(0).toUpperCase() + dimension.slice(1);
  const { values } = useScopeValues({ pluginID, route, dimension: dimension ?? '', enabled: observed === undefined && connected && dimension !== undefined });
  const scopes = useMemo(() => values.data?.filter(id => id !== '' && type !== undefined && canRead(type, id)).map(id => ({ value: id, label: id })), [values.data, type]);
  const target: AuditScope | undefined = observed !== undefined
    ? observedScope(observed.reference)
    : type === undefined || (dimension !== undefined && !scopes?.some(entry => entry.value === value))
      ? undefined
      : { resourceType: type.type, scope: dimension === undefined ? '' : value };
  // A saved source may be unavailable (for example, its file moved), but it can still be disconnected.
  const source = state.activeSourceID;
  const waiting = busy === undefined ? undefined : 'An audit log change is in progress.';
  const staleReason = stale ? 'Audit log settings changed. Reopen setup.' : undefined;
  const expectedRevision = state.revision ?? '';
  let blocked: string | undefined;
  if (!connected) {
    blocked = 'Open the connection to choose an audit source.';
  } else if (choices.length === 0) {
    blocked = 'No file-based log inputs are available.';
  } else if (observed !== undefined && target === undefined) {
    blocked = 'This resource scope cannot be configured here.';
  } else if (observed === undefined && catalog === undefined) {
    blocked = catalogFailed ? 'Could not load resource types.' : 'Loading resource types…';
  } else if (observed === undefined && types.length === 0) {
    blocked = 'No readable resource types.';
  } else if (option === undefined) {
    blocked = 'Select a log input.';
  } else if (observed === undefined && type === undefined) {
    blocked = 'Select a resource type.';
  } else if (dimension !== undefined && !scopes?.length) {
    blocked = values.isError ? 'Could not load scope values.' : values.isPending ? 'Loading scope values…' : 'No readable scope values.';
  } else if (target === undefined) {
    blocked = `Select one ${label.toLowerCase()}.`;
  }

  async function apply(action: NonNullable<typeof busy>, request: (signal: AbortSignal) => PromiseLike<AuditLogState>) {
    if (pending.current !== undefined) {
      return;
    }

    const at = place();
    if (!at?.current()) {
      setFailure(failureText('changed'));
      return;
    }

    const controller = new AbortController();
    pending.current = controller;
    const stop = at.watch(() => {
      if (!at.current()) {
        controller.abort();
      }
    });
    setBusy(action);
    setFailure(undefined);
    try {
      const result = await request(controller.signal);
      if (pending.current !== controller) {
        return;
      }

      if (!at.current() || controller.signal.aborted) {
        setFailure(failureText('changed'));
      } else if (action === 'connect' ? result.state === 'connected' || result.state === 'saved' : result.state === 'off' || (
        (result.state === 'connected' || result.state === 'saved' || result.state === 'changed') && result.activeSourceID !== undefined && result.activeSourceID !== source
      )) {
        onApplied();
      } else if (result.state !== 'cancelled') {
        setFailure(failureText(result.state));
        if (result.state === 'changed') {
          onRefresh();
        }
      }
    } catch {
      if (pending.current === controller) {
        setFailure(failureText(controller.signal.aborted ? 'changed' : 'failed'));
      }
    } finally {
      stop();
      if (pending.current === controller) {
        pending.current = undefined;
        setBusy(undefined);
      }
    }
  }

  return (
    <Sheet icon="shield-check" size="narrow" title={state.activeSourceID === undefined ? 'Connect audit logs' : 'Manage audit logs'} meta={state.activeLabel} onClose={onClose} closeDisabledReason={waiting} footer={
      <FormActions
        cancel={busy === undefined ? { label: 'Cancel', onSelect: onClose } : undefined}
        secondary={source === undefined ? undefined : [{ label: 'Disconnect', icon: 'unplug', busy: busy === 'disconnect', disabledReason: waiting ?? staleReason, onSelect: () => {
          void apply('disconnect', signal => client.disconnect(pluginID, connectionID, source, expectedRevision, signal));
        } }]}
        primary={{ label: 'Choose file & connect…', icon: 'folder', busy: busy === 'connect', disabledReason: waiting ?? staleReason ?? blocked, onSelect: () => {
          if (option === undefined || target === undefined || stale || blocked !== undefined) {
            return;
          }

          void apply('connect', signal => client.connect({
            pluginID, connectionID, sourceID: option.sourceID, connectorID: option.connector.id, expectedRevision, ...target,
            ...(observed === undefined ? {} : { reference: observed.reference }),
          }, signal));
        } }}
      />
    }>
      <Stack gap={12}>
        {choices.length > 0 && (
          <Stack gap={4}>
            <Text variant="title">Log input</Text>
            <div className={styles.inputs} role="group" aria-label="Log input">
              {choices.map(entry => (
                <button key={JSON.stringify([entry.sourceID, entry.connector.id])} type="button" tabIndex={0} className={styles.input}
                  aria-pressed={entry === option} aria-disabled={waiting === undefined ? undefined : true}
                  onClick={() => {
                    if (waiting === undefined) {
                      setChoice(entry);
                      setFailure(undefined);
                    }
                  }}>
                  <KindTile icon={entry.look.icon} tone={entry.look.tone} size={24} />
                  <span className={styles.inputLabel}>
                    <Text variant="title">{entry.connector.label}</Text>
                    <Text tone="muted" variant="caption">{(state.sources?.length ?? 0) > 1 ? `${entry.sourceLabel} · ` : ''}{entry.look.hint}</Text>
                  </span>
                  {entry === option && <Icon name="circle-check" size={16} />}
                </button>
              ))}
            </div>
          </Stack>
        )}
        {observed !== undefined ? (
          <Stack gap={4}>
            <Text variant="title">Allowed scope</Text>
            <Line gap={8}>
              <Chip icon="box" size="small">{observed.kind}</Chip>
              {target !== undefined && <Chip icon="target" size="small">{target.scope || CONNECTION_WIDE}</Chip>}
            </Line>
          </Stack>
        ) : (
          <Stack gap={8}>
            <Field label="Resource type" layout="stacked">
              <Select value={typeID} options={types} placeholder="Choose a resource type" disabledReason={waiting} onValueChange={next => {
                setType(next);
                setScope('');
                setFailure(undefined);
              }} />
            </Field>
            {dimension === undefined ? (type === undefined ? null : <Line gap={8}><Icon name="target" size={12} /><Text tone="muted" variant="caption">Connection-wide for this type only</Text></Line>) : (
              <Field label={label} layout="stacked">
                <Select value={value} options={scopes ?? []} placeholder={`Choose one ${label.toLowerCase()}`} disabledReason={waiting} onValueChange={next => {
                  setScope(next);
                  setFailure(undefined);
                }} />
              </Field>
            )}
          </Stack>
        )}
        {failure !== undefined ? <Notice live="alert" tone="warning" title={failure} />
          : staleReason !== undefined && waiting === undefined ? <Notice live="status" tone="warning" title={staleReason} />
            : <Text as="p" variant="caption" tone="muted">{waiting ?? blocked ?? (source === undefined ? 'Reads still require approval.' : 'Replaces the current source and scope. Reads still require approval.')}</Text>}
      </Stack>
    </Sheet>
  );
}

export function AuditLogSettings({ client, location, onChanged }: { readonly client: AuditLogConfiguration; readonly location: AuditLocation; readonly onChanged?: () => void }) {
  const { pluginID, connectionID, generation, observed, place } = location;
  const [setup, setSetup] = useState<{ readonly state: AuditLogState; readonly choices: readonly SourceChoice[] }>();
  useLayoutEffect(() => () => {
    setSetup(undefined); 
  }, []);
  const { data, refetch, isError } = useQuery({
    queryKey: ['audit-log-configuration', pluginID, connectionID, generation],
    queryFn: async ({ signal }) => client.state(pluginID, connectionID, signal),
    gcTime: 0,
    retry: false,
  });
  useEffect(() => client.follow(pluginID, () => {
    void refetch(); 
  }), [client, pluginID, refetch]);
  const choices = useMemo(() => connectorChoices(data?.sources), [data?.sources]);
  const route = useMemo(() => ({ connection: connectionID }), [connectionID]);
  const connected = useConnectionReadiness({ pluginID, connectionID }).phase === 'connected';
  const active = data?.state === 'connected';
  const { resourceTypes } = useResourceTypes({ pluginID, route, enabled: connected && (active || (setup !== undefined && observed === undefined)) });
  if (data?.state === 'unsupported') {
    return null;
  }

  const saved = data?.activeSourceID !== undefined;
  const currentInput = choices.find(entry => entry.sourceID === data?.activeSourceID && entry.connector.id === data.activeConnectorID);
  const showInputs = data?.state === 'off' && choices.length > 0;
  const canOpen = saved || showInputs;
  const inactive = data?.state === 'saved';
  const stated = active ? 'Connected' : inactive ? 'Saved · inactive' : data?.state === 'off' ? 'Off' : data === undefined && !isError ? 'Checking…' : 'Unavailable';
  const needsRetry = inactive || stated === 'Unavailable';
  const scope = active ? currentScope(data, resourceTypes.data ?? NO_TYPES, observed) : undefined;
  return (
    <SectionCard title="Audit logs" actions={
      <Stack direction="row" align="center" gap={8}>
        <span role="status"><Chip size="small" tone={active ? 'success' : needsRetry ? 'warning' : 'muted'}>{stated}</Chip></span>
        {saved && needsRetry && <IconButton size="row" icon="refresh" label="Refresh audit log status" onClick={() => {
          void refetch(); 
        }} />}
        {canOpen && data !== undefined ? (
          <Button size="row" icon={saved ? 'settings-2' : 'plug'} disabledReason={saved || connected ? undefined : 'Open the connection first.'} onClick={event => {
            if (!place()?.current()) {
              return;
            }

            event.currentTarget.focus();
            setSetup({ state: data, choices });
          }}>{saved ? 'Manage…' : 'Connect…'}</Button>
        ) : needsRetry ? <Button size="row" variant="ghost" icon="refresh" onClick={() => {
          void refetch(); 
        }}>Retry</Button> : null}
      </Stack>
    }>
      <div className={styles.summary}>
        {showInputs ? (
          <>
            {choices.length > 2 ? <Line gap={4}><Icon name="plug" size={12} /><Text variant="caption">{String(choices.length)} log inputs</Text></Line> : choices.map(entry => (
              <Line key={JSON.stringify([entry.sourceID, entry.connector.id])} gap={4}>
                <KindTile icon={entry.look.icon} tone={entry.look.tone} size={16} />
                <Text variant="caption">{entry.connector.label}</Text>
              </Line>
            ))}
            {!connected && <Text variant="caption" tone="muted">Open the connection first</Text>}
          </>
        ) : (
          <>
            <KindTile icon={currentInput?.look.icon ?? 'shield-check'} tone={active ? currentInput?.look.tone ?? 'teal' : 'neutral'} size={20} />
            {saved && <Text variant="title">{data.activeLabel ?? currentInput?.connector.label ?? 'Saved source'}</Text>}
            <Text variant="caption" tone="muted">{scope ?? (active ? 'Read-only' : saved ? 'Setup needs attention' : data?.state === 'off' ? 'No supported log inputs' : needsRetry ? 'Could not check the source' : 'Checking the source')}</Text>
          </>
        )}
      </div>
      {setup !== undefined && (
        <ConfigureAuditLogs client={client} location={location} state={setup.state} choices={setup.choices} catalog={resourceTypes.data} catalogFailed={resourceTypes.isError} connected={connected}
          stale={data !== undefined && (data.revision ?? '') !== (setup.state.revision ?? '')}
          onClose={() => {
            setSetup(undefined); 
          }} onRefresh={() => {
            void refetch(); 
          }} onApplied={() => {
            setSetup(undefined);
            onChanged?.();
            void refetch();
          }} />
      )}
    </SectionCard>
  );
}
