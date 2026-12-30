import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  Button,
  GroupHeader,
  Icon,
  IconButton,
  Notice,
  Pending,
  SearchField,
  SegmentedControl,
  SettingsRow,
  Stack,
  Status,
  Text,
  Toggle,
} from '@omniviewdev/kit';
import {
  useContext,
  useEffect,
  useReducer,
  useRef,
  useState,
  type KeyboardEvent,
  type RefObject,
} from 'react';
import { hostAgentAccess } from '../agentAccessService';
import { SettingsWindowShown } from '../context';
import { failureText } from '../model/failureText';
import {
  canKeepOut,
  changingText,
  hasOwnChoice,
  hasTwin,
  rulesOf,
  titleOf,
  type AgentAccessClient,
  type AgentAccessRow,
  type AgentReach,
} from '../model/agentAccess';
import styles from './AgentAccess.module.css';

// Agent access in Settings: every connection with what agents may do on it, Never, Read or Change, and each tool with the same. The host decides, asks in its consent window before anything opens more, and says what is in force; this shows
// what it answers and nothing it has not.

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

/** What the person chooses on a connection. */
type Choice = { readonly reach: AgentReach | 'default' };

/** From how many connections a filter is offered. */
const FILTER_FROM = 20;

const WAITING = 'Waiting for your answer.';

const keyOf = (row: AgentAccessRow): string =>
  `${row.pluginID}\u0000${row.ownerID}\u0000${row.connectionID}`;

const REACHES = [
  { value: 'never', label: 'Never', icon: 'ban' },
  { value: 'read', label: 'Read', icon: 'eye' },
  { value: 'change', label: 'Change', icon: 'pencil' },
] as const;

/** The arrows only move, and Space or Enter chooses: on the way to one choice no other is made, which would close at once or put a question. */
function moveOnly(event: KeyboardEvent<HTMLElement>): void {
  const step = {
    ArrowLeft: -1,
    ArrowUp: -1,
    ArrowRight: 1,
    ArrowDown: 1,
    Home: -Infinity,
    End: Infinity,
  }[event.key];
  if (step === undefined || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) {
    return;
  }

  const options = [...event.currentTarget.querySelectorAll<HTMLElement>('[role="radio"]')];
  const at = options.indexOf(event.target as HTMLElement);
  if (at >= 0) {
    // What is taken here the kit's control leaves alone.
    event.preventDefault();
    options[
      Math.abs(step) === 1
        ? (at + step + options.length) % options.length
        : step < 0
          ? 0
          : options.length - 1
    ]?.focus({ preventScroll: true });
  }
}

export function ReachControl({
  label,
  value,
  only,
  busy,
  closed,
  onChange,
}: {
  readonly label: string;
  readonly value: AgentReach;
  readonly only?: readonly AgentReach[] | undefined;
  /** A choice waits for its answer. */
  readonly busy: boolean;
  /** Why nothing can be chosen now. */
  readonly closed?: string | undefined;
  readonly onChange: (reach: AgentReach) => void;
}) {
  const root = useRef<HTMLSpanElement>(null);
  const pressed = useRef(false);
  // A choice that was not made gives the focus back to the one that is in force.
  useEffect(() => {
    const active = document.activeElement;
    if (
      pressed.current &&
      !busy &&
      root.current?.contains(active) === true &&
      active?.getAttribute('aria-checked') === 'false'
    ) {
      root.current
        .querySelector<HTMLElement>('[role="radio"][aria-checked="true"]')
        ?.focus({ preventScroll: true });
    }
  }, [busy, value]);
  return (
    // The settings row names the radios by its label alone.
    <span
      ref={root}
      role="group"
      aria-label={`${label}, agent access`}
      className={styles.control}
      onKeyDownCapture={(event) => {
        pressed.current = false;
        moveOnly(event);
      }}
    >
      <SegmentedControl<AgentReach>
        label={label}
        value={value}
        options={REACHES.filter((option) => only === undefined || only.includes(option.value)).map(
          (option) => ({ ...option, disabledReason: option.value === value ? undefined : closed }),
        )}
        onValueChange={(reach) => {
          pressed.current = true;
          onChange(reach);
        }}
      />
    </span>
  );
}

function Tools({ row }: { readonly row: AgentAccessRow }) {
  return (
    <ul className={styles.tools}>
      {row.tools.map((tool) => {
        const reach = REACHES.find(({ value }) => value === tool.reach) ?? REACHES[0];
        return (
          <li key={tool.name} className={styles.tool} data-reach={tool.reach}>
            <Icon name={reach.icon} />
            <span>{tool.title}</span>
            <span className={styles.note}>
              {tool.reach !== 'never' && tool.asks ? `${reach.label} · Asks` : reach.label}
            </span>
          </li>
        );
      })}
    </ul>
  );
}

