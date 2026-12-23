import { Button, ConfirmDialog, GroupHeader, Notice, NumberInput, SettingsRow, Stack, Text, Toggle } from '@omniviewdev/kit';
import { useContext, useEffect, useReducer, useState, type ReactNode } from 'react';
import { hostAgentServer } from '../agentServerService';
import { SettingsWindowShown } from '../context';
import { failureText } from '../model/failureText';
import { claudeCommand, clientConfig, MAX_PORT, MIN_PORT, type AgentClientSetup, type AgentServerClient, type AgentServerState } from '../model/agentServer';
import styles from './AgentAccess.module.css';

// The agent server, on the Agent access page around the connections: above them on or off, its port and whether connections are blocked by default; below them how a client is set up, so that what is closed to agents is seen as the page opens.
// The host asks in its consent window before anything opens more; turning off and blocking are at once. The token is never read into the window: the host puts what a client needs on the clipboard.

export type AgentServerProps = {
  readonly level: 'h3' | 'h4';
  /** The host's server. Absent: the runtime's, which is read with this code. */
  readonly client?: AgentServerClient | undefined;
  /** The connections, drawn between the two. */
  readonly children?: ReactNode;
};

/** Which control a change belongs to: it alone is held while its question is open, and says what became of it. */
type Control = 'enabled' | 'port' | 'block' | 'copy' | 'token';

const WAITING = 'Waiting for your answer.';
const BAD_PORT = `A port is a number from ${MIN_PORT} to ${MAX_PORT}.`;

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

function Server({ level, client, children }: AgentServerProps & { readonly client: AgentServerClient }) {
  const [state, setState] = useState<AgentServerState>();
  const [stale, setStale] = useState(false);
  const [serial, reread] = useReducer((n: number) => n + 1, 0);
  const [waiting, setWaiting] = useState<ReadonlySet<Control>>(new Set<Control>());
  const [said, setSaid] = useState<ReadonlyMap<Control, { readonly kind: 'error' | 'info'; readonly text: string }>>(new Map());
  const [port, setPort] = useState<string>();
  const [rotating, setRotating] = useState(false);

  useEffect(() => client.onChanged(reread), [client]);
  useEffect(() => {
    let live = true;
    client.read().then(
      (next) => {
        if (live) {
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

  const say = (control: Control, message: { readonly kind: 'error' | 'info'; readonly text: string } | undefined): void => {
    setSaid((now) => {
      const next = new Map(now);
      if (message === undefined) {
        next.delete(control);
      } else {
        next.set(control, message);
      }

      return next;
    });
  };

  /** Sends one change and reads again: nothing is shown as changed until the host says so. */
  const change = async (control: Control, send: () => Promise<void>, failed: string, done?: string): Promise<void> => {
    setWaiting((now) => new Set(now).add(control));
    say(control, undefined);
    try {
      await send();
      if (done !== undefined) {
        say(control, { kind: 'info', text: done });
      }
    } catch (error) {
      say(control, { kind: 'error', text: failureText(failed, error) });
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
  const commitPort = (): void => {
    if (port === undefined) {
      return;
    }

    const next = Number(port);
    if (!Number.isInteger(next) || next < MIN_PORT || next > MAX_PORT) {
      say('port', { kind: 'error', text: BAD_PORT });
      return;
    }

    setPort(undefined);
    if (next !== state.port) {
      void change('port', async () => client.setPort(next), 'Couldn’t change the port');
    }
  };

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
        <SettingsRow label="Port" help="Agents connect to this computer on it." disabledReason={held('port')} message={said.get('port')}>
          <NumberInput
            value={port ?? String(state.port)}
            min={MIN_PORT}
            max={MAX_PORT}
            onValueChange={(text) => {
              setPort(text);
              say('port', undefined);
            }}
            onCommit={commitPort}
            onRevert={() => {
              setPort(undefined);
              say('port', undefined);
            }}
          />
        </SettingsRow>
        <SettingsRow label="Block connections by default" help="Agents use only the connections you allow." disabledReason={held('block')} message={said.get('block')}>
          <Toggle
            checked={state.blockByDefault}
            onCheckedChange={(block) => {
              void change('block', async () => client.setBlockByDefault(block), 'Couldn’t change the default');
            }}
          />
        </SettingsRow>
      </GroupHeader>
      {children}
      <GroupHeader title="Set Up a Client" level={heading}>
        <Text as="p" variant="caption" tone="muted">Copying asks you first and puts the token on the clipboard. It is not shown here.</Text>
        <pre className={styles.setup} data-ov-selectable>{claudeCommand(state.endpoint)}</pre>
        <pre className={styles.setup} data-ov-selectable>{clientConfig(state.endpoint)}</pre>
        <span className={styles.actions}>
          {COMMANDS.map(({ kind, label }) => (
            <Button key={kind} size="row" icon="copy" disabledReason={held('copy')} onClick={() => {
              void change('copy', async () => client.copy(kind), 'Couldn’t copy', 'Copied.');
            }}>{label}</Button>
          ))}
          <Button size="row" icon="rotate-ccw" disabledReason={held('token')} onClick={() => {
            setRotating(true);
          }}>Rotate token</Button>
        </span>
        <span role="status" className={styles.note}>{said.get('copy')?.text ?? said.get('token')?.text ?? ''}</span>
      </GroupHeader>
      <Text as="p" variant="caption" tone="muted">
        {`Agents get the tools of the preset “${state.globalPreset}”, and choices saved for single tools stay in force. This version cannot change either.${state.graphReads ? ' Agents may also read the graph.' : ''}`}
      </Text>
      {rotating ? (
        <ConfirmDialog
          title="Rotate token"
          icon="rotate-ccw"
          tone="danger"
          message="Every client must be set up again with the new token."
          confirmLabel="Rotate"
          onCancel={() => {
            setRotating(false);
          }}
          onConfirm={() => {
            setRotating(false);
            void change('token', async () => client.rotateToken(), 'Couldn’t rotate the token', 'Token replaced.');
          }}
        />
      ) : null}
    </Stack>
  );
}
