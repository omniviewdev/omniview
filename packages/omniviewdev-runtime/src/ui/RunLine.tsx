import {
  Button,
  Icon,
  IconButton,
  Notice,
  Stack,
  Text,
  menuTrigger,
  useMenu,
  type NoticeTone,
} from '@omniviewdev/kit';
import { useState, type ReactElement } from 'react';
import { runAction } from '../action/service';
import { connectionReadinessStore } from '../connection/connectionReadiness';
import { parseAppError } from '../errors/parseAppError';
import { useOwnerPluginId } from '../hooks/boundPlugin';
import { encodeRequestJSON } from '../resource/v2/requestJSON';
import type { RunView } from './createObject';
import type { RunLineProps } from './runLineProps';
import { useRunEntry, type RunEntry } from './runs';

type Can = RunView['can'][number];

const LABELS: Readonly<Record<Can, string>> = {
  open: 'Open',
  signIn: 'Sign in',
  connect: 'Connect',
  check: 'Check again',
  look: 'Look for it',
  stopChecking: 'Stop checking',
  createAgain: 'Create again',
  dismiss: 'Dismiss',
};

/** What stands first where a run has more than the line shows. Dismiss is none of them: it is the cross at the end of the line. */
const ORDER: readonly Can[] = [
  'open',
  'signIn',
  'connect',
  'check',
  'look',
  'stopChecking',
  'createAgain',
];

/** The commands that a `Notice` has room for. The others are in a menu after them. */
const SHOWN = 2;

/** A success is no notice: it is said in a plain line. */
const TONES: Readonly<Record<Exclude<NonNullable<RunView['outcome']>, 'succeeded'>, NoticeTone>> = {
  failed: 'error',
  refused: 'error',
  unknown: 'warning',
};

/**
 * `RunLine` as the window's loader gives it to a page (`ui-next/plugins/loader/importBundle.ts`). The entry `ui/v2` cannot hold it: no script of the entry imports the kit, which carries a stylesheet (`scripts/check-ui-v2.ts`).
 * The words are the host's. The run is drawn as the host's record has it now, and as the page gave it until that is read or once the record is gone.
 */
export function RunLine(props: RunLineProps): ReactElement {
  // Read here: only this part runs bound to its plugin (`boundTo`), and what it draws does not.
  const pluginID = useOwnerPluginId();
  const { id } = props.run;
  // What was pressed, what failed and an open menu are of one run.
  return <Line key={id} {...props} pluginID={pluginID} entry={useRunEntry(id)} />;
}

/** One request for an action at a time. It is no state of the drawing: two presses can come before the next one. */
function oneOfEach() {
  const out = new Set<Can>();
  return {
    /** Whether the request may go out. */
    begin: (can: Can): boolean => !out.has(can) && out.add(can).has(can),
    end: (can: Can): void => {
      out.delete(can);
    },
  };
}

/** Starts the connection, and answers why that failed. The store never rejects: it tells its snapshot. */
async function connect(pluginID: string, connection: string): Promise<string | undefined> {
  const { retryByPress, getSnapshot } = connectionReadinessStore(pluginID, connection);
  await retryByPress();
  const { phase, message, silent } = getSnapshot();
  return phase === 'connecting' || phase === 'checking' || (phase === 'connected' && !silent)
    ? undefined
    : (message ?? 'The connection is not connected.');
}

