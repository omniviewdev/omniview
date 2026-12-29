import { useEffect, useRef, useState, type ReactNode } from 'react';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  BrandMark,
  Button,
  EmptyState,
  IconButton,
  InspectorPanel,
  KeyValue,
  ListRows,
  MiddleEllipsis,
  MissingValue,
  Notice,
  SectionCard,
  compactAge,
  tip,
  useAge,
  type KeyValueRow,
  type ListRow,
} from '@omniviewdev/kit';
import type { BindMode } from './BindSheet';
import { capWords } from './core/leases';
import { localOf, stampOf } from './core/text';
import type { Face, Row, UsedBy as Use } from './core/types';
import { BIND, DELETE, ENTRY, ISSUED, MISSING, PAGE } from './core/words';
import { CredentialState, useCredentialHeader } from './CredentialState';
import styles from './CredentialsPage.module.css';
import { DeleteDialog } from './DeleteDialog';
import type { EntryMode } from './EntrySheet';
import { typeTileOf } from './look';
import { PluginMarkIcon, useMark } from './marks';
import { RevocationCard } from './Revocations';
import type { CredentialsStore, Revocations } from './store';

// The detail of the credential on screen, as the quick-view panel of the window's other pages: the plugin's mark, its name and its state at the top, its actions, and under them the sections of what it is, each titled in the same way: its details (the plugin and
// the type with their marks, the kind, the id and the times), where its lease stands, which credentials it reads (the inputs of an issued credential), and what uses it (the connections bound to it, and the issued credentials that read it). Metadata only,
// whatever the credential is: the host's service answers none of what a credential holds, and nothing here asks for it. Nothing here changes a credential but its actions: Replace values and Rename (the form of `EntrySheet`) and Delete (which asks first:
// `DeleteDialog`); and nothing changes a binding but Bind, and Change and Clear on the line of a connection that uses the credential (the form of `BindSheet`).

/** When a lease ends, as the page's one age clock reads it, with the exact instant. The state's word is the host's and is not computed from this. */
function Expiry({ at }: { readonly at: number }) {
  const age = useAge(at, compactAge);
  return (
    <>
      <span data-cu-part="expiry">{age.startsWith('in ') ? age : `${age} ago`}</span>{' '}
      <span tabIndex={0} data-ov-tip-target="" className={styles.muted} {...tip(stampOf(at))}>
        {localOf(at)}
      </span>
    </>
  );
}

/**
 * What the credential is, one value to a label under the section's title: only what is known. The plugin and the type have their marks before their words (the type's id is its tip, so the title never costs the id); the id is cut in the middle (its end tells
 * ids apart), and the window's one tooltip says it whole while it is cut.
 */
function Facts({ row }: { readonly row: Row }) {
  const mark = useMark(row.plugin);
  const facts: KeyValueRow[] = [
    {
      label: 'Plugin',
      value: (
        <span className={styles.facet}>
          <PluginMarkIcon mark={mark} size={16} data-cu-part="plugin-mark" />
          {row.pluginRunning ? row.pluginName : `${row.pluginName} (stopped)`}
        </span>
      ),
    },
  ];
  if (row.form === 'credential') {
    if (row.typeWord !== '') {
      const tile = typeTileOf(row.type);
      facts.push({
        label: 'Type',
        value: (
          <span className={styles.facet} {...tip(row.type)}>
            <BrandMark
              brand={tile.brand}
              icon={tile.icon}
              tone={tile.tone}
              size={16}
              data-cu-part="type-tile"
            />
            {row.typeWord}
          </span>
        ),
      });
    }

    facts.push({ label: 'Kind', value: row.kindWord });
  }

  if (row.id !== '') {
    facts.push({ label: 'Id', value: <MiddleEllipsis>{row.id}</MiddleEllipsis>, mono: true });
  }

  if (row.created !== undefined) {
    facts.push({
      label: 'Created',
      value: (
        <span tabIndex={0} data-ov-tip-target="" {...tip(stampOf(row.created))}>
          {localOf(row.created)}
        </span>
      ),
    });
  }

  if (row.updated !== undefined) {
    facts.push({
      label: 'Updated',
      value: (
        <span tabIndex={0} data-ov-tip-target="" {...tip(stampOf(row.updated))}>
          {localOf(row.updated)}
        </span>
      ),
    });
  }

  if (row.form === 'credential' && row.kind === 'stored') {
    facts.push({ label: 'Revision', value: String(row.revision) });
  }

  return (
    <SectionCard title="Details" level={3} pad data-cu-part="facts">
      <KeyValue rows={facts} labelWidth={96} />
    </SectionCard>
  );
}