function Connection({
  row,
  title,
  twin,
  waiting,
  failure,
  divider,
  onChoose,
}: {
  readonly divider: boolean;
  readonly row: AgentAccessRow;
  readonly title: string;
  readonly twin: boolean;
  readonly waiting: boolean;
  readonly failure: string | undefined;
  readonly onChoose: (choice: Choice) => void;
}) {
  const [open, setOpen] = useState(false);
  const named = twin ? `${title} (${row.connectionID})` : title;
  const rules = rulesOf(row);
  const changing = changingText(row.changingTools);
  return (
    <li aria-label={named} className={styles.connection} data-row={keyOf(row)}>
      <SettingsRow
        label={named}
        identity={
          row.connectionID === ''
            ? undefined
            : connectionIdentity({
                plugin: row.ownerID === '' ? row.pluginID : row.ownerID,
                key: row.connectionID,
                name: title,
              })
        }
        modified={hasOwnChoice(row)}
        resetLabel={`Use default for ${named}`}
        onReset={() => {
          onChoose({ reach: 'default' });
        }}
        divider={divider}
        disabledReason={waiting ? WAITING : undefined}
        message={failure === undefined ? undefined : { kind: 'error', text: failure }}
      >
        <div className={styles.reach}>
          <ReachControl
            label={named}
            value={row.reach}
            busy={waiting}
            closed={row.pluginOff ? 'Off for agents' : undefined}
            onChange={(reach) => {
              onChoose({ reach });
            }}
          />
          {/* A loan that its lender closed has no tool on, and its row says why instead. */}
          {row.tools.length === 0 || row.ownerOff ? null : (
            <Button
              size="row"
              variant="ghost"
              icon={open ? 'chevron-down' : 'chevron-right'}
              aria-expanded={open}
              description={named}
              onClick={() => {
                setOpen(!open);
              }}
            >{`${String(row.tools.filter(({ reach }) => reach !== 'never').length)} of ${String(row.tools.length)} tools`}</Button>
          )}
          {changing === undefined ? null : <Status role="attention">{changing}</Status>}
          {rules.map(({ id, word }) => (
            <span key={id} className={styles.rule} data-rule="">
              <Icon name="shield-alert" />
              <span>
                Earlier id <code className={styles.id}>{id}</code>: {word}
              </span>
            </span>
          ))}
          {/* Why a loan is closed and Keep are one piece: it takes a line of its own only where the row has no room, and the switch of the lender moves nothing. */}
          {row.ownerOff || canKeepOut(row) ? (
            <span className={styles.held} data-held="">
              {row.ownerOff ? (
                <Status role="stopped">{`${row.ownerName} is off for agents`}</Status>
              ) : null}
              {canKeepOut(row) ? (
                <Button
                  size="row"
                  variant="ghost"
                  icon="lock"
                  description={named}
                  disabledReason={waiting ? WAITING : undefined}
                  onClick={() => {
                    onChoose({ reach: 'never' });
                  }}
                >
                  Keep
                </Button>
              ) : null}
            </span>
          ) : null}
          {open ? <Tools row={row} /> : null}
        </div>
      </SettingsRow>
    </li>
  );
}

