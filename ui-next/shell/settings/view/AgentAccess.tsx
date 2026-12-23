import { Button, GroupHeader, IconButton, Notice, SearchField, SegmentedControl, SettingsRow, Stack, Text } from '@omniviewdev/kit';
import { Fragment, useContext, useEffect, useReducer, useRef, useState, type RefObject } from 'react';
import { hostAgentAccess } from '../agentAccessService';
import { SettingsWindowShown } from '../context';
import { blockedByChoice, blockNotes, hasTwin, restrictionNotes, stateOf, titleOf, type AgentAccessClient, type AgentAccessRow, type Note } from '../model/agentAccess';
import styles from './AgentAccess.module.css';

// Agent access in Settings: every connection with what agents get on it, the saved rules that restrict it, and Default, Allowed or Blocked. The host decides and asks (its consent window); this shows what it answers and nothing it has not.
// It edits no tool, and a preset only to lift or keep a None that the app saved by itself.

type Level = 'h3' | 'h4';

export type AgentAccessSettingsProps = {
  readonly level: Level;
  /** The host's policy. Absent: the runtime's. */
  readonly client?: AgentAccessClient | undefined;
};

type Listed =
  | { readonly phase: 'loading' }
  | { readonly phase: 'failed' }
  | { readonly phase: 'ready'; readonly rows: readonly AgentAccessRow[]; readonly stale: boolean };

/** A choice on a connection: the access, keeping the preset None, or lifting it. */
type Choice = { readonly access: string } | { readonly none: 'keep' | 'lift' };

/** From how many connections a filter is offered. */
const FILTER_FROM = 20;

const WAITING = 'Waiting for your answer.';

const keyOf = (row: AgentAccessRow): string => `${row.pluginID}\u0000${row.ownerID}\u0000${row.connectionID}`;

/** What the page says of a change the host did not save: the person's own no needs no reason. */
function failureText(failed: string, error: unknown): string {
  const message = error instanceof Error ? error.message : String(error);
  return message.endsWith('settings approval denied') ? 'Not changed.' : `${failed}: ${message}`;
}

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

/** The buttons about what the app saved on a connection by itself: keep it as the person's own, or lift a preset None. */
function SavedByApp({ row, waiting, onChoose }: { readonly row: AgentAccessRow; readonly waiting: boolean; readonly onChoose: (choice: Choice) => void }) {
  const blocked = row.access === 'blocked' && row.blockedFrom !== '';
  const none = row.preset === 'none' && row.noneFrom !== '';
  const again = row.access === 'allowed' && row.inheritedBlockedBy.length > 0;
  const button = (label: string, choice: Choice) => (
    <Button size="row" disabledReason={waiting ? WAITING : undefined} onClick={() => {
      onChoose(choice);
    }}>{label}</Button>
  );
  if (!blocked && !none && !again) {
    return null;
  }

  return (
    <span className={styles.actions}>
      {again ? button('Allow again', { access: 'allowed' }) : null}
      {blocked ? button('Keep blocked', { access: 'blocked' }) : null}
      {none ? button('Use the default again', { none: 'lift' }) : null}
      {none && !row.anyTool ? button('Keep no tools', { none: 'keep' }) : null}
    </span>
  );
}

function Connection({ row, title, twin, waiting, failure, onChoose }: {
  readonly row: AgentAccessRow;
  readonly title: string;
  readonly twin: boolean;
  readonly waiting: boolean;
  readonly failure: string | undefined;
  readonly onChoose: (choice: Choice) => void;
}) {
  // Two of one name are told apart by their ids, also by who hears the names alone.
  const named = twin ? `${title} (${row.connectionID})` : title;
  return (
    <li aria-label={named} className={styles.connection} data-row={keyOf(row)}>
      {/* The row's label is the control's name. */}
      <SettingsRow
        label={named}
        help={stateOf(row)}
        disabledReason={waiting ? WAITING : undefined}
        message={failure === undefined ? undefined : { kind: 'error', text: failure }}
      >
        <SegmentedControl
          label={`Agent access for ${named}`}
          value={row.access === '' ? 'default' : row.access}
          options={[
            // A borrowed connection is reached only on an explicit allowance under its owner: it has no default to inherit.
            { value: 'default', label: row.ownerID !== '' ? 'Not allowed yet' : row.access === '' && !row.effectiveAccess ? 'Default (blocked)' : 'Default' },
            { value: 'allowed', label: 'Allowed' },
            { value: 'blocked', label: 'Blocked' },
          ]}
          onValueChange={(value) => {
            onChoose({ access: value === 'default' ? '' : value });
          }}
        />
      </SettingsRow>
      {twin ? <span className={styles.note}>Id <code className={styles.id}>{row.connectionID}</code></span> : null}
      <div aria-live="polite" className={styles.notes}>
        <Sentences notes={[...blockNotes(row), ...restrictionNotes(row)]} />
        <SavedByApp row={row} waiting={waiting} onChoose={onChoose} />
      </div>
    </li>
  );
}

