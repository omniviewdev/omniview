import { Button, GroupHeader, IconButton, Notice, SegmentedControl, SettingsRow, Stack, Text } from '@omniviewdev/kit';
import { Fragment, useContext, useEffect, useReducer, useRef, useState, type RefObject } from 'react';
import { hostAgentAccess } from '../agentAccessService';
import { SettingsWindowShown } from '../context';
import { blockedByChoice, blockNotes, restrictionNotes, stateOf, titleOf, type AgentAccessClient, type AgentAccessRow, type Note } from '../model/agentAccess';
import styles from './AgentAccess.module.css';

// Agent access in Settings: every connection with what agents get on it, the saved rules that restrict it, and Default, Allowed or Blocked. The host decides and asks (its consent window); this shows what it answers and nothing it has not.
// It edits no tool and no preset.

type Level = 'h3' | 'h4';

export type AgentAccessSettingsProps = {
  readonly level: Level;
  /** The host's policy. Absent: the runtime's. */
  readonly client?: AgentAccessClient | undefined;
};

type Listed = { readonly phase: 'loading' } | { readonly phase: 'failed' } | { readonly phase: 'ready'; readonly rows: readonly AgentAccessRow[] };

const keyOf = (row: AgentAccessRow): string => `${row.pluginID}\u0000${row.ownerID}\u0000${row.connectionID}`;

function Sentences({ notes }: { readonly notes: readonly Note[] }) {
  return notes.map((note, at) => (
    // The sentences of one connection keep their order and hold no state.
    <p key={at} className={styles.note} data-note>
      {note.map((part, index) => (
        <Fragment key={index}>{typeof part === 'string' ? part : <code className={styles.id}>{part.id}</code>}</Fragment>
      ))}
    </p>
  ));
}

function Connection({ row, title, waiting, failure, onChoose }: {
  readonly row: AgentAccessRow;
  readonly title: string;
  readonly waiting: boolean;
  readonly failure: string | undefined;
  readonly onChoose: (access: string) => void;
}) {
  return (
    <li aria-label={title} className={styles.connection} data-row={keyOf(row)}>
      <SettingsRow
        label={title}
        help={stateOf(row)}
        disabledReason={waiting ? 'Waiting for your answer.' : undefined}
        message={failure === undefined ? undefined : { kind: 'error', text: failure }}
      >
        <SegmentedControl
          label={`Agent access for ${title}`}
          value={row.access === '' ? 'default' : row.access}
          options={[
            // A borrowed connection is reached only on an explicit allowance under its owner: it has no default to inherit.
            { value: 'default', label: row.ownerID !== '' ? 'Not allowed yet' : row.access === '' && !row.effectiveAccess ? 'Default (blocked)' : 'Default' },
            { value: 'allowed', label: 'Allowed' },
            { value: 'blocked', label: 'Blocked' },
          ]}
          onValueChange={(value) => {
            onChoose(value === 'default' ? '' : value);
          }}
        />
      </SettingsRow>
      <div aria-live="polite" className={styles.notes}>
        <Sentences notes={[...blockNotes(row), ...restrictionNotes(row)]} />
        {row.access === 'allowed' && row.inheritedBlockedBy.length > 0 ? (
          <span>
            <Button size="row" disabledReason={waiting ? 'Waiting for your answer.' : undefined} onClick={() => {
              onChoose('allowed');
            }}>Allow again</Button>
          </span>
        ) : null}
      </div>
    </li>
  );
}

function GoneRules({ level, rules, restricting, onRemove }: {
  readonly level: 3 | 4;
  readonly rules: readonly AgentAccessRow[];
  readonly restricting: boolean;
  readonly onRemove: (row: AgentAccessRow) => void;
}) {
  return (
    <GroupHeader title="Removed Connections" level={level}>
      <Text as="p" variant="caption" tone="muted">
        {`Saved rules of connections that are no longer listed.${restricting ? ' They can still restrict other connections.' : ''}`}
      </Text>
      <ul className={styles.list}>
        {rules.map((rule) => {
          const name = `${rule.pluginName} · ${rule.connectionName}`;
          const shownName = <>{rule.pluginName} · <code className={styles.id}>{rule.connectionName}</code></>;
          const saved = rule.access || (rule.preset === '' ? 'tool settings' : `preset ${rule.preset}`);
          const from = rule.blockedFrom || rule.noneFrom;
          return (
            <li key={keyOf(rule)} className={styles.gone}>
              <Text variant="body">{shownName}: {saved}</Text>
              {from === '' ? null : <span className={styles.note}>(saved by the app because of <code className={styles.id}>{from}</code>)</span>}
              <IconButton icon="trash" label={`Remove the rule of ${name}`} onClick={() => {
                onRemove(rule);
              }} />
            </li>
          );
        })}
      </ul>
    </GroupHeader>
  );
}

