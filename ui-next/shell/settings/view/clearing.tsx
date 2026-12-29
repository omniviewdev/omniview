import {
  Badge,
  Button,
  IconButton,
  Notice,
  menuTrigger,
  tip,
  useMenu,
  type MenuItem,
} from '@omniviewdev/kit';
import type { GraphHistoryConnectionClear } from '@omniviewdev/runtime/models';
import { parseAppError, connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import type { GraphHistoryClearClient } from './clearClient';
import { ClearChoice, type ChoiceConnection } from './ClearChoice';
import { ClearLine } from './ClearLine';
import { clearViewOf } from './clearView';
import { CompactionNumbers, useCompaction } from './compaction';
import type { CompactionCostSource } from './compactionCost';
import { CHOICE, CLEAR, CLEAR_PROBLEM, COMPACTION } from './historyWords';
import { whenText } from './olderDetailsView';

// Clearing the recorded history of a connection, as the Recorded connections rows offer it: one small control on a row whose history the host knows (its recording on or off) that opens the row's menu, the line under the row once the host
// has begun, the confirm dialogs of a choice to clear and of a choice to stop a clearing that cannot go on, and the one mark of the section when the host lost its record. The host knows which connections have the same history and says so;
// the dialog names them, and what is sent names exactly the ones it showed, so that the host refuses a choice about a history that other connections share by then. The host deletes a little at a time and tells the window at each step that its record
// changed, so the list is read again then, which is its progress: nothing asks the host by the clock.

/** What tells a connection from every other connection of every plugin. It is written as data, not joined, so that no id can run into another, and it is safe as the key of a menu. */
const keyOf = (plugin: string, connection: string): string => JSON.stringify([plugin, connection]);

/**
 * What a choice came to. `changed` is the host's refusal of a choice about a history that other connections share by now. `going` is its refusal of a stop of a clearing that went on since the person looked, because the loop tried
 * it again and a step succeeded: nothing was chosen, nothing changed in what the connections share, and the list the host is asked again says what the row is.
 */
type Outcome = 'saved' | 'changed' | 'going' | 'failed';

/** The outcome of a choice the host refused, from the code it refused it with. */
const refusedAs = (code: string | undefined): Outcome => {
  if (code === 'RESET_REQUIRED') {
    return 'changed';
  }

  return code === 'CONFLICT' ? 'going' : 'failed';
};

/** What a person chose and is asked to confirm: to clear the history of a connection, or to stop a clearing that cannot go on. The row as the person saw it is kept: what is sent is what the dialog showed. */
type Choice = { readonly kind: 'clear' | 'stop'; readonly entry: GraphHistoryConnectionClear };

/** A history that can be cleared now: the host knows it, and it is not being cleared. */
const offered = (
  entry: GraphHistoryConnectionClear | undefined,
): entry is GraphHistoryConnectionClear =>
  entry !== undefined && entry.clearable && entry.state !== 'clearing';

/** A connection a person removed whose history the host keeps: what a window lists it by, under the name it had, or its id when the host kept none. */
export type RemovedConnection = {
  readonly plugin: string;
  readonly connection: string;
  readonly name: string;
};

export type Clearing = {
  /** The small control of a row that opens its menu, where Clear history is: nothing when the host knows no history of the connection that can be cleared now, or it is being cleared. */
  readonly menu: (plugin: string, connection: string, name: string) => ReactNode;
  /** The line that says how far the clearing of the history of a connection has gone, or that it was cleared, or stopped: nothing when none. */
  readonly line: (plugin: string, connection: string, name: string) => ReactNode;
  /** The mark of the section when the host could not read its record of choices and clearings: nothing when it could. */
  readonly lost: ReactNode;
  /** The connections a person removed whose history the host keeps and that no plugin lists: one a plugin lists again is listed, in its row and in every dialog, and is not among them. */
  readonly removed: readonly RemovedConnection[];
  /** The one banner of a choice, or nothing. */
  readonly notice: ReactNode;
  /** The confirm dialog while a person is choosing, else nothing. */
  readonly dialog: ReactNode;
};

/**
 * The compaction beside a history that was cleared and may still hold what was deleted in its files: what compacting needs and what the disk has free, and the button. It is one instance for each such line, so that a line that is not
 * drawn asks nothing of the host.
 */
function ClearCompaction({
  connection,
  compact,
  cost,
  serial,
  onCompacted,
}: {
  readonly connection: string;
  readonly compact: () => Promise<void>;
  readonly cost: CompactionCostSource;
  readonly serial: number;
  readonly onCompacted: () => void;
}) {
  const compaction = useCompaction(compact, cost, serial, onCompacted);
  const running = compaction.phase === 'running';
  return (
    <>
      <CompactionNumbers figures={compaction.figures} />
      {compaction.phase === 'failed' ? (
        <Badge
          icon="status-warning"
          tone="warning"
          label={COMPACTION.failed}
          detail={COMPACTION.failedDetail}
        />
      ) : null}
      <Button
        size="row"
        busy={running}
        description={CLEAR.describe(COMPACTION.button, connection)}
        disabledReason={running ? COMPACTION.runningDetail : undefined}
        onClick={compaction.press}
      >
        {compaction.phase === 'failed' ? COMPACTION.retry : COMPACTION.button}
      </Button>
      {compaction.dialog}
    </>
  );
}

/**
 * The clearing of the histories of the connections a page lists. `client` is the host's service; absent, nothing is offered and nothing is asked. `nameOf` is the name a plugin gave a connection, or undefined when no plugin lists it, which is what tells a connection that was removed from one that was added again;
 * `compact` and `cost` are the compaction's, for a history that was cleared, or stopped, and may still hold what was deleted in its files.
 */
export function useClearing(
  client: GraphHistoryClearClient | undefined,
  nameOf: (plugin: string, connection: string) => string | undefined,
  compact: () => Promise<void>,
  cost: CompactionCostSource,
  heard: number,
): Clearing {
  const [entries, setEntries] = useState<ReadonlyMap<string, GraphHistoryConnectionClear>>(
    new Map(),
  );
  const [serial, setSerial] = useState(0);
  const [choice, setChoice] = useState<Choice>();
  const [saving, setSaving] = useState<string>();
  const [failure, setFailure] = useState<string>();
  const [notice, setNotice] = useState<'changed' | 'retry'>();
  const [lostAt, setLostAt] = useState('');
  // The list is asked again when the host says another thing of the history, at once, or when the read that is waiting ends.
  const asked = useRef<(() => void) | undefined>(undefined);

  // What the host says, asked at once and then again when the host says that its record changed, and whenever a choice was made or failed or a history was compacted. A change that comes while the list is being read is read again when that ends.
  useEffect(() => {
    if (client === undefined) {
      return undefined;
    }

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
          (listed) => {
            if (live) {
              setEntries(
                new Map(listed.map((entry) => [keyOf(entry.pluginID, entry.connection), entry])),
              );
            }
          },
          () => undefined,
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
    asked.current = ask;
    return () => {
      live = false;
      asked.current = undefined;
    };
  }, [client, serial]);
  const told = useRef(heard);
  useEffect(() => {
    if (told.current !== heard) {
      told.current = heard;
      asked.current?.();
    }
  }, [heard]);

  // Whether the host lost its record: asked once, since the host reads its record when it starts and never again.
  useEffect(() => {
    if (client === undefined) {
      return undefined;
    }

    let live = true;
    client.lost().then(
      (loss) => {
        if (live) {
          setLostAt(loss.unreadable);
        }
      },
      () => undefined,
    );
    return () => {
      live = false;
    };
  }, [client]);

  /** Sends what a person chose about the history a row showed, and takes the host's answer into the list. A choice to clear names the connections the row showed as having the history. */
  const send = async (
    kind: 'clear' | 'stop' | 'retry',
    entry: GraphHistoryConnectionClear,
  ): Promise<Outcome> => {
    if (client === undefined) {
      return 'failed';
    }

    const target = { pluginID: entry.pluginID, route: { connection: entry.connection } };
    // The call is chosen before the try: the compiler does not take a conditional inside one.
    const call = async (): Promise<GraphHistoryConnectionClear> => {
      if (kind === 'clear') {
        return client.clear({
          target,
          also: entry.also.map(({ pluginID, connection }) => ({ pluginID, connection })),
        });
      }

      return kind === 'stop' ? client.stop(target) : client.retry(target);
    };

    try {
      const answered = await call();
      setEntries((now) =>
        new Map(now).set(keyOf(answered.pluginID, answered.connection), answered),
      );
      setSerial((n) => n + 1);
      return 'saved';
    } catch (error) {
      setSerial((n) => n + 1);
      return refusedAs(parseAppError(error).code);
    }
  };

  /** The confirm dialog's press: the choice goes to the host, and the dialog stays open, with the reason, when it could not be saved. */
  const confirm = async (): Promise<void> => {
    if (choice === undefined) {
      return;
    }

    setSaving('dialog');
    setFailure(undefined);
    const outcome = await send(choice.kind, choice.entry);
    setSaving(undefined);
    if (outcome === 'failed') {
      setFailure(CHOICE.failed);
      return;
    }

    setChoice(undefined);
    setNotice(outcome === 'changed' ? 'changed' : undefined);
  };

  /** Retry asks the host to go on with a clearing at once: it changes nothing and wakes the loop that does it. */
  const retry = async (entry: GraphHistoryConnectionClear, key: string): Promise<void> => {
    setSaving(key);
    setNotice(undefined);
    const outcome = await send('retry', entry);
    setSaving(undefined);
    setNotice(outcome === 'saved' ? undefined : 'retry');
  };

  const blocked = saving === undefined ? undefined : CLEAR.busy;
  // One menu serves every row. Its items are made for the row that opens it, from what the host said last; an open menu is dismissed when the rows that offer one change, or a choice is being saved, and not each time the list is asked.
  const offeredKeys = [...entries]
    .filter(([, entry]) => offered(entry))
    .map(([key]) => key)
    .sort();
  const menu = useMenu(
    (key): readonly MenuItem[] => {
      const entry = key === undefined ? undefined : entries.get(key);
      if (!offered(entry)) {
        return [];
      }

      return [
        {
          kind: 'action',
          id: 'clear',
          label: CLEAR.item,
          icon: 'eraser',
          destructive: true,
          disabled: blocked,
          onSelect: () => {
            setFailure(undefined);
            setChoice({ kind: 'clear', entry });
          },
        },
      ];
    },
    `${offeredKeys.join('|')}\u0000${blocked ?? ''}`,
  );

  /** Whether a connection was removed and no plugin lists it. The host's record says a connection was removed until it records again, and a connection a plugin lists again is listed, in its row and in every dialog, whatever the record says. */
  const goneOf = (plugin: string, connection: string): boolean =>
    entries.get(keyOf(plugin, connection))?.gone === true &&
    nameOf(plugin, connection) === undefined;

  /** The name the dialog says of a connection: its plugin's, or the one a removed connection had when it was removed, and its id when it has neither. */
  const labelOf = (plugin: string, connection: string): string => {
    const listed = nameOf(plugin, connection);
    if (listed !== undefined) {
      return listed;
    }

    const held = entries.get(keyOf(plugin, connection));
    return held?.gone === true && held.name !== '' ? held.name : connection;
  };

  const named = (plugin: string, connection: string): ChoiceConnection => {
    const gone = goneOf(plugin, connection);
    const name = labelOf(plugin, connection);
    return {
      key: keyOf(plugin, connection),
      name,
      id: connection,
      gone,
      identity: gone ? undefined : connectionIdentity({ plugin, key: connection, name }),
    };
  };
  const removed = [...entries.values()]
    .filter(({ pluginID, connection }) => goneOf(pluginID, connection))
    .map(({ pluginID, connection, name }): RemovedConnection => ({
      plugin: pluginID,
      connection,
      name: name === '' ? connection : name,
    }))
    .sort((a, b) => a.name.localeCompare(b.name) || a.connection.localeCompare(b.connection));
  return {
    menu: (plugin, connection, name) => {
      const key = keyOf(plugin, connection);
      if (!offered(entries.get(key))) {
        return null;
      }

      return (
        <IconButton
          icon="ellipsis"
          label={CLEAR.more(name)}
          variant="ghost"
          size="row"
          data-ov-menu-label={CLEAR.menu(name)}
          {...tip(CLEAR.moreTip)}
          {...menuTrigger(menu, key)}
        />
      );
    },
    line: (plugin, connection, name) => {
      const key = keyOf(plugin, connection);
      const entry = entries.get(key);
      const view = entry === undefined ? undefined : clearViewOf(entry);
      if (entry === undefined || view === undefined) {
        return null;
      }

      const retryKey = `retry:${key}`;
      return (
        <ClearLine
          view={view}
          connection={name}
          blocked={blocked}
          working={saving === retryKey}
          onRetry={() => {
            void retry(entry, retryKey);
          }}
          onStop={() => {
            setFailure(undefined);
            setChoice({ kind: 'stop', entry });
          }}
          compaction={
            view.onDisk ? (
              <ClearCompaction
                connection={name}
                compact={compact}
                cost={cost}
                serial={serial}
                onCompacted={() => {
                  setSerial((n) => n + 1);
                }}
              />
            ) : null
          }
        />
      );
    },
    lost:
      lostAt === '' ? null : (
        <Badge
          icon="status-warning"
          tone="warning"
          label={CLEAR.lost.label}
          detail={CLEAR.lost.detail(whenText(lostAt))}
        />
      ),
    removed,
    notice:
      notice === undefined ? null : (
        <Notice
          tone={notice === 'changed' ? 'warning' : 'error'}
          title={notice === 'changed' ? CLEAR_PROBLEM.changed.title : CLEAR_PROBLEM.retry.title}
          live="alert"
          dismiss={{
            label: CLEAR_PROBLEM.dismiss,
            onDismiss: () => {
              setNotice(undefined);
            },
          }}
        >
          {notice === 'changed' ? CLEAR_PROBLEM.changed.text : undefined}
        </Notice>
      ),
    dialog:
      choice === undefined ? null : (
        <ClearChoice
          kind={choice.kind}
          connection={named(choice.entry.pluginID, choice.entry.connection)}
          plugin={choice.entry.pluginID}
          histories={choice.entry.histories}
          begun={choice.entry.begun}
          shared={choice.entry.also.map(({ pluginID, connection }) => named(pluginID, connection))}
          saving={saving === 'dialog'}
          error={failure}
          onConfirm={() => {
            void confirm();
          }}
          onCancel={() => {
            setChoice(undefined);
          }}
        />
      ),
  };
}