/** Where the lease of an issued credential stands: the state, when it ends, how the last attempt failed, and what it is made of. Each is the host's fixed word or a plain text of the issuer's declarations. */
function Lease({ row }: { readonly row: Row }) {
  const { issued } = row;
  if (issued === undefined || row.form !== 'credential') {
    return null;
  }

  const { lease } = issued;
  const rows: KeyValueRow[] = [
    { label: 'State', value: <CredentialState face={row.face} /> },
    {
      label: 'Expires',
      value: lease.expires === undefined ? undefined : <Expiry at={lease.expires} />,
    },
    { label: 'Last failure', value: row.failure?.label },
    {
      label: 'Issuer',
      value:
        row.issuerTitle === '' ? row.issuerName : `${row.issuerName} \u00b7 ${row.issuerTitle}`,
    },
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
function lineOf(
  id: string,
  title: string,
  face: Face | undefined,
  text: string,
  key: string,
  select: (key: string) => void,
  aside?: ReactNode,
): ListRow {
  const detail = (
    <>
      {face === undefined ? null : <CredentialState face={face} />}
      {face !== undefined && text !== '' ? ' \u00b7 ' : null}
      {text}
    </>
  );
  return key === ''
    ? { id, title, detail, aside }
    : {
        id,
        title,
        detail,
        aside,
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

  const rows: readonly ListRow[] = row.inputs.map((input, index) =>
    lineOf(
      `${String(index)}:${input.name}`,
      input.known === 'missing' ? MISSING.label : input.label,
      input.face,
      `Input ${input.title}`,
      input.key,
      select,
    ),
  );
  return (
    <SectionCard title="Inputs" level={3} pad count={row.inputs.length} data-cu-part="inputs">
      <ListRows label="Credentials this credential reads" rows={rows} />
    </SectionCard>
  );
}

/** What uses the credential: the connections bound to it, by the name the window knows each by and the slot of the plugin it is bound through, and the issued credentials that read it, by the input they read it through. A connection the window does not list says so, and is never named by its key. A connection's line has what a person does with its binding: change the credential, or clear it. */
function UsedBy({
  row,
  select,
  onBind,
}: {
  readonly row: Row;
  readonly select: (key: string) => void;
  readonly onBind: (mode: BindMode) => void;
}) {
  if (row.form === 'problem') {
    return null;
  }

  // A plugin that is not running is asked nothing, and a damaged record of a connection's bindings has no slot to change: it is cleared.
  const asideOf = (use: Use): ReactNode => {
    if (!row.pluginRunning) {
      return undefined;
    }

    const named = (verb: string): string =>
      use.slot === '' ? `${verb} ${use.name}` : `${verb} ${use.name}, slot ${use.slotTitle}`;
    return (
      <>
        {use.slot === '' ? null : (
          <IconButton
            icon="pencil"
            size="row"
            label={named(BIND.change)}
            onClick={(event) => {
              // The sheet gives the focus back to what opened it, which must hold it when it opens: a Mac browser does not focus a button that was pressed.
              event.currentTarget.focus();
              onBind({ kind: 'change', plugin: row.plugin, meta: row.label, use, current: row });
            }}
          />
        )}
        <IconButton
          icon="unplug"
          size="row"
          label={named(BIND.clear.confirm)}
          onClick={(event) => {
            event.currentTarget.focus();
            onBind({ kind: 'clear', plugin: row.plugin, meta: row.label, use, current: row });
          }}
        />
      </>
    );
  };

  const rows: readonly ListRow[] = [
    ...row.usedBy.map((use, index) => ({
      ...lineOf(
        `c${String(index)}:${use.connection}:${use.slot}`,
        use.name,
        use.face,
        [use.lease ?? '', use.slot === '' ? '' : `Slot ${use.slotTitle}`]
          .filter((part) => part !== '')
          .join(' \u00b7 '),
        '',
        select,
        asideOf(use),
      ),
      identity: connectionIdentity({ plugin: row.plugin, key: use.connection, name: use.name }),
    })),
    ...row.readBy.map((reader, index) =>
      lineOf(
        `r${String(index)}:${reader.key}:${reader.input}`,
        reader.label,
        reader.face,
        `Input ${reader.inputTitle}`,
        reader.key,
        select,
      ),
    ),
  ];
  // A connection the host refused to start on this credential says why, under the list: the line names the connection, and what the page words of the host's code is the message.
  const refused = row.usedBy.flatMap((use) =>
    use.refusal === undefined ? [] : [{ use, words: use.refusal }],
  );
  return (
    <>
      <SectionCard
        title="Used by"
        level={3}
        pad
        count={rows.length === 0 ? undefined : rows.length}
        data-cu-part="used-by"
      >
        {rows.length === 0 ? (
          <MissingValue name="No connection" />
        ) : (
          <ListRows label="What uses this credential" rows={rows} />
        )}
      </SectionCard>
      {refused.map(({ use, words }, index) => (
        <Notice
          key={`${String(index)}:${use.connection}`}
          tone="error"
          title={use.name}
          data-cu-part="refusal"
        >
          {`${words.label}. ${words.line}`}
        </Notice>
      ))}
    </>
  );
}

type DetailProps = {
  readonly row: Row | undefined;
  readonly store: Pick<CredentialsStore, 'askAgain' | 'dismiss' | 'remove' | 'retry' | 'select'>;
  /** The leases of the issuers that revoke: what the card of an issued credential draws, and what a delete says it will revoke. */
  readonly revocations: Revocations;
  readonly onEntry: (mode: EntryMode) => void;
  readonly onBind: (mode: BindMode) => void;
  readonly onIssued: () => void;
};

/** A record the host can delete: a credential it can read, and one it cannot (it has an id and nothing more). A binding whose credential is gone, a damaged record of bindings and a plugin's problem are not credentials. */
const deletable = (row: Row): boolean =>
  row.id !== '' &&
  (row.form === 'credential' || row.form === 'unreadable' || row.form === 'damaged');

/** A credential that was entered, which a person may replace the values of and rename; one a plugin issues holds no material and is not renamed here. */
const editable = (row: Row): boolean => row.form === 'credential' && row.kind === 'stored';

/** An issued credential the host stopped asking the issuer for (its lease says it needs attention): a person may ask it to try again, once whatever stopped it was dealt with elsewhere. Not where the credential its input reads was deleted: a recipe keeps its inputs for its life, so asking cannot help (`recreatable`). */
const askable = (row: Row): boolean =>
  row.form === 'credential' &&
  row.kind === 'issued' &&
  row.pluginRunning &&
  row.issued?.lease.state === 'needs-attention' &&
  row.issued.lease.failure !== 'input-gone';

/** An issued credential whose input was deleted: only another recipe can be served, so the fix offered is a new issued credential, where the input is chosen again or entered anew first. */
const recreatable = (row: Row): boolean =>
  row.form === 'credential' &&
  row.kind === 'issued' &&
  row.pluginRunning &&
  row.issued?.lease.failure === 'input-gone';

/** Where the lease of an issued credential stands, as one mark: a refusal of Ask again is about that state, and a lease that moved has made it stale. */
const leaseMark = (row: Row): string =>
  `${row.issued?.lease.state ?? ''}:${row.issued?.lease.failure ?? ''}:${String(row.issued?.lease.expires ?? '')}`;

/** A credential the host can read, of a plugin that runs: a person may bind it to a slot of a connection, an issued one as much as one that was entered. */
const bindable = (row: Row): boolean => row.form === 'credential' && row.pluginRunning;

export function Detail({ row, store, revocations, onEntry, onBind, onIssued }: DetailProps) {
  // The deletion a person is asked to confirm: the key of the row it is on (choosing another puts the dialog away), whether the host is deleting, and why it could not, in words.
  const [asked, setAsked] = useState<string | undefined>(undefined);
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<string | undefined>(undefined);
  const leave = (): void => {
    setAsked(undefined);
    setFailure(undefined);
  };

  // The host's refusal of Ask again, which has no sheet to be said in: it is said under the actions, where the button was pressed, for the credential it was pressed on and while its lease stands as it did. Pressing again puts it away.
  const [refusal, setRefusal] = useState<
    { readonly key: string; readonly mark: string; readonly text: string } | undefined
  >(undefined);

  // Choosing a credential from the detail's own lists (an input, an issued credential that reads this one) replaces the detail, and the control that was chosen goes with it: the focus moves to the detail, which has a name, so that a keyboard user is not left on nothing.
  const detailRef = useRef<HTMLElement>(null);
  const followed = useRef(false);
  const follow = (key: string): void => {
    followed.current = true;
    store.select(key);
  };

  const shown = row?.key;
  useEffect(() => {
    if (followed.current) {
      followed.current = false;
      detailRef.current?.focus();
    }
  }, [shown]);

  const mark = useMark(row?.plugin ?? '');
  const status = useCredentialHeader(row?.face);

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
    <aside
      ref={detailRef}
      tabIndex={-1}
      className={styles.detail}
      data-ov-area="content"
      aria-label="Credential details"
      data-cu-part="detail"
    >
      {row === undefined ? (
        <EmptyState compact icon="key-round" title={PAGE.select.title} hint={PAGE.select.hint} />
      ) : (
        <InspectorPanel
          title={row.label}
          lead={<PluginMarkIcon mark={mark} size={20} data-cu-part="plugin-mark" />}
          status={status}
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
          {bindable(row) || askable(row) || recreatable(row) || editable(row) || deletable(row) ? (
            <div
              role="group"
              aria-label="Actions"
              className={styles.actions}
              data-cu-part="actions"
            >
              {bindable(row) ? (
                <Button
                  size="compact"
                  onClick={(event) => {
                    event.currentTarget.focus();
                    onBind({ kind: 'bind', row });
                  }}
                >
                  {BIND.open}
                </Button>
              ) : null}
              {askable(row) ? (
                <Button
                  size="compact"
                  onClick={() => {
                    const { key, plugin, id } = row;
                    const mark = leaseMark(row);
                    setRefusal(undefined);
                    void store.askAgain(plugin, id).then((why) => {
                      if (why !== undefined) {
                        setRefusal({ key, mark, text: why });
                      }
                    });
                  }}
                >
                  {ISSUED.again}
                </Button>
              ) : null}
              {recreatable(row) ? (
                <Button
                  size="compact"
                  onClick={(event) => {
                    // The sheet gives the focus back to what opened it, which must hold it when it opens: a Mac browser does not focus a button that was pressed.
                    event.currentTarget.focus();
                    onIssued();
                  }}
                >
                  {ISSUED.open}
                </Button>
              ) : null}
              {editable(row) ? (
                <Button
                  size="compact"
                  onClick={() => {
                    onEntry({ kind: 'replace', row });
                  }}
                >
                  {ENTRY.replace.title}
                </Button>
              ) : null}
              {editable(row) ? (
                <Button
                  size="compact"
                  onClick={() => {
                    onEntry({ kind: 'rename', row });
                  }}
                >
                  {ENTRY.rename.title}
                </Button>
              ) : null}
              {deletable(row) ? (
                <Button
                  size="compact"
                  tone="danger"
                  data-cu-part="delete-action"
                  onClick={() => {
                    setAsked(row.key);
                  }}
                >
                  {DELETE.confirm}
                </Button>
              ) : null}
            </div>
          ) : null}
          {refusal?.key === row.key && refusal.mark === leaseMark(row) ? (
            <Notice
              tone="error"
              title={ISSUED.outcome.refused.again}
              live="alert"
              data-cu-part="ask-refused"
            >
              {refusal.text}
            </Notice>
          ) : null}
          <Facts row={row} />
          {row.attention && row.note !== '' ? (
            <Notice tone={row.face.role === 'error' ? 'error' : 'warning'}>{row.note}</Notice>
          ) : null}
          {row.failure !== undefined && row.note !== row.failure.line ? (
            <Notice tone="info">{row.failure.line}</Notice>
          ) : null}
          <Lease row={row} />
          <RevocationCard row={row} revocations={revocations} />
          <Inputs row={row} select={follow} />
          <UsedBy row={row} select={follow} onBind={onBind} />
        </InspectorPanel>
      )}
      {row !== undefined && asked === row.key ? (
        <DeleteDialog
          row={row}
          revocations={revocations}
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
