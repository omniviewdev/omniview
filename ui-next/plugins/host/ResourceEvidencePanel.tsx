import { Button, Chip, DataTable, Icon, IconButton, KeyValue, Notice, SectionCard, SegmentedControl, Stack, Text, type DataTableColumn } from '@omniviewdev/kit';
import { useLayoutEffect, useMemo, useState, useSyncExternalStore, type ReactNode } from 'react';
import { AuditLogSettings } from './AuditLogSettings';
import styles from './AuditLogSettings.module.css';
import type { PlaceTerms } from './detailScope';
import { createEvidenceRead, type EvidenceResult, type EvidenceRow, type EvidenceSubject, type EvidenceWindow } from './resourceEvidence';

const RANGES = [
  { value: '15', label: '15 minutes' },
  { value: '60', label: '1 hour' },
  { value: '1440', label: '24 hours' },
] as const;

const utc = (value: string) => value.slice(0, 19).replace('T', ' ');

function refusal(state: string): string {
  switch (state) {
    case 'disabled': return 'No audit source is connected for this scope.';
    case 'unsupported': return 'Evidence is not available for this connection.';
    case 'denied': return 'Evidence access not granted';
    case 'resetRequired': return 'This search is no longer authorized. Start a new read.';
    case 'invalid': return 'This resource or time range is not supported.';
    case 'busy': return 'The evidence service is busy. Try again.';
    default: return 'Evidence could not be read.';
  }
}

function outcomeOf({ outcome }: EvidenceRow): string {
  switch (outcome) {
    case 'allowed': return 'Allowed';
    case 'denied': return 'Denied';
    case 'failed': return 'Failed';
    case 'succeeded': return 'Succeeded';
    default: return 'Outcome unknown';
  }
}

function matchOf({ match }: EvidenceRow): string {
  switch (match) {
    case 'address': return 'Same address only';
    case 'incarnation': return 'Exact resource instance';
    default: return 'Match unknown';
  }
}

const BASE_COLUMNS: ReadonlyArray<DataTableColumn<EvidenceRow>> = [
  { id: 'time', header: 'Time (UTC)', fit: 'fixed', width: 155, cell: row => row.time ? <time dateTime={row.time}>{utc(row.time)}</time> : 'Unknown' },
  { id: 'action', header: 'Action', fit: 'flex', text: row => row.action, cell: row => row.action || 'Unknown' },
  { id: 'stage', header: 'Stage', fit: 'flex', text: row => row.stage, cell: row => row.stage || 'Unknown' },
  { id: 'outcome', header: 'Outcome', fit: 'flex', text: outcomeOf, cell: row => <Chip size="small" tone={row.outcome === 'denied' || row.outcome === 'failed' ? 'error' : row.outcome === 'succeeded' || row.outcome === 'allowed' ? 'success' : 'muted'}>{outcomeOf(row)}</Chip> },
  { id: 'match', header: 'Resource match', fit: 'flex', text: matchOf, cell: matchOf },
];

function EvidenceRecords({ rows, next }: { readonly rows: readonly EvidenceRow[]; readonly next: ReactNode }) {
  const [picked, select] = useState<EvidenceRow>();
  const selected = picked && rows.includes(picked) ? picked : undefined;
  if (picked !== selected) {
    select(undefined);
  }

  const columns = useMemo<ReadonlyArray<DataTableColumn<EvidenceRow>>>(() => [
    ...BASE_COLUMNS,
    { id: 'inspect', header: 'Inspect evidence', fit: 'fixed', width: 40, hideHeader: true, cell: row => (
      <IconButton icon={selected === row ? 'chevron-up' : 'chevron-down'} variant="ghost" size="row" pressed={selected === row}
        label={`Inspect audit record: ${row.action || 'unknown action'}${row.time ? `, ${utc(row.time)} UTC` : ''}`} onClick={() => {
          select(selected === row ? undefined : row);
        }} />
    ) },
  ], [selected]);
  return (
    <Stack gap={12}>
      <SectionCard title="Returned records" count={rows.length} actions={next}>
        <DataTable label="Returned evidence records" rows={rows} columns={columns} getRowKey={row => row.key} rowsAreImmutable maxHeight={304} />
      </SectionCard>
      {selected && (
        <SectionCard title="Evidence receipt" pad>
          <Stack gap={8}>
            <KeyValue rows={[
              { label: 'Time (UTC)', value: selected.time || 'Unknown' },
              { label: 'Action', value: selected.action || 'Unknown' },
              { label: 'Stage', value: selected.stage || 'Unknown' },
              { label: 'Outcome', value: outcomeOf(selected) },
              { label: 'Resource match', value: matchOf(selected) },
              ...(selected.actors?.length ? selected.actors.map(actor => ({
                label: actor.role || 'Actor role unknown', value: `${actor.subject || 'Unknown subject'} · ${actor.realm || 'Unknown identity realm'}`,
              })) : [{ label: 'Recorded actor', value: 'Unknown' }]),
            ]} />
            <Text tone="muted" variant="caption">A logged request does not prove a change to the resource.</Text>
          </Stack>
        </SectionCard>
      )}
    </Stack>
  );
}