function Line({
  run: given,
  onOpen,
  onCreateAgain,
  pluginID,
  entry,
}: RunLineProps & {
  readonly pluginID: string | undefined;
  readonly entry: RunEntry | undefined;
}): ReactElement {
  const [pending, setPending] = useState<readonly Can[]>([]);
  const [requests] = useState(oneOfEach);
  const [problem, setProblem] = useState<{ readonly can: Can; readonly said: string }>();
  const [dismissed, setDismissed] = useState(false);
  const run = entry?.run ?? given;

  /** `call` answers why it failed, or rejects. */
  const ask = async (can: Can, call: () => Promise<string | undefined>) => {
    if (!requests.begin(can)) return;
    setPending((others) => [...others, can]);
    setProblem(undefined);
    try {
      const said = await call();
      if (said !== undefined) setProblem({ can, said });
      else if (can === 'dismiss') setDismissed(true);
    } catch (error) {
      const { code, detail } = parseAppError(error);
      // Another window was first.
      if (can === 'dismiss' && code === 'NOT_FOUND') setDismissed(true);
      else setProblem({ can, said: detail });
    }

    requests.end(can);
    setPending((others) => others.filter((other) => other !== can));
  };

  /** What a button does, or nothing where this line cannot do it: then it is not drawn. */
  const deed = (can: Can): (() => void) | undefined => {
    switch (can) {
      case 'open': {
        const { reference } = run;
        return onOpen && reference && (() => onOpen(reference));
      }

      case 'createAgain':
        return onCreateAgain && (() => onCreateAgain(run.id));
      case 'signIn':
      case 'connect':
        // The same press of a person as Connect on the connection's own page, which signs in where that is needed.
        return pluginID === undefined || entry === undefined
          ? undefined
          : () => void ask(can, async () => connect(pluginID, entry.connection));
      default:
        return pluginID === undefined
          ? undefined
          : () =>
              void ask(can, async () => {
                await runAction(
                  pluginID,
                  'run-do',
                  encodeRequestJSON({ run: run.id, do: can }, [pluginID, 'run-do']),
                );
                return undefined;
              });
    }
  };

  const deeds = ORDER.flatMap((can) => {
    const act = run.can.includes(can) ? deed(can) : undefined;
    return act === undefined ? [] : [{ can, act }];
  });
  const more = deeds.slice(SHOWN);
  // A menu that stands open closes when what it offers changes.
  const menu = useMenu(
    more.map(({ can, act }) => ({ kind: 'action', id: can, label: LABELS[can], onSelect: act })),
    more.map(({ can }) => can).join(' '),
  );
  // Never the host's words, and never without the plugin's name: it could pass for the host.
  const told = [...(run.said === undefined ? [] : [run.said]), ...(run.warnings ?? [])];

  const dismiss = run.can.includes('dismiss') ? deed('dismiss') : undefined;
  // The page can still hold a run that was dismissed. It is drawn again when a later look finds something else.
  if (dismissed && (entry === undefined || !(run.open || dismiss))) return <></>;

  const commands =
    deeds.length === 0 ? undefined : (
      <>
        {deeds.slice(0, SHOWN).map(({ can, act }) => (
          <Button key={can} size="compact" busy={pending.includes(can)} onClick={act}>
            {LABELS[can]}
          </Button>
        ))}
        {more.length === 0 ? null : (
          <IconButton
            icon="ellipsis"
            label="More actions"
            variant="ghost"
            busy={more.some(({ can }) => pending.includes(can))}
            {...menuTrigger(menu)}
          />
        )}
      </>
    );
  // The words of a create that goes on have the name in them, made of the same text by the host.
  const name =
    run.name === undefined || run.words.includes(`Creating ${run.name}`) ? undefined : run.name;

  return (
    <Stack gap={4}>
      {run.outcome === 'succeeded' ? (
        <Stack direction="row" align="center" justify="between" gap={8}>
          <Stack direction="row" align="center" gap={8}>
            <Icon name="status-success" />
            <output>
              {name === undefined ? null : (
                <>
                  <Text variant="title" selectable>
                    {name}
                  </Text>{' '}
                </>
              )}
              <Text selectable>{run.words}</Text>
            </output>
          </Stack>
          {/* A Stack gives way when the words are long. The plain box around it does not, so no button is cut. */}
          <div>
            <Stack direction="row" align="center" gap={8}>
              {commands}
              {dismiss === undefined ? null : (
                <IconButton icon="close" label={LABELS.dismiss} variant="ghost" onClick={dismiss} />
              )}
            </Stack>
          </div>
        </Stack>
      ) : (
        <Notice
          tone={run.open ? 'info' : TONES[run.outcome ?? 'unknown']}
          title={name}
          live={run.open ? undefined : 'status'}
          actions={commands}
          dismiss={dismiss && { label: LABELS.dismiss, onDismiss: dismiss }}
        >
          {run.words}
        </Notice>
      )}
      {entry === undefined
        ? null
        : [...new Set(told)].map((sentence) => (
            <Text
              key={sentence}
              tone="muted"
              selectable
            >{`${entry.pluginName} says: ${sentence}`}</Text>
          ))}
      {/* What failed is told while it can be tried again. */}
      {problem === undefined || !run.can.includes(problem.can) ? null : (
        <Text selectable>{problem.said}</Text>
      )}
    </Stack>
  );
}