function GoneRules({ level, rules, restricting, waiting, failures, onRemove }: {
  readonly level: 3 | 4;
  readonly rules: readonly AgentAccessRow[];
  readonly restricting: boolean;
  readonly waiting: ReadonlySet<string>;
  readonly failures: ReadonlyMap<string, string>;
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
          const failure = failures.get(keyOf(rule));
          return (
            <li key={keyOf(rule)} className={styles.gone} data-row={keyOf(rule)}>
              <Text variant="body">{shownName}: {saved}</Text>
              {from === '' ? null : <span className={styles.note}>(saved by the app because of <code className={styles.id}>{from}</code>)</span>}
              <IconButton icon="trash" label={`Remove the rule of ${name}`} disabledReason={waiting.has(keyOf(rule)) ? WAITING : undefined} onClick={() => {
                onRemove(rule);
              }} />
              {failure === undefined ? null : <span role="alert" className={styles.note}>{failure}</span>}
            </li>
          );
        })}
      </ul>
    </GroupHeader>
  );
}

/**
 * A choice can move its connection among the closed ones, or take a rule away with its button: the focus that went to the
 * page's body with the control goes to the choice of that connection where it is now, else to the page's first control. Once
 * the answer to the choice is on the page it is forgotten, so that a later read pulls no focus.
 */
function useFocusKept(page: RefObject<HTMLDivElement | null>, listed: Listed): { readonly keep: (key: string) => void; readonly answered: () => void } {
  const wanted = useRef<string | undefined>(undefined);
  const done = useRef(false);
  const [held] = useState(() => ({
    keep: (key: string): void => {
      wanted.current = key;
      done.current = false;
    },
    answered: (): void => {
      done.current = true;
    },
  }));
  useEffect(() => {
    if (wanted.current === undefined) {
      return;
    }

    if (document.activeElement === null || document.activeElement === document.body) {
      const row = [...(page.current?.querySelectorAll<HTMLElement>('[data-row]') ?? [])].find((item) => item.dataset.row === wanted.current);
      const within = row ?? page.current;
      (within?.querySelector<HTMLElement>('[role="radio"][tabindex="0"]') ?? within?.querySelector('button'))?.focus();
    }

    if (done.current) {
      wanted.current = undefined;
    }
  }, [page, listed]);
  return held;
}

export function AgentAccessSettings({ level, client = hostAgentAccess }: AgentAccessSettingsProps) {
  // A hidden window draws nothing and listens to nothing.
  const shown = useContext(SettingsWindowShown);
  return shown ? <Editor level={level} client={client} /> : null;
}