function coverageOf(coverage: string | undefined): string {
  switch (coverage) {
    case 'attested': return 'Coverage attested';
    case 'partial': return 'Coverage partial';
    case undefined:
    default: return 'Coverage unknown';
  }
}

function continuityOf(continuity: string | undefined): string {
  switch (continuity) {
    case 'restored': return 'Source restored';
    case 'unverified': return 'Continuity unverified';
    case undefined:
    default: return 'Continuity unknown';
  }
}

function Page({ result, from, to, onNext }: { readonly result: EvidenceResult; readonly from: string; readonly to: string; readonly onNext: () => void }) {
  const { coverage, continuity, cursor, rows } = result;
  const next = cursor ? <Button size="row" variant="ghost" icon="chevron-right" onClick={onNext}>Read next page</Button> : undefined;
  return (
    <Stack gap={12}>
      <div className={styles.lane} role="status">
        <Chip size="small" icon={coverage === 'attested' ? 'shield-check' : 'info'} tone={coverage === 'attested' ? 'success' : 'warning'}>{coverageOf(coverage)}</Chip>
        <Chip size="small" tone="muted">{continuityOf(continuity)}</Chip>
        <Text tone="muted" variant="caption"><time dateTime={from}>{utc(from)}</time> – <time dateTime={to}>{utc(to)}</time> UTC (end excluded)</Text>
      </div>
      {rows?.length ? <EvidenceRecords rows={rows} next={next} /> : (
        <Stack align="start" gap={8}>
          <Text as="p">{coverage === 'attested' && !cursor ? 'No evidence matched this page.' : 'No records returned. Activity may still have occurred.'}</Text>
          {next}
        </Stack>
      )}
    </Stack>
  );
}

export function ResourceEvidencePanel({ client, subject, generation, resourceKind, place }: {
  readonly client: EvidenceWindow;
  readonly subject: EvidenceSubject;
  readonly generation: string | undefined;
  readonly resourceKind: string;
  readonly place: () => PlaceTerms | undefined;
}) {
  const [model] = useState(() => createEvidenceRead(client));
  const [range, setRange] = useState<typeof RANGES[number]['value']>('60');
  const state = useSyncExternalStore(model.subscribe, model.getSnapshot);
  // Leaving the tab, including a hidden keep-alive, retires the view and its host-side grant.
  useLayoutEffect(() => model.clear, [model]);
  const reading = state.kind === 'reading';
  return (
    <Stack gap={12}>
      {client.auditLogs !== undefined && <AuditLogSettings client={client.auditLogs} location={{ pluginID: subject.pluginID, connectionID: subject.connectionID, generation, place, observed: { reference: subject.reference, kind: resourceKind } }} onChanged={model.clear} />}
      <SectionCard title="Audit records">
        <Stack gap={8}>
          <div className={styles.summary}>
            <SegmentedControl label="Evidence time range" options={RANGES} value={range} onValueChange={value => {
              setRange(value);
              model.clear();
            }} />
            <Button variant="primary" size="compact" icon="search" busy={reading} disabledReason={reading ? 'An evidence read is in progress.' : undefined} onClick={() => {
              model.read(subject, Number(range), place());
            }}>Read evidence</Button>
            {reading && <Button size="compact" variant="ghost" onClick={model.cancel}>Cancel read</Button>}
            {state.kind === 'ready' && <Button size="compact" variant="ghost" onClick={() => {
              model.clear(); 
            }}>Clear results</Button>}
          </div>
          {state.kind === 'idle' && (
            <div className={styles.lane}>
              <Icon name="lock" size={12} />
              <Text tone="muted" variant="caption">Approval required · Results clear after one minute or when you leave.</Text>
            </div>
          )}
          {reading && <div role="status"><Text tone="muted" variant="caption">Reading evidence…</Text></div>}
          {state.kind === 'refused' && <Notice live="status" tone="warning" title={refusal(state.state)}>Coverage unknown</Notice>}
          {state.kind === 'failed' && <Notice live="status" tone="warning" title="Evidence could not be read.">Coverage unknown</Notice>}
          {state.kind === 'disconnected' && <Notice live="status" tone="warning" title="Evidence requires an active connection.">Coverage unknown</Notice>}
          {state.kind === 'changed' && <div role="status"><Text tone="muted">Evidence cleared because access or scope changed.</Text></div>}
          {state.kind === 'expired' && <div role="status"><Text tone="muted">Evidence view expired. Start a new read.</Text></div>}
          {state.kind === 'cancelled' && <div role="status"><Text tone="muted">Evidence read cancelled.</Text></div>}
        </Stack>
      </SectionCard>
      {state.kind === 'ready' && <Page result={state.result} from={state.range.from} to={state.range.to} onNext={model.next} />}
    </Stack>
  );
}
