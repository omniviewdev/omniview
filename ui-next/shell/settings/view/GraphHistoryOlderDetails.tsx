import {
  Chip,
  EmptyState,
  Line,
  Notice,
  StaleIndicator,
  Stack,
  Text,
  tip,
  Avatar,
  type IdentityRef,
} from '@omniviewdev/kit';
import { GraphHistoryAdminClient } from '@omniviewdev/runtime/api';
import type {
  GraphHistoryConnectionOlderDetails,
  GraphHistoryOlderDetails as OlderDetails,
  GraphHistoryOlderDetailsDecision,
} from '@omniviewdev/runtime/models';
import { parseAppError, connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { useContext, useEffect, useRef, useState } from 'react';
import {
  runtimeConnections,
  type ConnectionsClient,
  type ListedPlugin,
} from '../connectionsService';
import { SettingsWindowShown } from '../context';
import { NotLiveMark } from '../../core/history/NotLive';
import { useCompaction } from './compaction';
import { hostCompact, hostCompactionCost, type CompactionCostSource } from './compactionCost';
import { useHistoryChanges } from './historySignal';
import { CHOICE, OLDER, OLDER_PROBLEM, SECTION } from './historyWords';
import { ORDER, rowOf } from './olderDetailsView';
import { OlderDetailsChoice, type Choice } from './OlderDetailsChoice';
import { OlderDetailsRow } from './OlderDetailsRow';
import styles from './GraphHistoryOlderDetails.module.css';

// What stands of the details the host recorded of a type before its plugin declared the type sensitive, in Settings under Resource history. Those labels and facts are still in the history and can be read there, so a person is told and
// chooses: remove them (the default, and the host does it a little at a time) or keep what was already recorded. The host removes nothing before the choice, and the choice is made in a confirm dialog that says what each does: a button on
// a row only asks. A row is one connection and one state: a mark, the types as chips, a count and a bar while a removal is under way, and at most two buttons; what a mark means is its tip.
// This draws what the host says and sends the choice it is given: the questions of a choice are the ones the row showed (a type, and the instant its details stopped being recorded from), and the host refuses a choice about a question that
// has changed.

type Level = 'h3' | 'h4';

type Listed =
  | { readonly phase: 'loading' }
  | {
      readonly phase: 'ready';
      readonly entries: readonly GraphHistoryConnectionOlderDetails[];
      readonly stale: boolean;
    }
  | { readonly phase: 'failed' };

type Decide = (
  decision: GraphHistoryOlderDetailsDecision,
) => Promise<GraphHistoryConnectionOlderDetails>;

export type GraphHistoryOlderDetailsClient = {
  /** What stands of the older details of every connection the host has something to say of. */
  readonly list: () => Promise<readonly GraphHistoryConnectionOlderDetails[]>;
  /** A person's choice to remove the older details of some types of a connection. */
  readonly remove: Decide;
  /** A person's choice to keep them (and to stop a removal that is under way). */
  readonly keep: Decide;
};

export type GraphHistoryOlderDetailsProps = {
  readonly level: Level;
  /** The host's service. Absent: the runtime's. */
  readonly client?: GraphHistoryOlderDetailsClient | undefined;
  /** The host's list of connections, for their names. Absent: the runtime's. */
  readonly connections?: ConnectionsClient | undefined;
  /** Compacts the history. Absent: the host's. */
  readonly compact?: (() => Promise<void>) | undefined;
  /** Reads what compacting asks of the disk. Absent: the host's. */
  readonly cost?: CompactionCostSource | undefined;
};

const hostClient: GraphHistoryOlderDetailsClient = {
  list: async () => GraphHistoryAdminClient.ListOlderDetails(),
  remove: async (decision) => GraphHistoryAdminClient.RemoveOlderDetails(decision),
  keep: async (decision) => GraphHistoryAdminClient.KeepOlderDetails(decision),
};

/** What a choice is about: the questions the row showed, each type and the instant its details stopped being recorded from. */
const decisionOf = (
  entry: GraphHistoryConnectionOlderDetails,
  types: readonly OlderDetails[],
): GraphHistoryOlderDetailsDecision => ({
  target: { pluginID: entry.pluginID, route: { connection: entry.connection } },
  types: types.map(({ type, stopped }) => ({ type, stopped })),
});

/** What a choice came to. `changed` is the host's refusal of a question that is another by now. */
type Outcome = 'saved' | 'changed' | 'failed';

export function GraphHistoryOlderDetails({
  level,
  client = hostClient,
  connections = runtimeConnections,
  compact = hostCompact,
  cost = hostCompactionCost,
}: GraphHistoryOlderDetailsProps) {
  const shown = useContext(SettingsWindowShown);
  return shown ? (
    <Editor level={level} client={client} connections={connections} compact={compact} cost={cost} />
  ) : null;
}

function Editor({
  level,
  client,
  connections,
  compact,
  cost,
}: Required<GraphHistoryOlderDetailsProps>) {
  // What the host says of the history, and whether it keeps this page told: the list is read again for it, and never by the clock.
  const { serial: heard, live: told } = useHistoryChanges();
  // The list is asked again when the host says another thing of the history, at once, or when the read that is waiting ends.
  const reread = useRef<(() => void) | undefined>(undefined);
  const [listed, setListed] = useState<Listed>({ phase: 'loading' });
  const [plugins, setPlugins] = useState<readonly ListedPlugin[]>([]);
  const [serial, setSerial] = useState(0);
  const [choice, setChoice] = useState<Choice>();
  const [saving, setSaving] = useState<string>();
  const [failure, setFailure] = useState<string>();
  const [notice, setNotice] = useState<'changed' | 'retry'>();
  const compaction = useCompaction(compact, cost, serial, () => {
    setSerial((n) => n + 1);
  });

  // The record, asked at once and then again when the host says that its record changed (at each step of a removal, which is what its count is), and whenever a choice was made or failed or the history was compacted, so that the list shows what the host
  // holds. A change that comes while the list is being read is read again when that ends. A list that the window is no longer told of (its events do not reach it) says so with the mark of a page that is not live, which the section draws.
  useEffect(() => {
    let live = true;
    let reading = false;
    let again = false;
    const ask = (): void => {
      if (reading) {
        again = true;
        return;
      }

      reading = true;
      client
        .list()
        .then(
          (entries) => {
            if (live) {
              setListed({ phase: 'ready', entries, stale: false });
            }
          },
          () => {
            if (live) {
              setListed((now) =>
                now.phase === 'ready' ? { ...now, stale: true } : { phase: 'failed' },
              );
            }
          },
        )
        .finally(() => {
          reading = false;
          if (live && again) {
            again = false;
            ask();
          }
        });
    };

    ask();
    reread.current = ask;
    return () => {
      live = false;
      reread.current = undefined;
    };
  }, [client, serial]);
  const heardBefore = useRef(heard);
  useEffect(() => {
    if (heardBefore.current !== heard) {
      heardBefore.current = heard;
      reread.current?.();
    }
  }, [heard]);

  // The names of the connections are for reading: a connection the host no longer lists is named by its id.
  useEffect(() => {
    let live = true;
    const ask = (): void => {
      connections.list().then(
        (listing) => {
          if (live) {
            setPlugins(listing);
          }
        },
        () => undefined,
      );
    };

    ask();
    const stop = connections.onChanged(ask);
    return () => {
      live = false;
      stop();
    };
  }, [connections]);

  /** Sends a choice about the questions a row showed and takes the host's answer into the list: the host refuses it when a question has changed since. */
  const decide = async (
    decider: Decide,
    entry: GraphHistoryConnectionOlderDetails,
    types: readonly OlderDetails[],
  ): Promise<Outcome> => {
    try {
      const answered = await decider(decisionOf(entry, types));
      setListed((now) =>
        now.phase === 'ready'
          ? {
              phase: 'ready',
              stale: false,
              entries: now.entries.map((held) =>
                held.pluginID === answered.pluginID && held.connection === answered.connection
                  ? answered
                  : held,
              ),
            }
          : now,
      );
      // A choice about a history is a choice for every connection that records into it, so the others are asked again too.
      setSerial((n) => n + 1);
      return 'saved';
    } catch (error) {
      setSerial((n) => n + 1);
      return parseAppError(error).code === 'RESET_REQUIRED' ? 'changed' : 'failed';
    }
  };

  /** The confirm dialog's press: the choice goes to the host, and the dialog stays open, with the reason, when it could not be saved. */
  const confirm = async (): Promise<void> => {
    if (choice === undefined) {
      return;
    }

    setSaving('dialog');
    setFailure(undefined);
    const outcome = await decide(
      choice.kind === 'remove' ? client.remove : client.keep,
      choice.entry,
      choice.types,
    );
    setSaving(undefined);
    if (outcome === 'failed') {
      setFailure(CHOICE.failed);
      return;
    }

    setChoice(undefined);
    setNotice(outcome === 'changed' ? 'changed' : undefined);
  };

  /** Retry asks the host to go on with a removal at once: choosing to remove what is being removed already changes nothing and wakes the loop that does it. */
  const retry = async (
    key: string,
    entry: GraphHistoryConnectionOlderDetails,
    types: readonly OlderDetails[],
  ): Promise<void> => {
    setSaving(key);
    setNotice(undefined);
    const outcome = await decide(client.remove, entry, types);
    setSaving(undefined);
    setNotice(outcome === 'saved' ? undefined : outcome === 'changed' ? 'changed' : 'retry');
  };

  if (listed.phase === 'loading') {
    return null;
  }

  if (listed.phase === 'failed') {
    return (
      <Stack gap={8}>
        <Text as={level} variant="title">
          {SECTION.older}
        </Text>
        <EmptyState
          compact
          icon="triangle-alert"
          title={OLDER_PROBLEM.listFailed}
          action={{
            label: OLDER_PROBLEM.retryList,
            onSelect: () => {
              setSerial((n) => n + 1);
            },
          }}
          {...tip(OLDER_PROBLEM.listFailedDetail)}
        />
      </Stack>
    );
  }

  const connectionName = (pluginID: string, id: string): string =>
    plugins.find(({ plugin }) => plugin === pluginID)?.connections.find((one) => one.id === id)
      ?.name ?? id;
  const identityOf = (plugin: string, key: string): IdentityRef =>
    connectionIdentity({ plugin, key, name: connectionName(plugin, key) });
  /** The other connections whose history this is, once each. */
  const sharedWith = (types: readonly OlderDetails[]): readonly IdentityRef[] => {
    const others = new Map<string, IdentityRef>();
    for (const { also } of types) {
      for (const other of also) {
        others.set(
          `${other.pluginID}\u0000${other.connection}`,
          identityOf(other.pluginID, other.connection),
        );
      }
    }

    return [...others.values()];
  };

  const shownEntries = listed.entries.filter(({ types }) => types.length > 0);
  if (shownEntries.length === 0) {
    return null;
  }

  const blocked = saving !== undefined || compaction.phase === 'running' ? OLDER.busy : undefined;
  const asked =
    choice === undefined
      ? undefined
      : {
          connection: identityOf(choice.entry.pluginID, choice.entry.connection),
          shared: sharedWith(choice.types),
        };
  return (
    <Stack gap={8}>
      <div className={styles.lane}>
        <Text as={level} variant="title">
          {SECTION.older}
        </Text>
        {listed.stale ? <StaleIndicator label={OLDER_PROBLEM.staleDetail} graceMs={0} /> : null}
        <NotLiveMark live={told} />
      </div>
      {notice === undefined ? null : (
        <Notice
          tone={notice === 'changed' ? 'warning' : 'error'}
          title={notice === 'changed' ? OLDER_PROBLEM.changed.title : OLDER_PROBLEM.retry.title}
          live="alert"
          dismiss={{
            label: OLDER_PROBLEM.dismiss,
            onDismiss: () => {
              setNotice(undefined);
            },
          }}
        >
          {notice === 'changed' ? OLDER_PROBLEM.changed.text : undefined}
        </Notice>
      )}
      <ul className={styles.groups} data-ov-stale={listed.stale ? 'true' : undefined}>
        {shownEntries.map((entry) => {
          const name = connectionName(entry.pluginID, entry.connection);
          return (
            <li key={`${entry.pluginID}\u0000${entry.connection}`} className={styles.group}>
              <Line as="div" gap={8}>
                <Avatar identity={identityOf(entry.pluginID, entry.connection)} size={16} />
                <Text as="p" variant="title" data-ov-prose="data">
                  {name}
                </Text>
                <Chip size="small" tone="muted" data-ov-prose="data">
                  {entry.pluginID}
                </Chip>
              </Line>
              <ul className={styles.rows} aria-label={OLDER.groupOf(name)}>
                {ORDER.map((state) => {
                  const types = entry.types.filter((type) => type.state === state);
                  if (types.length === 0) {
                    return null;
                  }

                  const retryKey = `retry:${entry.pluginID}\u0000${entry.connection}`;
                  return (
                    <OlderDetailsRow
                      key={state}
                      view={rowOf(state, types, sharedWith(types))}
                      connection={name}
                      blocked={blocked}
                      working={
                        saving === retryKey
                          ? 'retry'
                          : compaction.phase === 'running'
                            ? 'compact'
                            : undefined
                      }
                      compaction={compaction.phase}
                      actions={{
                        remove: () => {
                          setFailure(undefined);
                          setChoice({ kind: 'remove', entry, types });
                        },
                        keep: () => {
                          setFailure(undefined);
                          setChoice({ kind: 'keep', entry, types });
                        },
                        stop: () => {
                          setFailure(undefined);
                          setChoice({ kind: 'stop', entry, types });
                        },
                        retry: () => {
                          void retry(retryKey, entry, types);
                        },
                        compact: compaction.press,
                      }}
                    />
                  );
                })}
              </ul>
            </li>
          );
        })}
      </ul>
      {choice === undefined || asked === undefined ? null : (
        <OlderDetailsChoice
          choice={choice}
          connection={asked.connection}
          shared={asked.shared}
          saving={saving === 'dialog'}
          error={failure}
          onConfirm={() => {
            void confirm();
          }}
          onCancel={() => {
            setChoice(undefined);
          }}
        />
      )}
      {compaction.dialog}
    </Stack>
  );
}
