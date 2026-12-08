import { Button, Notice, Stack, Text, type NoticeTone } from '@omniviewdev/kit';
import { GraphHistoryClient } from '@omniviewdev/runtime/api';
import type {
  GraphHistoryConnectionOlderDetails,
  GraphHistoryOlderDetails as OlderDetails,
  GraphHistoryOlderDetailsDecision,
  GraphHistoryOlderDetailsState,
  GraphHistoryRemovalFailure,
} from '@omniviewdev/runtime/models';
import { parseAppError } from '@omniviewdev/runtime/ui/v1';
import { useContext, useEffect, useState, type ReactNode } from 'react';
import { runtimeConnections, type ConnectionsClient, type ListedPlugin } from '../connectionsService';
import { SettingsWindowShown } from '../context';
import { compactionWords, hostCompactionCost, useCompactionCost, type CompactionCostSource, type CompactionWords } from './compactionCost';
import styles from './GraphHistoryOlderDetails.module.css';

// What stands of the details the host recorded of a type before its plugin declared the type sensitive, in Settings under Resource history. Those labels and facts are still in the history and can be read there, so a person is
// told and chooses: remove them (the default, and the host does it a little at a time) or keep what was already recorded, with the plain warning that they stay readable. The host removes nothing before the choice.
// A notice says what happened (which connection, which plugin, which types, which details, and which other connections share the history) and each choice sits beside what it does: what removing deletes and what stays, and that keeping leaves
// the details readable. A removal under way says what stopping it does, which is a keeping too: what is not removed yet stays readable, and what was removed stays removed.
// This draws what the host says and sends the choice it is given: the questions of a choice are the ones the notice showed (a type, and the instant its details stopped being recorded from), and the host refuses a choice about a question that has changed.

type Level = 'h3' | 'h4';

type Listed =
  | { readonly phase: 'loading' }
  | { readonly phase: 'ready'; readonly entries: readonly GraphHistoryConnectionOlderDetails[]; readonly stale: boolean }
  | { readonly phase: 'failed' };

type Decide = (decision: GraphHistoryOlderDetailsDecision) => Promise<GraphHistoryConnectionOlderDetails>;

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
  list: async () => GraphHistoryClient.ListOlderDetails(),
  remove: async (decision) => GraphHistoryClient.RemoveOlderDetails(decision),
  keep: async (decision) => GraphHistoryClient.KeepOlderDetails(decision),
};

const hostCompact = async (): Promise<void> => GraphHistoryClient.Compact();

/** While a removal is under way the list is asked every two seconds, which is what its progress is; otherwise slowly, since only a restart or another window changes it. */
const POLL_REMOVING_MS = 2_000;
const POLL_IDLE_MS = 15_000;

const COMPACT_KEY = 'compact';
const ORDER: readonly GraphHistoryOlderDetailsState[] = ['awaiting', 'removing', 'removed', 'kept'];

const WORDS = {
  title: 'Older details',
  intro: 'A plugin can mark a type of resource sensitive. Omniview then records only its identity and relationships, and what it recorded before is listed here.',
  listFailed: 'Older details could not be listed. Whether the history holds details of a type now marked sensitive is not known.',
  stale: 'The list could not be refreshed. What is shown may be out of date.',
  choiceFailed: 'The choice could not be saved. The list shows what the host holds.',
  compactFailed: 'The history could not be compacted. It is as it was.',
  busy: 'Another choice is being saved.',
  changed: 'The older details of this type changed since you looked, so nothing was changed. The list shows what the host holds now. Choose again if you still want to.',
  remove: 'Remove older details',
  removeEffect: 'Deletes the labels and recorded details of those older versions. Identity, times and relationships stay.',
  keep: 'Keep what was already recorded',
  keepEffect: 'Older details of a type now marked sensitive stay readable in the history. Nothing new is recorded with details either way.',
  stop: 'Stop and keep the rest',
  removeAgain: 'Remove them',
  compact: 'Compact now',
} as const;

const FAILURES: Readonly<Record<GraphHistoryRemovalFailure, string>> = {
  unavailable: 'The history is not available right now. The removal goes on when it is.',
  limit: 'The history has no room to go on, so the removal paused. It goes on when there is room.',
  timedOut: 'A step took too long. The removal tries again.',
  failed: 'A step failed. The removal tries again.',
};