function Editor({ level, client }: Required<AgentAccessSettingsProps>) {
  const [listed, setListed] = useState<Listed>({ phase: 'loading' });
  const [serial, reread] = useReducer((n: number) => n + 1, 0);
  const [waiting, setWaiting] = useState<ReadonlySet<string>>(new Set<string>());
  const [failures, setFailures] = useState<ReadonlyMap<string, string>>(new Map<string, string>());
  const [filter, setFilter] = useState('');
  const page = useRef<HTMLDivElement>(null);
  const focus = useFocusKept(page, listed);

  useEffect(() => client.onChanged(reread), [client]);
  useEffect(() => {
    let live = true;
    client.list().then(
      (rows) => {
        if (live) {
          setListed({ phase: 'ready', rows, stale: false });
        }
      },
      () => {
        if (live) {
          setListed((now) => (now.phase === 'ready' ? { ...now, stale: true } : { phase: 'failed' }));
        }
      },
    );
    return () => {
      live = false;
    };
  }, [client, serial]);

  /** Sends one choice and reads the list again: nothing is shown as saved until the host says so. */
  const change = async (row: AgentAccessRow, send: () => Promise<void>, failed: string): Promise<void> => {
    const key = keyOf(row);
    focus.keep(key);
    setWaiting((now) => new Set(now).add(key));
    setFailures((now) => new Map([...now].filter(([other]) => other !== key)));
    try {
      await send();
    } catch (error) {
      setFailures((now) => new Map(now).set(key, failureText(failed, error)));
    } finally {
      setWaiting((now) => new Set([...now].filter((other) => other !== key)));
      focus.answered();
      reread();
    }
  };

  const retry = (
    <Button size="row" onClick={() => {
      setListed((now) => (now.phase === 'ready' ? now : { phase: 'loading' }));
      reread();
    }}>Retry</Button>
  );

  if (listed.phase === 'loading') {
    return <p role="status">Loading</p>;
  }

  if (listed.phase === 'failed') {
    return <Notice tone="error" live="alert" actions={retry}>Couldn’t read the connections.</Notice>;
  }

  const all = listed.rows.filter((row) => !row.gone);
  const gone = listed.rows.filter((row) => row.gone);
  const sought = all.length < FILTER_FROM ? '' : filter.trim().toLowerCase();
  const rows = sought === '' ? all : all.filter((row) => [row.connectionName, row.connectionID, row.pluginName].some((text) => text.toLowerCase().includes(sought)));
  // What a saved choice closes comes first, so that a window of the default size shows it without scrolling.
  const closed = rows.filter(blockedByChoice);
  const rest = rows.filter((row) => !blockedByChoice(row));
  const plugins = [...new Map(rest.map((row) => [row.pluginID, row.pluginName]))];
  const off = [...new Map(all.filter((row) => row.pluginOff).map((row) => [row.pluginID, row.pluginName]))];
  const heading = level === 'h3' ? 3 : 4;
  const connection = (row: AgentAccessRow, title: string) => (
    <Connection
      key={keyOf(row)}
      row={row}
      title={title}
      twin={hasTwin(row, all)}
      waiting={waiting.has(keyOf(row))}
      failure={failures.get(keyOf(row))}
      onChoose={(choice) => {
        const send = async (): Promise<void> => {
          if ('access' in choice) {
            return client.setAccess(row, choice.access);
          }

          return choice.none === 'lift' ? client.liftNone(row) : client.usePreset(row, 'none');
        };

        void change(row, send, 'Couldn’t change access');
      }}
    />
  );
  return (
    <div ref={page}>
      <Stack gap={12}>
        {listed.stale ? <Notice tone="warning" live="status" actions={retry}>Couldn’t read the connections again. This list may be out of date.</Notice> : null}
        {all.some((row) => row.serverOff) ? <Text as="p">The agent server is off: no agent reaches any connection until it is on.</Text> : null}
        {off.map(([pluginID, pluginName]) => <Text key={pluginID} as="p">{`Agents are switched off for ${pluginName}.`}</Text>)}
        {all.length < FILTER_FROM ? null : <SearchField label="Filter connections" value={filter} onValueChange={setFilter} />}
        {/* Not "No connections": the build guard of scripts/ui-flavour.test.mjs reads that as a word of a plugin's own list. */}
        {all.length === 0 ? <Text as="p" tone="muted">There are no connections yet.</Text> : null}
        {all.length > 0 && rows.length === 0 ? <Text as="p" tone="muted">No connection matches.</Text> : null}
        {closed.length === 0 ? null : (
          <GroupHeader title="Closed to Agents" level={heading}>
            <ul className={styles.list}>{closed.map((row) => connection(row, `${row.pluginName} · ${titleOf(row)}`))}</ul>
          </GroupHeader>
        )}
        {plugins.map(([pluginID, pluginName]) => (
          <GroupHeader key={pluginID} title={pluginName} level={heading}>
            <ul className={styles.list}>{rest.filter((row) => row.pluginID === pluginID).map((row) => connection(row, titleOf(row)))}</ul>
          </GroupHeader>
        ))}
        {gone.length === 0 ? null : (
          <GoneRules
            level={heading}
            rules={gone}
            restricting={gone.some((rule) => all.some((row) => row.pluginID === rule.pluginID && row.inheritedFrom.includes(rule.connectionName)))}
            waiting={waiting}
            failures={failures}
            onRemove={(rule) => {
              void change(rule, async () => client.remove(rule), 'Couldn’t remove the rule');
            }}
          />
        )}
        <Text as="p" variant="caption" tone="muted">Connections of plugins that are not running are not shown.</Text>
      </Stack>
    </div>
  );
}
