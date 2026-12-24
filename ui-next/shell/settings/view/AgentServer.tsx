import { Button, GroupHeader, Notice, NumberInput, Select, SettingsRow, Stack, Text, Toggle } from '@omniviewdev/kit';
import { useContext, useEffect, useReducer, useRef, useState, type ReactNode } from 'react';
import { hostAgentServer } from '../agentServerService';
import { SettingsWindowShown } from '../context';
import { failureText } from '../model/failureText';
import { claudeCommand, clientConfig, MAX_PORT, MIN_PORT, type AgentClientSetup, type AgentServerClient, type AgentServerState, type ContextSharing } from '../model/agentServer';
import styles from './AgentAccess.module.css';

// The agent server, on the Agent access page around the connections: above them on or off, its port and whether connections are blocked by default; below them how a client is set up and what decides the tools, so that what is closed
// to agents is seen as the page opens. The host asks in its consent window before anything opens more, moves the server or replaces its token; turning off and blocking are at once. The token is never read into the window.

export type AgentServerProps = {
  readonly level: 'h3' | 'h4';
  /** The host's server. Absent: the runtime's, which is read with this code. */
  readonly client?: AgentServerClient | undefined;
  /** The connections, drawn between the two. */
  readonly children?: ReactNode;
};

/** Which control a change belongs to: it alone is held while its question is open. */
type Control = 'enabled' | 'port' | 'block' | 'copy' | 'token' | 'tools' | 'graph' | 'context';

type Message = { readonly kind: 'error' | 'info'; readonly text: string };

/** Where the client section and the tools say what became of the latest thing asked there. */
const LANE: Partial<Record<Control, Control>> = { token: 'copy', graph: 'tools' };

const WAITING = 'Waiting for your answer.';
const BAD_PORT = `A port is a number from ${MIN_PORT} to ${MAX_PORT}.`;
// One line of the row holds it: why to rotate is in the host's question.
const PORT_CHANGED = 'Port changed. Rotate the token, then set up every client again.';

const LEVELS: ReadonlyArray<{ readonly value: ContextSharing; readonly label: string }> = [
  { value: 'off', label: 'Nothing' },
  { value: 'page', label: 'The page' },
  { value: 'selection', label: 'The page and the selection' },
];

// While the person has not answered, nothing is shared and "Nothing" is still an answer to give, so it cannot be what the row shows.
const UNANSWERED = 'unanswered';
const WAITING_LEVELS = [{ value: UNANSWERED, label: 'Waiting for your answer' }, ...LEVELS];

const COMMANDS: ReadonlyArray<{ readonly kind: AgentClientSetup; readonly label: string }> = [
  { kind: 'claude', label: 'Copy command' },
  { kind: 'json', label: 'Copy JSON' },
  { kind: 'token', label: 'Copy token' },
];

export default function AgentServer({ level, client = hostAgentServer, children }: AgentServerProps) {
  // A hidden window draws nothing and listens to nothing.
  const shown = useContext(SettingsWindowShown);
  return shown ? <Server level={level} client={client}>{children}</Server> : null;
}

function stateLine(state: AgentServerState): string {
  if (!state.enabled) {
    return 'The agent server is off: no agent reaches any connection until it is on.';
  }

  if (state.error !== '') {
    return `Could not start: ${state.error}`;
  }

  return state.running ? `Running at ${state.endpoint}.` : 'Starting.';
}

function savedLine(count: number): string {
  if (count === 0) {
    return '';
  }

  return count === 1 ? ' 1 saved tool choice from earlier stays in force.' : ` ${count} saved tool choices from earlier stay in force.`;
}

function widerLine(count: number): string {
  if (count === 0) {
    return '';
  }

  return count === 1 ? ' 1 connection has a preset of its own that gives more.' : ` ${count} connections have presets of their own that give more.`;
}