/** Instants are microseconds since the epoch, as decimal text; one that is not (or is empty) says nothing. */
const whenText = (instant: string): string => {
  if (!/^\d+$/.test(instant)) {
    return '';
  }

  const date = new Date(Number(BigInt(instant) / 1000n));
  return Number.isNaN(date.getTime()) ? '' : new Intl.DateTimeFormat('en-US', { dateStyle: 'medium', timeStyle: 'short' }).format(date);
};

const later = (a: string, b: string): string => (a.length === b.length ? (a < b ? b : a) : a.length < b.length ? b : a);

/** `A`, `A and B`, `A, B and C`. */
const listOf = (names: readonly string[]): string => (names.length < 2 ? (names[0] ?? '') : `${names.slice(0, -1).join(', ')} and ${names.at(-1) ?? ''}`);

const namesOf = (types: readonly OlderDetails[]): string => listOf(types.map(({ name }) => name));
const versionsOf = (n: number): string => `${n.toLocaleString('en-US')} ${n === 1 ? 'version' : 'versions'}`;
const removedIn = (types: readonly OlderDetails[]): number => types.reduce((sum, { removed }) => sum + removed, 0);
const latest = (types: readonly OlderDetails[], pick: (type: OlderDetails) => string): string => whenText(types.map(pick).reduce(later, ''));

const titleOf = (state: GraphHistoryOlderDetailsState, types: readonly OlderDetails[]): string => {
  switch (state) {
    case 'awaiting':
      return `Older details of ${namesOf(types)} ${types.every(({ recorded }) => recorded !== undefined) ? 'are still' : 'may still be'} in the history.`;
    case 'removing':
      return 'Removing older details.';
    case 'removed':
      return 'Older details removed.';
    case 'kept':
      return 'Older details kept.';
  }
};

/** A question about one history is also the question of every connection that records into it: the history has one answer, and a choice is for all of them. */
const sharedText = (others: readonly string[]): string =>
  others.length === 0 ? '' : `This is also the history of ${listOf(others)}, so a choice here is a choice for ${others.length === 1 ? 'that connection' : 'those connections'} too.`;

/** The older details of a connection that records into another history now are still in the one it used before. */
const previousText = (types: readonly OlderDetails[]): string => {
  const earlier = types.filter(({ previous }) => previous);
  return earlier.length === 0 ? '' : `The older details of ${namesOf(earlier)} are in the history this connection used before: it records into another one now.`;
};

const awaitingText = (plugin: string, types: readonly OlderDetails[], shared: readonly string[]): string => {
  const at = latest(types, ({ stopped }) => stopped);
  const was = at === '' ? 'recorded earlier' : `recorded before ${at}`;
  const known = types.every(({ recorded }) => recorded !== undefined);
  return [
    `${plugin} now marks ${namesOf(types)} sensitive, so from now on Omniview records only the identity and relationships of ${types.length === 1 ? 'its' : 'their'} resources: no labels and no details.`,
    known
      ? `Labels and details ${was} can still be read there.`
      : `The history may hold labels and details ${was}: Omniview cannot tell, because the history was written before it kept a record of how it recorded each type. If it does, they can be read there.`,
    previousText(types),
    sharedText(shared),
    'Nothing is removed until you choose.',
  ]
    .filter((sentence) => sentence !== '')
    .join(' ');
};

const removingText = (types: readonly OlderDetails[], shared: readonly string[]): string => {
  const n = removedIn(types);
  const failure = types.map((type) => type.failure).find((reason) => reason !== undefined);
  const begun = n > 0 || failure !== undefined || types.some(({ before }) => before !== '');
  return [
    begun
      ? `${versionsOf(n)} of ${namesOf(types)} ${n === 1 ? 'has lost its' : 'have lost their'} labels and details so far. It goes on a little at a time while Omniview runs, and after a restart.`
      : `Nothing has been removed yet. The removal begins as soon as no connection to this history records details of ${namesOf(types)}, then goes on a little at a time while Omniview runs, and after a restart.`,
    failure === undefined ? '' : FAILURES[failure],
    previousText(types),
    sharedText(shared),
    `If you stop it, the older details that are not removed yet stay readable in the history${n === 0 ? '' : ', and what was removed stays removed'}.`,
  ]
    .filter((sentence) => sentence !== '')
    .join(' ');
};

const removedText = (types: readonly OlderDetails[], words: CompactionWords, shared: readonly string[]): string => {
  const n = removedIn(types);
  const on = latest(types, ({ finished }) => finished);
  const gone = types.every(({ compacted }) => compacted);
  return [
    `${on === '' ? '' : `On ${on}, `}${versionsOf(n)} of ${namesOf(types)} ${n === 1 ? 'lost its' : 'lost their'} labels and details.`,
    gone ? 'The removed details are gone from the history’s files too.' : 'The removed details may stay in the history’s files until the history is compacted.',
    gone ? '' : words.brief,
    previousText(types),
    sharedText(shared),
  ]
    .filter((sentence) => sentence !== '')
    .join(' ');
};