/**
 * A choice can move its connection among the blocked ones, or take a rule away with its button: the focus that went to the
 * page's body with the control goes to the choice of that connection where it is now, else to the page's first control.
 */
function useFocusKept(page: RefObject<HTMLDivElement | null>, listed: Listed): (key: string) => void {
  const wanted = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (wanted.current === undefined || (document.activeElement !== null && document.activeElement !== document.body)) {
      return;
    }

    const row = [...(page.current?.querySelectorAll<HTMLElement>('[data-row]') ?? [])].find((item) => item.dataset.row === wanted.current);
    const within = row ?? page.current;
    (within?.querySelector<HTMLElement>('[role="radio"][tabindex="0"]') ?? within?.querySelector('button'))?.focus();
  }, [page, listed]);
  return (key) => {
    wanted.current = key;
  };
}

export function AgentAccessSettings({ level, client = hostAgentAccess }: AgentAccessSettingsProps) {
  // A hidden window draws nothing and listens to nothing.
  const shown = useContext(SettingsWindowShown);
  return shown ? <Editor level={level} client={client} /> : null;
}

function Editor({ level, client }: Required<AgentAccessSettingsProps>) {
  const [listed, setListed] = useState<Listed>({ phase: 'loading' });
  const [serial, reread] = useReducer((n: number) => n + 1, 0);
  const [waiting, setWaiting] = useState<string>();
  const [failure, setFailure] = useState<{ readonly key: string; readonly text: string }>();
  const page = useRef<HTMLDivElement>(null);
  const keepFocus = useFocusKept(page, listed);

  useEffect(() => client.onChanged(reread), [client]);
  useEffect(() => {
    let live = true;
    client.list().then(
      (rows) => {
        if (live) {
          setListed({ phase: 'ready', rows });
        }
      },
      () => {
        if (live) {
          setListed((now) => (now.phase === 'ready' ? now : { phase: 'failed' }));
        }
      },
    );
    return () => {
      live = false;
    };
  }, [client, serial]);

  /** Sends one choice and reads the list again: nothing is shown as saved until the host says so. */
  const change = async (row: AgentAccessRow, send: () => Promise<void>, failed: string): Promise<void> => {
    setWaiting(keyOf(row));
    setFailure(undefined);
    try {
      await send();
    } catch (error) {
      setFailure({ key: keyOf(row), text: `${failed}: ${error instanceof Error ? error.message : String(error)}` });
    } finally {
      setWaiting(undefined);
      reread();
    }
  };

  if (listed.phase === 'loading') {
    return <p role="status">Loading</p>;
  }

  if (listed.phase === 'failed') {
    return (
      <Notice tone="error" live="alert" actions={<Button size="row" onClick={() => {
        setListed({ phase: 'loading' });
        reread();
      }}>Retry</Button>}>Couldn’t read the connections.</Notice>
    );
  }

  const rows = listed.rows.filter((row) => !row.gone);
  const gone = listed.rows.filter((row) => row.gone);
  // What a saved choice blocks comes first, so that a window of the default size shows it without scrolling.
  const blocked = rows.filter(blockedByChoice);
  const rest = rows.filter((row) => !blockedByChoice(row));
  const plugins = [...new Map(rest.map((row) => [row.pluginID, row.pluginName]))];
  const heading = level === 'h3' ? 3 : 4;
  const connection = (row: AgentAccessRow, title: string) => (
    <Connection
      key={keyOf(row)}
      row={row}
      title={title}
      waiting={waiting === keyOf(row)}
      failure={failure?.key === keyOf(row) ? failure.text : undefined}
      onChoose={(access) => {
        keepFocus(keyOf(row));
        void change(row, async () => client.setAccess(row, access), 'Couldn’t change access');
      }}
    />
  );
  return (
    <div ref={page}>
      <Stack gap={12}>
        {rows.length === 0 ? <Text as="p" tone="muted">No connections yet.</Text> : null}
        {blocked.length === 0 ? null : (
          <GroupHeader title="Blocked Connections" level={heading}>
            <ul className={styles.list}>{blocked.map((row) => connection(row, `${row.pluginName} · ${titleOf(row, rows)}`))}</ul>
          </GroupHeader>
        )}
        {plugins.map(([pluginID, pluginName]) => (
          <GroupHeader key={pluginID} title={pluginName} level={heading}>
            <ul className={styles.list}>{rest.filter((row) => row.pluginID === pluginID).map((row) => connection(row, titleOf(row, rows)))}</ul>
          </GroupHeader>
        ))}
        {gone.length === 0 ? null : (
          <GoneRules
            level={heading}
            rules={gone}
            restricting={gone.some((rule) => rows.some((row) => row.pluginID === rule.pluginID && row.inheritedFrom.includes(rule.connectionName)))}
            onRemove={(rule) => {
              keepFocus(keyOf(rule));
              void change(rule, async () => client.remove(rule), 'Couldn’t remove the rule');
            }}
          />
        )}
      </Stack>
    </div>
  );
}