function Server({ level, client, children }: AgentServerProps & { readonly client: AgentServerClient }) {
  const [state, setState] = useState<AgentServerState>();
  const [stale, setStale] = useState(false);
  const [serial, reread] = useReducer((n: number) => n + 1, 0);
  const [waiting, setWaiting] = useState<ReadonlySet<Control>>(new Set<Control>());
  const [said, setSaid] = useState<ReadonlyMap<Control, Message>>(new Map());
  const [port, setPort] = useState<string>();
  const readPort = useRef<number>(undefined);
  const toolsStatus = useRef<HTMLSpanElement>(null);
  const toolsDone = said.get('tools')?.kind === 'info';

  useEffect(() => client.onChanged(reread), [client]);
  // The reset's own button goes once there is nothing left to reset: what it did takes the focus.
  useEffect(() => {
    if (toolsDone) {
      toolsStatus.current?.focus();
    }
  }, [toolsDone]);
  useEffect(() => {
    let live = true;
    client.read().then(
      (next) => {
        if (live) {
          // What was copied names the port that was: it is no longer said to have been copied.
          if (readPort.current !== undefined && readPort.current !== next.port) {
            setSaid((now) => new Map([...now].filter(([lane]) => lane !== 'copy')));
          }

          readPort.current = next.port;
          setState(next);
          setStale(false);
        }
      },
      () => {
        if (live) {
          setStale(true);
        }
      },
    );
    return () => {
      live = false;
    };
  }, [client, serial]);

  const say = (control: Control, message: Message | undefined): void => {
    const lane = LANE[control] ?? control;
    setSaid((now) => {
      const next = new Map(now);
      if (message === undefined) {
        next.delete(lane);
      } else {
        next.set(lane, message);
      }

      return next;
    });
  };

  /** Sends one change and reads again: nothing is shown as changed until the host says so. */
  const change = async (control: Control, send: () => Promise<void>, failed: string, done?: string, refused?: string): Promise<void> => {
    setWaiting((now) => new Set(now).add(control));
    say(control, undefined);
    try {
      await send();
      if (done !== undefined) {
        say(control, { kind: 'info', text: done });
      }
    } catch (error) {
      say(control, { kind: 'error', text: failureText(failed, error, refused) });
    } finally {
      setWaiting((now) => new Set([...now].filter((other) => other !== control)));
      reread();
    }
  };

  const retry = <Button size="row" onClick={reread}>Retry</Button>;
  if (state === undefined) {
    return (
      <Stack gap={12}>
        {stale ? <Notice tone="error" live="alert" actions={retry}>Couldn’t read the agent server.</Notice> : <p role="status">Loading</p>}
        {/* The connections keep their place among these, so that they stay what they were once the server has been read. */}
        {null}
        {children}
      </Stack>
    );
  }

  const heading = level === 'h3' ? 3 : 4;
  const held = (control: Control): string | undefined => (waiting.has(control) ? WAITING : undefined);
  const clearPort = (): void => {
    setPort(undefined);
    say('port', undefined);
  };

  /** The port in `text` is applied: what a step or Enter gives, which is newer than what was typed before it. */
  const commitPort = (text: string): void => {
    const next = Number(text);
    if (!Number.isInteger(next) || next < MIN_PORT || next > MAX_PORT) {
      say('port', { kind: 'error', text: BAD_PORT });
      return;
    }

    setPort(undefined);
    // The port it has is sent only to try it again, where the server could not take it.
    if (next !== state.port || state.error !== '') {
      void change('port', async () => client.setPort(next), 'Couldn’t change the port', next === state.port ? undefined : PORT_CHANGED);
    }
  };

  const clientSaid = said.get('copy');
  const toolsSaid = said.get('tools');

  return (
    <Stack gap={12}>
      {stale ? <Notice tone="warning" live="status" actions={retry}>Couldn’t read the agent server again. This may be out of date.</Notice> : null}
      <GroupHeader title="Agent Server" level={heading}>
        <SettingsRow label="Agent server" help={stateLine(state)} disabledReason={held('enabled')} message={said.get('enabled')}>
          <Toggle
            checked={state.enabled}
            onCheckedChange={(on) => {
              void change('enabled', async () => client.setEnabled(on), 'Couldn’t change the agent server');
            }}
          />
        </SettingsRow>
        <SettingsRow label="Port" help="A new port cuts off every client." disabledReason={held('port')} message={said.get('port')}>
          <NumberInput
            value={port ?? String(state.port)}
            min={MIN_PORT}
            max={MAX_PORT}
            dirty={port !== undefined}
            onValueChange={(text) => {
              setPort(text);
              say('port', undefined);
            }}
            onCommit={commitPort}
            onBlur={() => {
              // Where the window itself loses the focus the field stays the focused element: nothing is asked then.
              if (port !== undefined && document.activeElement?.getAttribute('role') !== 'spinbutton') {
                commitPort(port);
              }
            }}
            onRevert={clearPort}
          />
        </SettingsRow>
        <SettingsRow
          label="Block connections by default"
          help={state.blockByDefault ? 'Agents use only the connections you allow.' : undefined}
          disabledReason={held('block')}
          message={said.get('block')}
        >
          <Toggle
            checked={state.blockByDefault}
            onCheckedChange={(block) => {
              void change('block', async () => client.setBlockByDefault(block), 'Couldn’t change the default');
            }}
          />
        </SettingsRow>
        <SettingsRow label="Shared with agents" help={state.contextUnanswered ? 'A choice is waiting: nothing is shared until you make it.' : 'What agents may be told you have open.'} disabledReason={held('context')} message={said.get('context')}>
          <Select
            options={state.contextUnanswered ? WAITING_LEVELS : LEVELS}
            value={state.contextUnanswered ? UNANSWERED : state.contextSharing}
            width="normal"
            onValueChange={(next) => {
              void change('context', async () => client.setContextSharing(next as ContextSharing), 'Couldn’t change what is shared', undefined, 'Not changed.');
            }}
          />
        </SettingsRow>
      </GroupHeader>
      {children}
      <GroupHeader title="Set Up a Client" level={heading}>
        <Text as="p" variant="caption" tone="muted">
          Copying asks you first and puts the token on the clipboard. It is not shown here. If a client already has an omniview entry, remove it first: claude mcp remove omniview.
        </Text>
        <pre className={styles.setup} data-ov-selectable>{claudeCommand(state.endpoint)}</pre>
        <pre className={styles.setup} data-ov-selectable>{clientConfig(state.endpoint)}</pre>
        <span className={styles.actions}>
          {COMMANDS.map(({ kind, label }) => (
            <Button key={kind} size="row" icon="copy" disabledReason={held('copy')} onClick={() => {
              void change('copy', async () => client.copy(kind), 'Couldn’t copy', 'Copied.', 'Not copied.');
            }}>{label}</Button>
          ))}
          <Button size="row" icon="rotate-ccw" disabledReason={held('token')} onClick={() => {
            void change('token', async () => client.rotateToken(), 'Couldn’t rotate the token', 'Token replaced. Set up every client again.');
          }}>Rotate token</Button>
        </span>
        <span role="status" className={styles.note}>{clientSaid?.text ?? ''}</span>
      </GroupHeader>
      <Text as="p" variant="caption" tone="muted">
        {`Agents get the tools of the preset “${state.globalPreset}”.${widerLine(state.widerConnections)}${savedLine(state.savedToolChoices)}`}
      </Text>
      {state.graphReads ? (
        <SettingsRow label="Graph reads" help="Agents may read the graph." disabledReason={held('graph')}>
          <Toggle
            checked
            onCheckedChange={() => {
              void change('graph', async () => client.setGraphReadsOff(), 'Couldn’t turn graph reads off');
            }}
          />
        </SettingsRow>
      ) : null}
      {state.widerConnections > 0 || state.looserToolChoices > 0 || state.resetChangesPreset ? (
        <span className={styles.actions}>
          <Button size="row" icon="rotate-ccw" disabledReason={held('tools')} onClick={() => {
            void change('tools', async () => client.resetTools(), 'Couldn’t reset the tools', 'Agent tools are read-only.');
          }}>Reset agent tools to read-only</Button>
        </span>
      ) : null}
      <span ref={toolsStatus} tabIndex={-1} role="status" className={styles.note}>{toolsSaid?.text ?? ''}</span>
    </Stack>
  );
}