const keptText = (types: readonly OlderDetails[], shared: readonly string[]): string => {
  const on = latest(types, ({ decided }) => decided);
  const n = removedIn(types);
  return [
    n === 0
      ? `You chose${on === '' ? '' : ` on ${on}`} to keep the older labels and details of ${namesOf(types)}. They stay readable in the history.`
      : `You chose${on === '' ? '' : ` on ${on}`} to keep the rest of the older labels and details of ${namesOf(types)}. ${versionsOf(n)} already ${n === 1 ? 'lost its' : 'lost their'} labels and details and stay${n === 1 ? 's' : ''} removed. The rest stay readable in the history.`,
    'You can still remove them.',
    previousText(types),
    sharedText(shared),
  ]
    .filter((sentence) => sentence !== '')
    .join(' ');
};

const toneOf = (state: GraphHistoryOlderDetailsState, types: readonly OlderDetails[]): NoticeTone => {
  switch (state) {
    case 'awaiting':
      return 'warning';
    case 'removing':
      return types.some(({ failure }) => failure !== undefined) ? 'warning' : 'info';
    case 'removed':
      return 'success';
    case 'kept':
      return 'info';
  }
};

const textOf = (state: GraphHistoryOlderDetailsState, plugin: string, types: readonly OlderDetails[], words: CompactionWords, shared: readonly string[]): string => {
  switch (state) {
    case 'awaiting':
      return awaitingText(plugin, types, shared);
    case 'removing':
      return removingText(types, shared);
    case 'removed':
      return removedText(types, words, shared);
    case 'kept':
      return keptText(types, shared);
  }
};

export function GraphHistoryOlderDetails({ level, client = hostClient, connections = runtimeConnections, compact = hostCompact, cost = hostCompactionCost }: GraphHistoryOlderDetailsProps) {
  const shown = useContext(SettingsWindowShown);
  return shown ? <Editor level={level} client={client} connections={connections} compact={compact} cost={cost} /> : null;
}

