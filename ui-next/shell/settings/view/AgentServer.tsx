import {
  Button,
  GroupHeader,
  Notice,
  NumberInput,
  Pending,
  Select,
  SettingsRow,
  Stack,
  Status,
  Toggle,
} from '@omniviewdev/kit';
import { useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { hostAgentServer } from '../agentServerService';
import { SettingsWindowShown } from '../context';
import { useHeldDraft } from '../../useHeldDraft';
import { failureText } from '../model/failureText';
import {
  claudeCommand,
  MAX_PORT,
  MIN_PORT,
  type AgentClientSetup,
  type AgentServerClient,
  type AgentServerState,
  type ContextSharing,
} from '../model/agentServer';
import { changingText } from '../model/agentAccess';
import { ReachControl } from './AgentAccess';
import styles from './AgentAccess.module.css';

// The agent server, on the Agent access page around the connections: above them on or off, what it shares and the default; below them its port and how a client is set up. The host asks in its consent window before anything opens more, moves
// the server or replaces its token; turning off and closing are at once. The token is never read into the window.

export type AgentServerProps = {
  readonly level: 'h3' | 'h4';
  /** The host's server. Absent: the runtime's, which is read with this code. */
  readonly client?: AgentServerClient | undefined;
  /** The connections, drawn between the two. */
  readonly children?: ReactNode;
};

/** Which control a change belongs to: it alone is held while its question is open. */
type Control = 'enabled' | 'port' | 'default' | 'copy' | 'token' | 'tools' | 'graph' | 'context';

type Message = { readonly kind: 'error' | 'info'; readonly text: string };

/** Where the client section and the tools say what became of the latest thing asked there. */
const LANE: Partial<Record<Control, Control>> = { token: 'copy', graph: 'tools' };

const WAITING = 'Waiting for your answer.';
const BAD_PORT = `${MIN_PORT} to ${MAX_PORT}`;
// One line of the row holds it: why to rotate is in the host's question.
const PORT_CHANGED = 'Rotate token next';

const LEVELS: ReadonlyArray<{ readonly value: ContextSharing; readonly label: string }> = [
  { value: 'off', label: 'Nothing' },
  { value: 'page', label: 'The page' },
  { value: 'selection', label: 'The page and the selection' },
];

// While the person has not answered, nothing is shared and "Nothing" is still an answer to give, so it cannot be what the row shows.
const UNANSWERED = 'unanswered';
const WAITING_LEVELS = [{ value: UNANSWERED, label: 'Not chosen' }, ...LEVELS];

const COMMANDS: ReadonlyArray<{ readonly kind: AgentClientSetup; readonly label: string }> = [
  { kind: 'claude', label: 'Copy command' },
  { kind: 'json', label: 'Copy JSON' },
  { kind: 'token', label: 'Copy token' },
];

export default function AgentServer({
  level,
  client = hostAgentServer,
  children,
}: AgentServerProps) {
  // A hidden window draws nothing and listens to nothing.
  const shown = useContext(SettingsWindowShown);
  // What is typed for the port and not applied yet: it stays while the window is hidden.
  const [port, setPort] = useState<string>();
  useHeldDraft(port === undefined || port === '' ? undefined : 'Agent server port');
  return shown ? (
    <Server level={level} client={client} port={port} setPort={setPort}>
      {children}
    </Server>
  ) : null;
}

/** What keeps a server that is on from listening; that it listens is said by the switch alone. */
function stateOf(state: AgentServerState): Message | undefined {
  return !state.enabled || state.running
    ? undefined
    : state.error === ''
      ? { kind: 'info', text: 'Starting' }
      : { kind: 'error', text: `Couldn’t start: ${state.error}` };
}

type PortDraft = {
  readonly port: string | undefined;
  readonly setPort: (port: string | undefined) => void;
};

function Server({
  level,
  client,
  port,
  setPort,
  children,
}: AgentServerProps & PortDraft & { readonly client: AgentServerClient }) {
  const [state, setState] = useState<AgentServerState>();
  const [stale, setStale] = useState(false);
  const reread = useRef<() => void>(() => undefined);
  const [waiting, setWaiting] = useState<ReadonlySet<Control>>(new Set<Control>());
  const [said, setSaid] = useState<ReadonlyMap<Control, Message>>(new Map());
  const readPort = useRef<number>(undefined);
  const toolsStatus = useRef<HTMLSpanElement>(null);
  const toolsDone = said.get('tools')?.kind === 'info';

  // The reset's own button goes once there is nothing left to reset: what it did takes the focus.
  useEffect(() => {
    if (toolsDone) {
      toolsStatus.current?.focus();
    }
  }, [toolsDone]);
  // One read at a time. What changes while it is under way is read once more when it ends: a run of changes, as of tools
  // that are listed one plugin after another, still shows what each read answered.
  useEffect(() => {
    let live = true;
    let reading = false;
    let changed = false;
    const read = (): void => {
      if (reading) {
        changed = true;
        return;
      }

      reading = true;
      void client
        .read()
        .then(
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
        )
        .finally(() => {
          reading = false;
          if (live && changed) {
            changed = false;
            read();
          }
        });
    };

    const stop = client.onChanged(read);
    reread.current = read;
    read();
    return () => {
      live = false;
      stop();
    };
  }, [client]);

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
  const change = async (
    control: Control,
    send: () => Promise<void>,
    failed: string,
    done?: string,
    refused?: string,
  ): Promise<void> => {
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
      reread.current();
    }
  };

  const retry = (
    <Button
      size="row"
      onClick={() => {
        reread.current();
      }}
    >
      Retry
    </Button>
  );
  if (state === undefined) {
    return (
      <Stack gap={12}>
        {stale ? (
          <Notice tone="error" live="alert" actions={retry}>
            Agent server unreadable
          </Notice>
        ) : (
          <p role="status">
            <Pending>Loading</Pending>
          </p>
        )}
        {/* The connections keep their place among these, so that they stay what they were once the server has been read. */}
        {null}
        {children}
      </Stack>
    );
  }

  const heading = level === 'h3' ? 3 : 4;
  const held = (control: Control): string | undefined =>
    waiting.has(control) ? WAITING : undefined;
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
      void change(
        'port',
        async () => client.setPort(next),
        'Couldn’t change the port',
        next === state.port ? undefined : PORT_CHANGED,
      );
    }
  };

  const clientSaid = said.get('copy');
  const changing = changingText(state.defaultChangingTools);
  const toolsSaid = said.get('tools');

  return (
    <Stack gap={12}>
      {stale ? (
        <Notice tone="warning" live="status" actions={retry}>
          May be out of date
        </Notice>
      ) : null}
      <GroupHeader title="Agent Server" level={heading}>
        <SettingsRow
          label="Agent server"
          divider
          disabledReason={held('enabled')}
          message={said.get('enabled') ?? stateOf(state)}
        >
          <Toggle
            checked={state.enabled}
            onCheckedChange={(on) => {
              void change('enabled', async () => client.setEnabled(on), 'Couldn’t change it');
            }}
          />
        </SettingsRow>
        <SettingsRow
          label="Shared with agents"
          disabledReason={held('context')}
          message={said.get('context')}
        >
          <Select
            options={state.contextUnanswered ? WAITING_LEVELS : LEVELS}
            value={state.contextUnanswered ? UNANSWERED : state.contextSharing}
            width="normal"
            onValueChange={(next) => {
              void change(
                'context',
                async () => client.setContextSharing(next as ContextSharing),
                'Couldn’t change it',
                undefined,
                'Not changed.',
              );
            }}
          />
        </SettingsRow>
      </GroupHeader>
      <GroupHeader title="Connections" level={heading}>
        <SettingsRow label="Default" disabledReason={held('default')} message={said.get('default')}>
          <span className={styles.reach}>
            <ReachControl
              label="Default"
              value={state.defaultReach}
              busy={waiting.has('default')}
              only={state.defaultReach === 'change' ? undefined : ['never', 'read']}
              onChange={(reach) => {
                void change(
                  'default',
                  async () => client.setDefaultReach(reach),
                  'Couldn’t change the default',
                );
              }}
            />
            {changing === undefined ? null : <Status role="attention">{changing}</Status>}
          </span>
        </SettingsRow>
      </GroupHeader>
      {children}
      <GroupHeader title="Client" level={heading}>
        <SettingsRow label="Port" disabledReason={held('port')} message={said.get('port')}>
          <NumberInput
            value={port ?? String(state.port)}
            min={MIN_PORT}
            max={MAX_PORT}
            dirty={port !== undefined}
            onValueChange={(text) => {
              // The port it has, typed again, is no draft.
              setPort(text === String(state.port) ? undefined : text);
              say('port', undefined);
            }}
            onCommit={commitPort}
            onBlur={() => {
              // Where the window itself loses the focus the field stays the focused element: nothing is asked then.
              if (
                port !== undefined &&
                document.activeElement?.getAttribute('role') !== 'spinbutton'
              ) {
                commitPort(port);
              }
            }}
            onRevert={clearPort}
          />
        </SettingsRow>
        <pre className={styles.setup} data-ov-selectable>
          {claudeCommand(state.endpoint)}
        </pre>
        <span className={styles.actions}>
          {COMMANDS.map(({ kind, label }) => (
            <Button
              key={kind}
              size="row"
              icon="copy"
              disabledReason={held('copy')}
              onClick={() => {
                void change(
                  'copy',
                  async () => client.copy(kind),
                  'Couldn’t copy',
                  'Copied',
                  'Not copied',
                );
              }}
            >
              {label}
            </Button>
          ))}
          <Button
            size="row"
            icon="rotate-ccw"
            disabledReason={held('token')}
            onClick={() => {
              void change(
                'token',
                async () => client.rotateToken(),
                'Couldn’t rotate the token',
                'Set up clients again',
              );
            }}
          >
            Rotate token
          </Button>
        </span>
        <span role="status" className={styles.note}>
          {clientSaid?.text ?? ''}
        </span>
      </GroupHeader>
      {state.graphReads ? (
        <SettingsRow label="Graph reads" disabledReason={held('graph')}>
          <Toggle
            checked
            onCheckedChange={() => {
              void change('graph', async () => client.setGraphReadsOff(), 'Couldn’t turn it off');
            }}
          />
        </SettingsRow>
      ) : null}
      {state.widerConnections > 0 || state.looserToolChoices > 0 || state.resetChangesPreset ? (
        <span className={styles.actions}>
          <Button
            size="row"
            icon="rotate-ccw"
            disabledReason={held('tools')}
            onClick={() => {
              void change(
                'tools',
                async () => client.resetTools(),
                'Couldn’t reset the tools',
                'Reset',
              );
            }}
          >
            Reset tools to Read
          </Button>
        </span>
      ) : null}
      <span ref={toolsStatus} tabIndex={-1} role="status" className={styles.note}>
        {toolsSaid?.text ?? ''}
      </span>
    </Stack>
  );
}
