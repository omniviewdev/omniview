import { useState } from 'react';
import { EmptyState, InspectorPanel, KeyValue, ListRows, MiddleEllipsis, MissingValue, Notice, SectionCard, Status, compactAge, useAge, type KeyValueRow, type ListRow, type PageHeaderState } from '@omniviewdev/kit';
import { capWords } from './core/leases';
import { stampOf } from './core/text';
import type { Face, Row } from './core/types';
import { DELETE, MISSING, PAGE } from './core/words';
import styles from './CredentialsPage.module.css';
import { DeleteDialog } from './DeleteDialog';
import { tileOf } from './look';
import type { CredentialsStore } from './store';

// The detail of the credential on screen, as the quick-view panel of the window's other pages: its glyph, name and state at the top, its facts, and under them the sections of what it is: where its lease stands, which credentials it reads (the inputs of an
// issued credential), and what uses it (the connections bound to it, and the issued credentials that read it). Metadata only, whatever the credential is: the host's service answers none of what a credential holds, and nothing here asks for it. Nothing here
// changes a credential but the Delete of its header, which asks first (`DeleteDialog`).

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

/** What the credential is, one value to a label: only what is known. The id is cut in the middle (its end tells ids apart), and the window's one tooltip says it whole while it is cut. */
function Facts({ row }: { readonly row: Row }) {
  const facts: KeyValueRow[] = [{ label: 'Plugin', value: row.pluginRunning ? row.pluginName : `${row.pluginName} (stopped)` }];
  if (row.form === 'credential') {
    facts.push({ label: 'Kind', value: row.kindWord });
  }

  if (row.id !== '') {
    facts.push({ label: 'Id', value: <MiddleEllipsis>{row.id}</MiddleEllipsis>, mono: true });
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

  return <KeyValue rows={facts} />;
}

/** Where the lease of an issued credential stands: the state, when it ends, how the last attempt failed, and what it is made of. Each is the host's fixed word or a plain text of the issuer's declarations. */
function Lease({ row }: { readonly row: Row }) {
  const { issued } = row;
  if (issued === undefined || row.form !== 'credential') {
    return null;
  }

  const { lease } = issued;
  const rows: KeyValueRow[] = [
    { label: 'State', value: <Status role={row.face.role}>{row.face.word}</Status> },
    { label: 'Expires', value: lease.expires === undefined ? undefined : <Expiry at={lease.expires} /> },
    { label: 'Last failure', value: row.failure?.label },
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

/**
 * A line of a list in the detail: a name, and under it where it stands (the host's word and glyph) and what it is to this credential. The state is on the second line and not at the end of the first: a long name and a long word are cut at their ends
 * by the row's width, and the state is what a person came to read. A line that has a row of its own shows that credential when it is chosen.
 */
function lineOf(id: string, title: string, face: Face | undefined, text: string, key: string, select: (key: string) => void): ListRow {
  const detail = (
    <>
      {face === undefined ? null : <Status role={face.role}>{face.word}</Status>}
      {face !== undefined && text !== '' ? ' \u00b7 ' : null}
      {text}
    </>
  );
  return key === ''
    ? { id, title, detail }
    : {
      id,
      title,
      detail,
      onActivate: () => {
        select(key);
      },
    };
}

/** The credentials an issued credential reads, each by what it is called and where it stands, and the input of the issuer it fills. A credential the page lists is shown by choosing it. */
function Inputs({ row, select }: { readonly row: Row; readonly select: (key: string) => void }) {
  if (row.inputs.length === 0) {
    return null;
  }

  const rows: readonly ListRow[] = row.inputs.map((input, index) => lineOf(`${String(index)}:${input.name}`, input.known === 'missing' ? MISSING.label : input.label, input.face, `Input ${input.name}`, input.key, select));
  return (
    <SectionCard title="Inputs" level={3} pad meta={String(row.inputs.length)} data-cu-part="inputs">
      <ListRows label="Credentials this credential reads" rows={rows} />
    </SectionCard>
  );
}

/** What uses the credential: the connections bound to it, by the name the window knows each by and the slot of the plugin it is bound through, and the issued credentials that read it, by the input they read it through. A connection the window does not list says so, and is never named by its key. */
function UsedBy({ row, select }: { readonly row: Row; readonly select: (key: string) => void }) {
  if (row.form === 'problem') {
    return null;
  }

  const rows: readonly ListRow[] = [
    ...row.usedBy.map((use, index) => lineOf(`c${String(index)}:${use.connection}:${use.slot}`, use.name, use.face, use.slot === '' ? '' : `Slot ${use.slot}`, '', select)),
    ...row.readBy.map((reader, index) => lineOf(`r${String(index)}:${reader.key}:${reader.input}`, reader.label, reader.face, `Input ${reader.input}`, reader.key, select)),
  ];
  // A connection the host refused to start on this credential says why, under the list: the line names the connection, and what the page words of the host's code is the message.
  const refused = row.usedBy.flatMap((use) => (use.refusal === undefined ? [] : [{ use, words: use.refusal }]));
  return (
    <>
      <SectionCard title="Used by" level={3} pad meta={rows.length === 0 ? undefined : String(rows.length)} data-cu-part="used-by">
        {rows.length === 0 ? <MissingValue name="No connection" /> : <ListRows label="What uses this credential" rows={rows} />}
      </SectionCard>
      {refused.map(({ use, words }, index) => (
        <Notice key={`${String(index)}:${use.connection}`} tone="error" title={use.name} data-cu-part="refusal">
          {`${words.label}. ${words.line}`}
        </Notice>
      ))}
    </>
  );
}

type DetailProps = { readonly row: Row | undefined; readonly store: Pick<CredentialsStore, 'dismiss' | 'remove' | 'retry' | 'select'> };

/** A record the host can delete: a credential it can read, and one it cannot (it has an id and nothing more). A binding whose credential is gone, a damaged record of bindings and a plugin's problem are not credentials. */
const deletable = (row: Row): boolean => row.id !== '' && (row.form === 'credential' || row.form === 'unreadable' || row.form === 'damaged');

export function Detail({ row, store }: DetailProps) {
  // The deletion a person is asked to confirm: the key of the row it is on (choosing another puts the dialog away), whether the host is deleting, and why it could not, in words.
  const [asked, setAsked] = useState<string | undefined>(undefined);
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<string | undefined>(undefined);
  const leave = (): void => {
    setAsked(undefined);
    setFailure(undefined);
  };

  const confirm = (target: Row): void => {
    setPending(true);
    void store.remove(target.plugin, target.id).then((why) => {
      setPending(false);
      if (why === undefined) {
        leave();
        store.dismiss();
      } else {
        setFailure(why);
      }
    });
  };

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
          primary={
            row.form === 'problem'
              ? {
                label: PAGE.retry,
                onSelect: () => {
                  store.retry(row.plugin);
                },
              }
              : deletable(row)
                ? {
                  label: DELETE.confirm,
                  onSelect: () => {
                    setAsked(row.key);
                  },
                }
                : undefined
          }
          onClose={store.dismiss}
        >
          <Facts row={row} />
          {row.attention && row.note !== '' ? <Notice tone={row.face.role === 'error' ? 'error' : 'warning'}>{row.note}</Notice> : null}
          <Lease row={row} />
          <Inputs row={row} select={store.select} />
          <UsedBy row={row} select={store.select} />
        </InspectorPanel>
      )}
      {row !== undefined && asked === row.key ? (
        <DeleteDialog
          row={row}
          pending={pending}
          failure={failure}
          onConfirm={() => {
            confirm(row);
          }}
          onCancel={leave}
        />
      ) : null}
    </aside>
  );
}