function Editor({ level, client, connections, compact, cost }: Required<GraphHistoryOlderDetailsProps>) {
  const [listed, setListed] = useState<Listed>({ phase: 'loading' });
  const [plugins, setPlugins] = useState<readonly ListedPlugin[]>([]);
  const [serial, setSerial] = useState(0);
  const [pending, setPending] = useState<string>();
  const [problem, setProblem] = useState<string>();
  const removing = listed.phase === 'ready' && listed.entries.some(({ types }) => types.some(({ state }) => state === 'removing'));
  const words = compactionWords(useCompactionCost(cost, serial));

  // The record, asked at once and then again by the time above, and whenever a choice failed or the history was compacted, so that the list shows what the host holds.
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const ask = (): void => {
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
              setListed((now) => (now.phase === 'ready' ? { ...now, stale: true } : { phase: 'failed' }));
            }
          },
        )
        .finally(() => {
          if (live) {
            timer = setTimeout(ask, removing ? POLL_REMOVING_MS : POLL_IDLE_MS);
          }
        });
    };

    ask();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [client, removing, serial]);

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

  const choose = async (key: string, decide: Decide, entry: GraphHistoryConnectionOlderDetails, types: readonly OlderDetails[]): Promise<void> => {
    setPending(key);
    setProblem(undefined);
    try {
      // The choice is about the questions the notice showed: the host refuses it when one has changed since.
      const answered = await decide({
        target: { pluginID: entry.pluginID, route: { connection: entry.connection } },
        types: types.map(({ type, stopped }) => ({ type, stopped })),
      });
      setListed((now) =>
        now.phase === 'ready'
          ? { phase: 'ready', stale: false, entries: now.entries.map((held) => (held.pluginID === answered.pluginID && held.connection === answered.connection ? answered : held)) }
          : now,
      );
      // A choice about a history is a choice for every connection that records into it, so the others are asked again too.
      setSerial((n) => n + 1);
    } catch (error) {
      setProblem(parseAppError(error).code === 'RESET_REQUIRED' ? WORDS.changed : WORDS.choiceFailed);
      setSerial((n) => n + 1);
    }

    setPending(undefined);
  };

  const compacting = async (): Promise<void> => {
    setPending(COMPACT_KEY);
    setProblem(undefined);
    try {
      await compact();
      setSerial((n) => n + 1);
    } catch {
      setProblem(WORDS.compactFailed);
    }

    setPending(undefined);
  };

  if (listed.phase === 'loading') {
    return null;
  }

  if (listed.phase === 'failed') {
    return (
      <Stack gap={8}>
        <Text as={level} variant="title">{WORDS.title}</Text>
        <Notice tone="warning" live="alert">{WORDS.listFailed}</Notice>
      </Stack>
    );
  }

  const connectionName = (pluginID: string, id: string): string => plugins.find(({ plugin }) => plugin === pluginID)?.connections.find((one) => one.id === id)?.name ?? id;
  const nameOf = (entry: GraphHistoryConnectionOlderDetails): string => connectionName(entry.pluginID, entry.connection);
  /** The other connections whose history this is, once each, by name. */
  const sharedWith = (types: readonly OlderDetails[]): readonly string[] => {
    const others = new Map<string, string>();
    for (const { also } of types) {
      for (const other of also) {
        others.set(`${other.pluginID}\u0000${other.connection}`, connectionName(other.pluginID, other.connection));
      }
    }

    return [...others.values()];
  };

  const shownEntries = listed.entries.filter(({ types }) => types.length > 0);
  if (shownEntries.length === 0) {
    return null;
  }

  const blocked = pending === undefined ? undefined : WORDS.busy;
  // What a group offers: a notice's own commands for a type that is being removed, removed or kept, and for a type that awaits a choice the two choices, each beside what it does.
  const controlsOf = (state: GraphHistoryOlderDetailsState, entry: GraphHistoryConnectionOlderDetails, types: readonly OlderDetails[]): { readonly actions: ReactNode; readonly choices: ReactNode } => {
    const key = `${entry.pluginID}\u0000${entry.connection}\u0000${state}`;
    const act = (label: string, decide: Decide, variant: 'primary' | 'secondary'): ReactNode => (
      <Button
        variant={variant}
        size="compact"
        busy={pending === key}
        disabledReason={blocked}
        onClick={() => {
          void choose(key, decide, entry, types);
        }}
      >
        {label}
      </Button>
    );
    switch (state) {
      case 'awaiting':
        return {
          actions: undefined,
          choices: (
            <div className={styles.choices}>
              {act(WORDS.remove, client.remove, 'primary')}
              <Text as="p">{WORDS.removeEffect}</Text>
              {act(WORDS.keep, client.keep, 'secondary')}
              <Text as="p">{WORDS.keepEffect}</Text>
            </div>
          ),
        };
      case 'removing':
        return { actions: act(WORDS.stop, client.keep, 'secondary'), choices: null };
      case 'kept':
        return { actions: act(WORDS.removeAgain, client.remove, 'secondary'), choices: null };
      case 'removed':
        return {
          actions: types.every(({ compacted }) => compacted) ? undefined : (
            <Button
              size="compact"
              busy={pending === COMPACT_KEY}
              disabledReason={blocked}
              onClick={() => {
                void compacting();
              }}
            >
              {WORDS.compact}
            </Button>
          ),
          choices: null,
        };
    }
  };

  return (
    <Stack gap={12}>
      <Stack gap={4}>
        <Text as={level} variant="title">{WORDS.title}</Text>
        <Text as="p" variant="caption" tone="muted">{WORDS.intro}</Text>
      </Stack>
      {listed.stale ? <Notice tone="warning" live="alert">{WORDS.stale}</Notice> : null}
      {problem === undefined ? null : <Notice tone="error" live="alert">{problem}</Notice>}
      {shownEntries.map((entry) => (
        <Stack key={`${entry.pluginID}\u0000${entry.connection}`} gap={12}>
          <Stack gap={4}>
            <Text as="p" variant="title">{nameOf(entry)}</Text>
            <Text as="p" variant="caption" tone="muted">{`A connection of the ${entry.pluginID} plugin`}</Text>
          </Stack>
          {ORDER.map((state) => {
            const types = entry.types.filter((type) => type.state === state);
            if (types.length === 0) {
              return null;
            }

            const { actions, choices } = controlsOf(state, entry, types);
            return (
              <Stack key={state} gap={8}>
                <Notice tone={toneOf(state, types)} title={titleOf(state, types)} actions={actions}>
                  {textOf(state, entry.pluginID, types, words, sharedWith(types))}
                </Notice>
                {choices}
              </Stack>
            );
          })}
        </Stack>
      ))}
    </Stack>
  );
}
