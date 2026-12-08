import { EmptyState, InspectorPanel, KeyValue, ListRows, MissingValue, SectionCard, Status, compactAge, useAge, type InspectorPanelRow, type KeyValueRow, type ListRow, type PageHeaderState } from '@omniviewdev/kit';
import { capWords, failureWords } from './core/leases';
import { stampOf } from './core/text';
import type { Face, Row } from './core/types';
import { PAGE } from './core/words';
import styles from './CredentialsPage.module.css';
import { tileOf } from './look';
import type { CredentialsStore } from './store';

// The detail of the credential on screen, as the quick-view panel of the window's other pages: its glyph, name and state at the top, its facts, and under them the sections of what it is: where its lease stands and which connections use it. Metadata only,
// whatever the credential is: the host's service answers none of what a credential holds, and nothing here asks for it. Nothing here changes a credential in this slice.

const statusOf = (face: Face): PageHeaderState => (face.role === 'progress' ? { role: 'progress', label: face.word } : { role: face.role, label: face.word });

/** When a lease ends, as the page's one age clock reads it, with the exact instant. The state's word is the host's and is not computed from this. */
function Expiry({ at }: { readonly at: number }) {
  const age = useAge(at, compactAge);
  return (
    <>
      <span data-cu-part="expiry">{age.startsWith('in ') ? age : `${age} ago`}</span> <span className={styles.muted}>{stampOf(at)}</span>
    </>
  );
}

/** What the credential is, one value to a label: only what is known. */
function factsOf(row: Row): readonly InspectorPanelRow[] {
  const facts: InspectorPanelRow[] = [{ label: 'Plugin', value: row.pluginRunning ? row.pluginName : `${row.pluginName} (stopped)` }];
  if (row.form === 'credential') {
    facts.push({ label: 'Kind', value: row.kindWord });
  }

  if (row.id !== '') {
    facts.push({ label: 'Id', value: row.id, mono: true });
  }

  if (row.created !== undefined) {
    facts.push({ label: 'Created', value: stampOf(row.created) });
  }

  if (row.updated !== undefined) {
    facts.push({ label: 'Updated', value: stampOf(row.updated) });
  }

  if (row.form === 'credential' && row.kind === 'stored') {
    facts.push({ label: 'Revision', value: String(row.revision) });
  }

  return facts;
}

/** Where the lease of an issued credential stands: the state, when it ends, how the last attempt failed, and what it is made of. Each is the host's fixed word or a plain text of the issuer's declarations. */
function Lease({ row }: { readonly row: Row }) {
  const { issued } = row;
  if (issued === undefined || row.form !== 'credential') {
    return null;
  }

  const { lease } = issued;
  const failure = failureWords(lease.failure);
  const rows: KeyValueRow[] = [
    { label: 'State', value: <Status role={row.face.role}>{row.face.word}</Status> },
    { label: 'Expires', value: lease.expires === undefined ? undefined : <Expiry at={lease.expires} /> },
    { label: 'Last failure', value: failure?.label },
    { label: 'Issuer', value: issued.issuer === '' ? row.issuerName : `${row.issuerName} \u00b7 ${issued.issuer}` },
    { label: 'Candidate', value: issued.candidate, mono: true },
    { label: 'Longest lease', value: capWords(issued.maxLeaseSeconds) },
  ];
  return (
    <SectionCard title="Lease" level={3} pad data-cu-part="lease">
      <KeyValue rows={rows} labelWidth={96} />
    </SectionCard>
  );
}

/** The connections that use the credential, by the name the window knows each by and the slot of the plugin it is bound through. A connection the window does not list says so, and is never named by its key. */
function UsedBy({ row }: { readonly row: Row }) {
  if (row.form === 'problem') {
    return null;
  }

  const rows: readonly ListRow[] = row.usedBy.map((use, index) => ({
    id: `${String(index)}:${use.connection}:${use.slot}`,
    title: use.name,
    ...(use.slot === '' ? {} : { detail: `Slot ${use.slot}` }),
    ...(use.face === undefined ? {} : { meta: <Status role={use.face.role}>{use.face.word}</Status> }),
  }));
  return (
    <SectionCard title="Used by" level={3} pad meta={row.usedBy.length === 0 ? undefined : String(row.usedBy.length)} data-cu-part="used-by">
      {rows.length === 0 ? <MissingValue name="No connection" /> : <ListRows label="Connections that use this credential" rows={rows} />}
    </SectionCard>
  );
}

type DetailProps = { readonly row: Row | undefined; readonly store: Pick<CredentialsStore, 'dismiss' | 'retry'> };

export function Detail({ row, store }: DetailProps) {
  return (
    <aside className={styles.detail} aria-label="Credential details" data-cu-part="detail">
      {row === undefined ? (
        <EmptyState compact icon="key-round" title={PAGE.select.title} hint={PAGE.select.hint} />
      ) : (
        <InspectorPanel
          title={row.label}
          icon={tileOf(row).icon}
          meta={row.form === 'credential' ? (row.typeWord !== '' ? row.typeWord : row.type) : undefined}
          status={statusOf(row.face)}
          rows={factsOf(row)}
          notice={row.attention && row.note !== '' ? { tone: row.face.role === 'error' ? 'error' : 'warning', message: row.note } : undefined}
          primary={
            row.form === 'problem'
              ? {
                label: PAGE.retry,
                onSelect: () => {
                  store.retry(row.plugin);
                },
              }
              : undefined
          }
          onClose={store.dismiss}
        >
          <Lease row={row} />
          <UsedBy row={row} />
        </InspectorPanel>
      )}
    </aside>
  );
}