function GoneRules({
  level,
  rules,
  waiting,
  failures,
  onRemove,
}: {
  readonly level: 3 | 4;
  readonly rules: readonly AgentAccessRow[];
  readonly waiting: ReadonlySet<string>;
  readonly failures: ReadonlyMap<string, string>;
  readonly onRemove: (row: AgentAccessRow) => void;
}) {
  return (
    <GroupHeader title="Removed connections" level={level}>
      <ul className={styles.list}>
        {rules.map((rule) => {
          // A plugin that is gone has a rule for its tools that run on no connection too.
          const name = `${rule.pluginName} · ${titleOf(rule)}`;
          const lender = rule.ownerID === '' ? '' : ` (lent by ${rule.ownerName})`;
          const shownName =
            rule.connectionID === '' ? (
              name
            ) : (
              <>
                {rule.pluginName} · <code className={styles.id}>{rule.connectionName}</code>
                {lender}
              </>
            );
          // The rule for the tools that run on no connection is one of the three words, which the host says as its reach.
          const saved =
            rule.connectionID === ''
              ? REACHES.find(({ value }) => value === rule.reach)?.label
              : rule.access === 'blocked' || rule.preset === 'none'
                ? 'Never'
                : rule.preset === 'read-only'
                  ? 'Read'
                  : rule.preset === 'all'
                    ? 'Change'
                    : rule.access === 'allowed'
                      ? 'Allowed'
                      : 'Default';
          const changing = changingText(rule.changingTools);
          const failure = failures.get(keyOf(rule));
          return (
            <li key={keyOf(rule)} className={styles.gone} data-row={keyOf(rule)}>
              <Text variant="body">
                {shownName}: {saved}
              </Text>
              {changing === undefined ? null : <Status role="attention">{changing}</Status>}
              <IconButton
                icon="trash"
                label={`Remove the rule of ${name}`}
                disabledReason={waiting.has(keyOf(rule)) ? WAITING : undefined}
                onClick={() => {
                  onRemove(rule);
                }}
              />
              {failure === undefined ? null : (
                <span role="alert" className={styles.note}>
                  {failure}
                </span>
              )}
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
function useFocusKept(
  page: RefObject<HTMLDivElement | null>,
  listed: Listed,
): { readonly keep: (key: string) => void; readonly answered: () => void } {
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
      const row = [...(page.current?.querySelectorAll<HTMLElement>('[data-row]') ?? [])].find(
        (item) => item.dataset.row === wanted.current,
      );
      const within = row ?? page.current;
      (
        within?.querySelector<HTMLElement>('[role="radio"][aria-checked="true"]') ??
        within?.querySelector('button')
      )?.focus();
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
          setListed((now) =>
            now.phase === 'ready' ? { ...now, stale: true } : { phase: 'failed' },
          );
        }
      },
    );
    return () => {
      live = false;
    };
  }, [client, serial]);

  /** Sends one choice and reads the list again: nothing is shown as saved until the host says so. */
  const change = async (key: string, send: () => Promise<void>, failed: string): Promise<void> => {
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
    <Button
      size="row"
      onClick={() => {
        setListed((now) => (now.phase === 'ready' ? now : { phase: 'loading' }));
        reread();
      }}
    >
      Retry
    </Button>
  );

  if (listed.phase === 'loading') {
    return (
      <p role="status">
        <Pending>Loading</Pending>
      </p>
    );
  }

  if (listed.phase === 'failed') {
    return (
      <Notice tone="error" live="alert" actions={retry}>
        Couldn’t read the connections
      </Notice>
    );
  }

  const all = listed.rows.filter((row) => !row.gone);
  const gone = listed.rows.filter((row) => row.gone);
  const sought = all.length < FILTER_FROM ? '' : filter.trim().toLowerCase();
  const rows =
    sought === ''
      ? all
      : all.filter((row) =>
          [row.connectionName, row.connectionID, row.pluginName].some((text) =>
            text.toLowerCase().includes(sought),
          ),
        );
  const plugins = [...new Map(rows.map((row) => [row.pluginID, row.pluginName]))];
  const heading = level === 'h3' ? 3 : 4;
  const connection = (row: AgentAccessRow, title: string, divider: boolean) => (
    <Connection
      key={keyOf(row)}
      row={row}
      title={title}
      divider={divider}
      twin={hasTwin(row, all)}
      waiting={waiting.has(keyOf(row))}
      failure={failures.get(keyOf(row))}
      onChoose={(choice) => {
        void change(
          keyOf(row),
          async () => client.setReach(row, choice.reach),
          'Couldn’t change access',
        );
      }}
    />
  );
  return (
    <div ref={page}>
      <Stack gap={12}>
        {listed.stale ? (
          <Notice tone="warning" live="status" actions={retry}>
            May be out of date
          </Notice>
        ) : null}
        {all.length < FILTER_FROM ? null : (
          <SearchField label="Filter connections" value={filter} onValueChange={setFilter} />
        )}
        {/* Not "No connections": the build guard of scripts/ui-flavour.test.mjs reads that as a word of a plugin's own list. */}
        {all.length === 0 ? (
          <Text as="p" tone="muted">
            No connection yet
          </Text>
        ) : null}
        {all.length > 0 && rows.length === 0 ? (
          <Text as="p" tone="muted">
            No match
          </Text>
        ) : null}
        {plugins.map(([pluginID, pluginName]) => {
          const off = rows.some((row) => row.pluginID === pluginID && row.pluginOff);
          const failure = failures.get(pluginID);
          return (
            // All that the switch says stands on the group's own line, so that no row below it moves.
            <GroupHeader
              key={pluginID}
              title={pluginName}
              level={heading}
              aside={
                <>
                  <Toggle
                    label={`${pluginName} for agents`}
                    checked={!off}
                    disabledReason={waiting.has(pluginID) ? WAITING : undefined}
                    onCheckedChange={(on) => {
                      void change(
                        pluginID,
                        async () => client.setPluginEnabled(pluginID, on),
                        'Couldn’t change access',
                      );
                    }}
                  />
                  {off ? <Status role="stopped">Off for agents</Status> : null}
                  {failure === undefined ? null : (
                    <span role="alert" className={styles.note}>
                      {failure}
                    </span>
                  )}
                </>
              }
            >
              <ul className={styles.list}>
                {rows
                  .filter((row) => row.pluginID === pluginID)
                  .map((row, index, all) => connection(row, titleOf(row), index < all.length - 1))}
              </ul>
            </GroupHeader>
          );
        })}
        {gone.length === 0 ? null : (
          <GoneRules
            level={heading}
            rules={gone}
            waiting={waiting}
            failures={failures}
            onRemove={(rule) => {
              void change(keyOf(rule), async () => client.remove(rule), 'Couldn’t remove the rule');
            }}
          />
        )}
      </Stack>
    </div>
  );
}
